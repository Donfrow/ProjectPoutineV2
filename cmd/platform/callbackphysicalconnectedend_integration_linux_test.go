//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

const (
	connectedEndAuthorityMode = "V2_CALLBACK_PHYSICAL_CONNECTED_END_AUTHORITY_QA"
	connectedEndAuthorityGate = "/station-pair-control/connected-end-authority-go"
	connectedEndOwnerSQL      = `SELECT outcome, state, revision, requested_at, deadline
		FROM v2_voice.pilot_request_callback_physical_connected_end($1,$2,$3,$4,$5,$6,$7)`
	connectedEndClaimSQL = `SELECT outcome, tenant_id, attempt_id, runtime_id, request_id, bridge_grant_id, switch_core,
		adapter_boot, station_leg, recipient_leg, token_digest, bridge_sequence, bridge_commit_at, requested_at, deadline,
		connected_lease_id, connected_scope_digest, setup_until, connected_until
		FROM v2_voice.pilot_claim_callback_physical_connected_end($1,$2,$3,$4,$5)`
	classicEndClaimSQL = `SELECT outcome FROM v2_voice.pilot_claim_callback_physical_end($1,$2,$3,$4,$5)`
)

type connectedEndSQLFixture struct {
	owner, routing, worker *sql.DB
	leaf                   [32]byte
	attempt                stationServiceAttemptFixture
	request                string
}

type connectedEndOwnerReceipt struct {
	outcome             string
	state               sql.NullString
	revision            sql.NullInt64
	requested, deadline sql.NullTime
}

type connectedEndClaimReceipt struct {
	outcome                                                             string
	tenant, attempt, runtime, request, grant, core, boot, station, peer sql.NullString
	capability, scope                                                   []byte
	sequence                                                            sql.NullInt64
	bridge, requested, deadline, setup, connected                       sql.NullTime
	lease                                                               sql.NullString
}

type connectedEndSQLQuery interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func newConnectedEndSQLFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig, trust browserLinkFixturePKI) *connectedEndSQLFixture {
	t.Helper()
	leaf := trust.issue(voicewire.CallbackPhysicalEndWorkerName, x509.ExtKeyUsageClientAuth)
	routing := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE v2_routing")
		return err
	}))
	routing.SetMaxOpenConns(1)
	routing.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = routing.Close() })
	var role string
	if err := routing.QueryRowContext(ctx, `SELECT current_user`).Scan(&role); err != nil || role != "v2_routing" {
		t.Fatal("connected End authority test requires an independent routing role connection:", err)
	}
	worker := stationServiceFixtureLogin(t, ctx, owner, config, callbackPhysicalEndWorkerRole)
	worker.SetMaxOpenConns(2)
	worker.SetMaxIdleConns(2)
	return &connectedEndSQLFixture{owner: owner, routing: routing, worker: worker,
		leaf: sha256.Sum256(leaf.Certificate[0]), request: stationServiceFixtureUUID(t)}
}

func (f *connectedEndSQLFixture) bind(t *testing.T, ctx context.Context, fixture stationServiceAttemptFixture, session [32]byte) {
	t.Helper()
	f.attempt = fixture
	f.attempt.session = bytes.Clone(session[:])
	stationServiceFixtureExec(t, ctx, f.owner, `INSERT INTO v2_voice.callback_physical_end_pilot_workers
		(tenant_id,attempt_id,runtime_id,leaf_fingerprint,enabled,connected_enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,true,true,clock_timestamp(),$5)`, fixture.tenant, fixture.attempt, fixture.runtime, f.leaf[:], fixture.deadline)
}

func (f *connectedEndSQLFixture) ownerReceipt(ctx context.Context, db connectedEndSQLQuery, tenant, request string, revision int64, session []byte) (connectedEndOwnerReceipt, error) {
	var result connectedEndOwnerReceipt
	err := db.QueryRowContext(ctx, connectedEndOwnerSQL, tenant, f.attempt.agent, f.attempt.attempt,
		f.attempt.task, revision, request, session).
		Scan(&result.outcome, &result.state, &result.revision, &result.requested, &result.deadline)
	return result, err
}

func (f *connectedEndSQLFixture) claimReceipt(ctx context.Context, db connectedEndSQLQuery, leaf []byte, request string) (connectedEndClaimReceipt, error) {
	var result connectedEndClaimReceipt
	err := db.QueryRowContext(ctx, connectedEndClaimSQL, leaf, f.attempt.tenant, f.attempt.attempt, f.attempt.runtime, request).
		Scan(&result.outcome, &result.tenant, &result.attempt, &result.runtime, &result.request, &result.grant,
			&result.core, &result.boot, &result.station, &result.peer, &result.capability, &result.sequence, &result.bridge, &result.requested,
			&result.deadline, &result.lease, &result.scope, &result.setup, &result.connected)
	return result, err
}

func (f *connectedEndSQLFixture) awaitGate(t *testing.T, ctx context.Context, broker *physicalConnectedBrokerFixture) {
	t.Helper()
	for {
		body, err := os.ReadFile(connectedEndAuthorityGate)
		if err == nil {
			if string(body) != broker.nonce+"\n" {
				t.Fatal("connected End authority gate did not identify the exact approved run")
			}
			return
		}
		if !os.IsNotExist(err) {
			t.Fatal("could not read connected End authority gate:", err)
		}
		waitStationPairTick(t, ctx, "post-setup connected End authority test gate")
	}
}

func (f *connectedEndSQLFixture) verifyNoDirectPrivileges(t *testing.T, ctx context.Context) {
	t.Helper()
	for _, db := range []*sql.DB{f.routing, f.worker} {
		var protected bool
		if err := db.QueryRowContext(ctx, `SELECT bool_and(NOT has_any_column_privilege(rel,'SELECT,INSERT,UPDATE')
			AND NOT has_table_privilege(rel,'DELETE,TRUNCATE'))
			FROM unnest(ARRAY['v2_voice.callback_physical_end_pilot_intents','v2_voice.callback_physical_end_pilot_claims',
			'v2_voice.callback_physical_end_pilot_workers','v2_voice.callback_physical_connected_leases',
			'v2_voice.callback_connected_broker_confirmations']) rel`).Scan(&protected); err != nil || !protected {
			t.Fatal("a connected End caller obtained direct authority over protected rows:", err)
		}
		if err := db.QueryRowContext(ctx, `SELECT NOT has_function_privilege('v2_voice.callback_physical_connected_current(uuid,uuid)','EXECUTE')
			AND NOT has_function_privilege('v2_voice.callback_physical_connected_end_current(uuid,uuid)','EXECUTE')`).Scan(&protected); err != nil || !protected {
			t.Fatal("a connected End caller obtained direct access to a private authority projection:", err)
		}
	}
}

func (f *connectedEndSQLFixture) verifyScopeRejections(t *testing.T, ctx context.Context, revision int64) {
	t.Helper()
	for _, scenario := range []struct {
		label, prepare, request, want string
		hideConfirmation              bool
	}{
		{
			label: "minted lease without confirmation after setup", request: f.request, hideConfirmation: true,
			prepare: `DELETE FROM v2_voice.callback_connected_broker_confirmations c
				USING v2_voice.callback_physical_connected_leases m
				WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id)
				AND (m.tenant_id,m.runtime_id,m.attempt_id)=($1,$2,$3)
				AND clock_timestamp()>=m.setup_until AND clock_timestamp()<m.connected_until`,
		},
		{
			label: "retired runtime", request: f.request,
			prepare: `UPDATE v2_voice.callback_station_runtimes SET retired_at=clock_timestamp()
				WHERE (tenant_id,runtime_id)=($1,$2) AND retired_at IS NULL AND EXISTS (
					SELECT FROM v2_voice.callback_physical_connected_leases WHERE (tenant_id,attempt_id,runtime_id)=($1,$3,$2))`,
		},
		{
			label: "classic intent won the shared slot", request: f.request, want: "conflict",
			prepare: `INSERT INTO v2_voice.callback_physical_end_pilot_intents
				(tenant_id,attempt_id,request_id,interaction_id,agent_id,pickup_revision,session_hash,runtime_id,bound_epoch,
				 bridge_grant_id,switch_core,adapter_boot,station_leg,recipient_leg,token_digest,bridge_sequence,bridge_commit_at,requested_at,deadline)
				SELECT m.tenant_id,m.attempt_id,gen_random_uuid(),r.interaction_id,m.agent_id,m.pickup_revision,m.session_hash,m.runtime_id,m.browser_epoch,
				 m.physical_grant_id,m.switch_core,m.adapter_boot,m.station_leg,m.recipient_leg,m.capability_digest,m.bridge_sequence,
				 m.bridge_commit_at,m.bridge_commit_at,least(m.bridge_commit_at+interval '15 seconds',m.setup_until)
				FROM v2_voice.callback_physical_connected_leases m JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
				WHERE (m.tenant_id,m.runtime_id,m.attempt_id)=($1,$2,$3)`,
		},
	} {
		func() {
			tx, err := f.owner.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1::text,963634))`, f.attempt.tenant); err != nil {
				t.Fatal("could not protect rollback-only connected End scope probe:", err)
			}
			if scenario.hideConfirmation {
				// Hide the immutable proof only from this disposable transaction.
				// Restore normal trigger execution before exercising the real entry point.
				if _, err := tx.ExecContext(ctx, "SET LOCAL session_replication_role='replica'"); err != nil {
					t.Fatal(err)
				}
			}
			result, err := tx.ExecContext(ctx, scenario.prepare, f.attempt.tenant, f.attempt.runtime, f.attempt.attempt)
			if err != nil {
				t.Fatalf("prepare rollback-only %s: %v", scenario.label, err)
			}
			if rows, err := result.RowsAffected(); err != nil || rows != 1 {
				t.Fatalf("rollback-only %s did not stage exactly one row: %d, %v", scenario.label, rows, err)
			}
			if scenario.hideConfirmation {
				if _, err := tx.ExecContext(ctx, "SET LOCAL session_replication_role='origin'"); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := tx.ExecContext(ctx, "SET LOCAL ROLE v2_routing"); err != nil {
				t.Fatal(err)
			}
			reply, err := f.ownerReceipt(ctx, tx, f.attempt.tenant, scenario.request, revision, f.attempt.session)
			if scenario.want == "" {
				if !errors.Is(err, sql.ErrNoRows) {
					t.Fatalf("connected End reauthorized a %s: %v", scenario.label, err)
				}
			} else if err != nil || reply != (connectedEndOwnerReceipt{outcome: scenario.want}) {
				t.Fatalf("connected End changed or disclosed the retained result when %s: %v", scenario.label, err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
		}()
	}
}

func (f *connectedEndSQLFixture) run(t *testing.T, ctx context.Context, broker *physicalConnectedBrokerFixture) {
	t.Helper()
	f.awaitGate(t, ctx, broker)
	slot := broker.browser.currentSlot()
	if slot == nil || slot.closed.Load() || slot.scope.Attempt != f.attempt.attempt || slot.scope.Runtime != f.attempt.runtime {
		t.Fatal("connected End authority test lost its original live browser slot")
	}
	var revision, sequence int64
	var sibling []byte
	var inWindow bool
	err := f.owner.QueryRowContext(ctx, `SELECT m.pickup_revision,m.bridge_sequence,
		clock_timestamp()>=m.setup_until AND clock_timestamp()<m.connected_until AND c.attempt_id IS NOT NULL,
		(SELECT s.token_hash FROM v2_identity.sessions s WHERE (s.tenant_id,s.user_id)=(m.tenant_id,m.agent_id)
		AND s.token_hash<>m.session_hash AND clock_timestamp()<s.expires_at LIMIT 1)
		FROM v2_voice.callback_physical_connected_leases m LEFT JOIN v2_voice.callback_connected_broker_confirmations c USING (tenant_id,attempt_id)
		WHERE (m.tenant_id,m.attempt_id)=($1,$2)`, f.attempt.tenant, f.attempt.attempt).Scan(&revision, &sequence, &inWindow, &sibling)
	if err != nil || !inWindow || len(sibling) != 32 {
		t.Fatal("connected End authority test lacked the exact promoted window and actual same-Agent sibling session:", err)
	}
	f.verifyNoDirectPrivileges(t, ctx)
	_, err = f.ownerReceipt(ctx, f.worker, f.attempt.tenant, f.request, revision, f.attempt.session)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatal("End worker could call the owner entry point:", err)
	}
	for _, invalid := range []struct {
		tenant  string
		session []byte
	}{
		{stationServiceFixtureUUID(t), f.attempt.session},
		{f.attempt.tenant, sibling},
	} {
		_, err := f.ownerReceipt(ctx, f.routing, invalid.tenant, f.request, revision, invalid.session)
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("connected End admitted a foreign tenant or sibling session:", err)
		}
	}
	f.verifyScopeRejections(t, ctx, revision)
	tx, err := f.routing.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	rolledBack, err := f.ownerReceipt(ctx, tx, f.attempt.tenant, f.request, revision, f.attempt.session)
	if err != nil || rolledBack.outcome != "stored" {
		t.Fatal("connected End rollback probe did not stage its exact owner intent:", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	stored, err := f.ownerReceipt(ctx, f.routing, f.attempt.tenant, f.request, revision, f.attempt.session)
	if err != nil || stored.outcome != "stored" || stored.state != (sql.NullString{String: "end_requested", Valid: true}) ||
		stored.revision != (sql.NullInt64{Int64: revision, Valid: true}) || !stored.requested.Valid || !stored.deadline.Valid ||
		stored.requested.Time.Before(broker.plan.SetupUntil) || !stored.deadline.Time.After(stored.requested.Time) ||
		stored.deadline.Time.After(broker.connectedUntil) || stored.deadline.Time.Sub(stored.requested.Time) > 15*time.Second {
		t.Fatal("connected End owner did not store the exact phase-bounded intent after rollback:", err)
	}
	for _, replay := range []struct{ request, outcome string }{{f.request, "replayed"}, {stationServiceFixtureUUID(t), "conflict"}} {
		result, err := f.ownerReceipt(ctx, f.routing, f.attempt.tenant, replay.request, revision, f.attempt.session)
		if err != nil || result != (connectedEndOwnerReceipt{outcome: replay.outcome}) {
			t.Fatal("connected End owner replay exposed authority or accepted a changed request:", err)
		}
	}
	var classic string
	err = f.worker.QueryRowContext(ctx, classicEndClaimSQL, f.leaf[:], f.attempt.tenant, f.attempt.attempt, f.attempt.runtime, f.request).Scan(&classic)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("classic End worker consumed the connected intent:", err)
	}
	wrongLeaf := f.leaf
	wrongLeaf[0] ^= 1
	for _, invalid := range []struct {
		leaf    []byte
		request string
	}{{wrongLeaf[:], f.request}, {f.leaf[:], stationServiceFixtureUUID(t)}} {
		_, err := f.claimReceipt(ctx, f.worker, invalid.leaf, invalid.request)
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("connected End claim admitted a wrong worker leaf or request:", err)
		}
	}
	claimTx, err := f.worker.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer claimTx.Rollback()
	claim, err := f.claimReceipt(ctx, claimTx, f.leaf[:], f.request)
	if err != nil || !claim.matches(f, broker, stored, sequence) {
		t.Fatal("connected End rollback probe did not return the exact claim:", err)
	}
	if err := claimTx.Rollback(); err != nil {
		t.Fatal(err)
	}
	claims := make(chan struct {
		receipt connectedEndClaimReceipt
		err     error
	}, 2)
	for range 2 {
		go func() {
			receipt, err := f.claimReceipt(ctx, f.worker, f.leaf[:], f.request)
			claims <- struct {
				receipt connectedEndClaimReceipt
				err     error
			}{receipt, err}
		}()
	}
	first, replays := 0, 0
	for range 2 {
		result := <-claims
		if result.err != nil {
			t.Fatal("connected End claim race failed:", result.err)
		}
		if result.receipt.matches(f, broker, stored, sequence) {
			first++
		} else if result.receipt.redactedReplay() {
			replays++
		} else {
			t.Fatal("connected End claim race returned incorrect or exposed replay authority")
		}
	}
	if first != 1 || replays != 1 {
		t.Fatal("connected End claim race did not have exactly one stored winner and one inert replay")
	}
	err = f.worker.QueryRowContext(ctx, classicEndClaimSQL, f.leaf[:], f.attempt.tenant, f.attempt.attempt, f.attempt.runtime, f.request).Scan(&classic)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("classic End worker replayed a connected claim:", err)
	}
	for _, update := range []string{
		`UPDATE v2_voice.callback_physical_end_pilot_intents SET deadline=deadline WHERE (tenant_id,attempt_id)=($1,$2)`,
		`UPDATE v2_voice.callback_physical_end_pilot_claims SET claimed_at=claimed_at WHERE (tenant_id,attempt_id)=($1,$2)`,
	} {
		_, err := f.owner.ExecContext(ctx, update, f.attempt.tenant, f.attempt.attempt)
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatal("connected End accepted a mutation of its immutable authority history:", err)
		}
	}
	f.verifyReadback(t, ctx, broker, stored, revision)
	if broker.browser.currentSlot() != slot || slot.closed.Load() {
		t.Fatal("SQL-only connected End qualification did not preserve the same active browser slot")
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_CONNECTED_END_SQL_VERIFIED %s %s\n", broker.nonce, f.attempt.attempt)
}

func (r connectedEndClaimReceipt) matches(f *connectedEndSQLFixture, broker *physicalConnectedBrokerFixture, stored connectedEndOwnerReceipt, sequence int64) bool {
	for _, field := range []struct {
		actual sql.NullString
		want   string
	}{
		{r.tenant, f.attempt.tenant}, {r.attempt, f.attempt.attempt}, {r.runtime, f.attempt.runtime}, {r.request, f.request},
		{r.grant, broker.plan.BridgeGrant}, {r.core, broker.plan.SwitchCore}, {r.boot, broker.plan.AdapterBoot},
		{r.station, broker.plan.Station}, {r.peer, broker.plan.Recipient}, {r.lease, broker.lease},
	} {
		if field.actual != (sql.NullString{String: field.want, Valid: true}) {
			return false
		}
	}
	for _, field := range []struct {
		actual sql.NullTime
		want   time.Time
	}{
		{r.bridge, broker.plan.BridgeCommit}, {r.requested, stored.requested.Time}, {r.deadline, stored.deadline.Time},
		{r.setup, broker.plan.SetupUntil}, {r.connected, broker.connectedUntil},
	} {
		if !field.actual.Valid || !field.actual.Time.Equal(field.want) {
			return false
		}
	}
	return r.outcome == "stored" && r.sequence == (sql.NullInt64{Int64: sequence, Valid: true}) &&
		hex.EncodeToString(r.capability) == broker.plan.CapabilityDigest && hex.EncodeToString(r.scope) == broker.scope
}

func (r connectedEndClaimReceipt) redactedReplay() bool {
	return r.outcome == "replayed" && !r.tenant.Valid && !r.attempt.Valid && !r.runtime.Valid && !r.request.Valid &&
		!r.grant.Valid && !r.core.Valid && !r.boot.Valid && !r.station.Valid && !r.peer.Valid && len(r.capability) == 0 &&
		!r.sequence.Valid && !r.bridge.Valid && !r.requested.Valid && !r.deadline.Valid &&
		!r.lease.Valid && len(r.scope) == 0 && !r.setup.Valid && !r.connected.Valid
}

func (f *connectedEndSQLFixture) verifyReadback(t *testing.T, ctx context.Context, broker *physicalConnectedBrokerFixture, stored connectedEndOwnerReceipt, revision int64) {
	t.Helper()
	var exact bool
	err := f.owner.QueryRowContext(ctx, `SELECT
		(e.tenant_id,e.attempt_id,e.runtime_id,e.request_id,e.agent_id,e.interaction_id,e.session_hash,e.pickup_revision)
		=($1,$2,$3,$4,$5,$6,$7,$8)
		AND (e.connected_lease_id,encode(e.connected_scope_digest,'hex'),e.setup_until,e.connected_until) = ($9,$10,$11,$12)
		AND (e.requested_at,e.deadline)=($13,$14) AND c.leaf_fingerprint=$15
		AND c.claimed_at>=e.requested_at AND c.claimed_at<e.deadline AND (r.state,i.state,i.revision)=('connected','callback_active',$8)
		FROM v2_voice.callback_physical_end_pilot_intents e
		JOIN v2_voice.callback_physical_end_pilot_claims c USING (tenant_id,attempt_id,request_id)
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
		WHERE (e.tenant_id,e.attempt_id)=($1,$2)`, f.attempt.tenant, f.attempt.attempt, f.attempt.runtime, f.request,
		f.attempt.agent, f.attempt.task, f.attempt.session, revision, broker.lease, broker.scope, broker.plan.SetupUntil,
		broker.connectedUntil, stored.requested.Time, stored.deadline.Time, f.leaf[:]).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("independent connected End readback did not preserve the exact intent, one claim and held capacity:", err)
	}
}
