//go:build callbackstationqa

package routing

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/callbackreceipt"
)

const (
	callbackPickupRuntimeLogin = "v2_callback_pickup_runtime_qa"
	callbackPickupQuery        = `SELECT native_seq,occurred_at,revision,outcome FROM v2_voice.pilot_project_callback_pickup($1::uuid,$2::uuid)`
)

type callbackPickupResult struct {
	sequence, revision int64
	at                 time.Time
	outcome            string
}

type callbackPickupFixture struct {
	callbackJoinFixture
	bridge, station, recipient callbackreceipt.Receipt
}

func TestCallbackPickupProjectionPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_PICKUP_PROJECTION") != "1" {
		t.Skip("requires the disposable callback pickup projection")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	pickup := openCallbackPickupRuntime(t, ctx)
	ingress := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	ca := newCallbackReceiptTestCA(t)
	server := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	witness := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	srv := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(ingress, callbackreceipt.ReceiverName))
	client := newCallbackReceiptTestClient(t, srv, witness, ca.roots())
	fingerprint := sha256.Sum256(witness.Leaf.Raw)
	newFixture := func(t *testing.T) callbackPickupFixture {
		t.Helper()
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, router, 0))
		f.begin(t)
		f.authorize(t)
		scope := callbackreceipt.Scope{
			Tenant: f.tenant, Binding: f.binding, Observation: f.scope.Station.ObservationID,
			Runtime: f.scope.Station.RuntimeID, AdapterBoot: f.scope.Station.AdapterBoot, SwitchCore: f.scope.Station.SwitchCore,
			Attempt: f.reservation.AttemptID, Station: f.scope.StationLeg, Recipient: f.scope.RecipientLeg,
			TokenDigest: hex.EncodeToString(f.scope.TokenDigest[:]), Deadline: f.reservation.Deadline,
			ParkAt: f.park.At, ParkSequence: uint64(f.park.Sequence),
		}
		f.exec(t, `INSERT INTO v2_voice.callback_receipt_pilot_registry
			(role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after)
			SELECT oid,$1,$2,$3,true,$4,$5 FROM pg_catalog.pg_roles WHERE rolname=$6`,
			fingerprint[:], f.tenant, scope.Attempt, witness.Leaf.NotBefore, witness.Leaf.NotAfter, callbackReceiptRuntimeLogin)
		return callbackPickupFixture{f,
			callbackReceiptFixtureFact(t, f, scope, "bridge", 20, scope.Station, scope.Recipient),
			callbackReceiptFixtureFact(t, f, scope, "station_terminal", 30, scope.Station, ""),
			callbackReceiptFixtureFact(t, f, scope, "recipient_terminal", 40, scope.Recipient, ""),
		}
	}

	t.Run("scoped login plus terminal-first historical pickup", func(t *testing.T) {
		f := newFixture(t)
		assertCallbackPickupPermissions(t, ctx, pickup, router.db, ingress, f)
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		f.grantPickup(t, true)
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		// FreeSWITCH terminal event UTC can lag the sampled bridge UTC. The
		// authenticated native sequence still places both terminal facts later.
		f.station.At = f.bridge.At.Add(-time.Microsecond)
		for _, terminal := range []callbackreceipt.Receipt{f.recipient, f.station} {
			assertCallbackReceiptSent(t, ctx, client, terminal, "stored")
		}
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		f.assertUnprojected(t)
		wrongOrder := f.bridge
		wrongOrder.Sequence = f.recipient.Sequence + 1
		assertCallbackReceiptHTTPStatus(t, ctx, client, callbackReceiptFixtureBody(t, wrongOrder), http.StatusConflict, nil)
		assertCallbackReceiptSent(t, ctx, client, f.bridge, "stored")
		f.denyPickup(t, pickup, f.sibling.request, f.reservation.AttemptID)
		f.denyPickup(t, pickup, f.tenant, f.sibling.request)
		f.exec(t, `UPDATE v2_voice.callback_pickup_pilot_registry SET enabled=false WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		f.exec(t, `UPDATE v2_voice.callback_pickup_pilot_registry SET enabled=true,
			not_before=clock_timestamp()-interval '2 minutes',not_after=clock_timestamp()-interval '1 minute'
			WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		f.grantPickup(t, true)
		if got, err := router.CancelCallback(ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint); err != nil || got.State != "reserved" {
			t.Fatalf("withdrawal did not retain native capacity: %+v, %v", got, err)
		}
		f.exec(t, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second'
			WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, f.owner.fingerprint[:])
		f.assertPickup(t, pickup, "stored")
		f.assertPickup(t, pickup, "replayed")
		f.recordBridge(t, f.bridgeFact())
		f.assertProjected(t, 3, false)
		f.denyStatus(t, f.owner.fingerprint)
	})

	t.Run("deferred commit failure then lost result and replay", func(t *testing.T) {
		f := newFixture(t)
		f.grantPickup(t, true)
		assertCallbackReceiptSent(t, ctx, client, f.bridge, "stored")
		removeFault := installCallbackPickupCommitFailure(t, f)
		tx, err := pickup.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		f.assertPickup(t, tx, "stored")
		var pgErr *pgconn.PgError
		if err := tx.Commit(); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("deferred pickup trigger did not reject commit: %v", err)
		}
		f.assertUnprojected(t)
		assertCallbackReceiptInboxCount(t, f.callbackJoinFixture, 1)
		removeFault()
		// Exec consumes the wire result without exposing a row to its caller.
		// A fresh connection must recover the exact committed result.
		if _, err := pickup.ExecContext(ctx, callbackPickupQuery, f.tenant, f.reservation.AttemptID); err != nil {
			t.Fatal(err)
		}
		f.assertPickup(t, openCallbackPickupRuntime(t, ctx), "replayed")
		f.assertProjected(t, 1, false)
	})

	t.Run("parallel projection commits one pickup", func(t *testing.T) {
		f := newFixture(t)
		f.grantPickup(t, true)
		assertCallbackReceiptSent(t, ctx, client, f.bridge, "stored")
		start := make(chan struct{})
		type result struct {
			pickup callbackPickupResult
			err    error
		}
		results := make(chan result, 2)
		for range 2 {
			go func() {
				<-start
				value, err := projectCallbackPickup(ctx, pickup, f.tenant, f.reservation.AttemptID)
				results <- result{value, err}
			}()
		}
		close(start)
		seen := map[string]int{}
		for range 2 {
			got := <-results
			f.checkPickup(t, got.pickup, got.err, got.pickup.outcome)
			seen[got.pickup.outcome]++
		}
		if seen["stored"] != 1 || seen["replayed"] != 1 {
			t.Fatalf("parallel exact pickup outcomes were %v", seen)
		}
		f.assertProjected(t, 1, true)
	})

	t.Run("Go bridge first, SQL replays without a second transition", func(t *testing.T) {
		f := newFixture(t)
		f.grantPickup(t, true)
		f.recordBridge(t, f.bridgeFact())
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		assertCallbackReceiptSent(t, ctx, client, f.bridge, "stored")
		f.assertPickup(t, pickup, "replayed")
		f.assertProjected(t, 1, true)

		// The expected original outbox row alone is insufficient if maintenance
		// has introduced a second pickup event at an unrelated revision.
		badRevision := f.revision + 40
		f.exec(t, `INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
			VALUES ($1,$2,$3,'interaction.callback_bridged',$4,$5)`, f.tenant, f.callback, badRevision, f.agent, f.bridge.At)
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		f.assertOutbox(t, 2, 0, 0)
		f.exec(t, `DELETE FROM v2_routing.outbox WHERE tenant_id=$1 AND interaction_id=$2 AND revision=$3`, f.tenant, f.callback, badRevision)

		f.terminal(t, f.scope.StationLeg, CallbackNativeFact{Sequence: int64(f.station.Sequence), At: f.station.At})
		f.terminal(t, f.scope.RecipientLeg, CallbackNativeFact{Sequence: int64(f.recipient.Sequence), At: f.recipient.At})
		f.finalize(t, true, "bridged")
		f.assertWorkState(t, "callback_wrap_up")
		f.assertPickup(t, pickup, "replayed")
		f.assertOutbox(t, 1, 1, 0)
		const disposition = "pickup-replay-contact"
		if _, err := router.CreateDisposition(ctx, f.tenant, disposition, "Contact reached"); err != nil {
			t.Fatal(err)
		}
		wrap := f.status(t, f.owner.fingerprint)
		f.complete(t, wrap.Work.Revision, f.owner.request, disposition)
		f.assertPickup(t, pickup, "replayed")
		f.assertOutbox(t, 1, 1, 1)
	})

	t.Run("conflicting Go pickup cannot be rewritten by ingress projection", func(t *testing.T) {
		f := newFixture(t)
		f.grantPickup(t, true)
		original := f
		original.bridge.Sequence--
		original.recordBridge(t, original.bridgeFact())
		assertCallbackReceiptSent(t, ctx, client, f.bridge, "stored")
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		original.assertProjected(t, 1, true)
	})

	t.Run("existing terminal ordinal contradicts an inbox bridge", func(t *testing.T) {
		f := newFixture(t)
		f.grantPickup(t, true)
		prior := f.fact(t, 19)
		f.terminal(t, f.scope.StationLeg, prior)
		assertCallbackReceiptSent(t, ctx, client, f.bridge, "stored")
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		f.assertUnprojected(t)
		var terminal int64
		f.scan(t, `SELECT station_terminal_seq FROM v2_voice.callback_joined_attempts WHERE tenant_id=$1 AND attempt_id=$2`,
			[]any{f.tenant, f.reservation.AttemptID}, &terminal)
		if terminal != prior.Sequence {
			t.Fatal("denied pickup altered the existing exact terminal")
		}
	})

	t.Run("inbox bridge before durable authorization stays denied", func(t *testing.T) {
		f := newFixture(t)
		f.grantPickup(t, true)
		premature := f.bridge
		premature.At = premature.Scope.ParkAt
		body := callbackReceiptFixtureBody(t, premature)
		assertCallbackReceiptHTTPStatus(t, ctx, client, body, http.StatusForbidden, nil)
		assertCallbackReceiptInboxCount(t, f.callbackJoinFixture, 0)
		// Model already-corrupt scratch storage through the owner. A valid
		// canonical digest cannot substitute for historical bridge authority.
		digest := sha256.Sum256(body)
		f.exec(t, `INSERT INTO v2_voice.callback_receipt_pilot_inbox
			(tenant_id,attempt_id,switch_core,sequence,kind,digest,canonical_body) VALUES ($1,$2,$3,$4,'bridge',$5,$6)`,
			f.tenant, f.reservation.AttemptID, premature.Scope.SwitchCore, premature.Sequence, digest[:], body)
		f.denyPickup(t, pickup, f.tenant, f.reservation.AttemptID)
		f.assertUnprojected(t)
	})
}

func openCallbackPickupRuntime(t *testing.T, ctx context.Context) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil {
		t.Fatal("could not read disposable callback pickup database settings")
	}
	password := os.Getenv("V2_CALLBACK_PICKUP_PROJECTION_PASSWORD")
	if config.User != "station_qa" || password == "" || password == config.Password ||
		password == os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD") || password == os.Getenv("V2_CALLBACK_STATION_AUTHORITY_PASSWORD") {
		t.Fatal("callback pickup requires a distinct runtime password")
	}
	delete(config.RuntimeParams, "role")
	admin := config.Copy()
	admin.Password = password
	conn, err := pgx.ConnectConfig(ctx, admin)
	if err == nil {
		_ = conn.Close(ctx)
		t.Fatal("pickup password authenticated as the disposable administrator")
	}
	var authErr *pgconn.PgError
	if !errors.As(err, &authErr) || authErr.Code != "28P01" {
		t.Fatal("administrator did not reject the pickup runtime password")
	}
	config.User, config.Password = callbackPickupRuntimeLogin, password
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	var login, effective, database string
	if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&login, &effective, &database); err != nil || login != callbackPickupRuntimeLogin || effective != login || database != config.Database {
		t.Fatal("did not authenticate as the exact disposable callback pickup login")
	}
	return db
}

func assertCallbackPickupPermissions(t *testing.T, ctx context.Context, pickup, router, ingress *sql.DB, f callbackPickupFixture) {
	t.Helper()
	for _, role := range []string{"station_qa", "v2_routing", "v2_callback_pickup_executor", callbackReceiptRuntimeLogin} {
		_, err := pickup.ExecContext(ctx, `SET ROLE `+role)
		assertCallbackReceiptSQLDenied(t, "pickup role elevation", err)
	}
	for _, query := range []string{
		`SELECT * FROM v2_voice.callback_pickup_pilot_registry`,
		`UPDATE v2_voice.callback_pickup_pilot_registry SET enabled=true`,
		`SELECT * FROM v2_voice.callback_receipt_pilot_inbox`,
		`UPDATE v2_voice.callback_joined_attempts SET bridge_seq=20`,
		`UPDATE v2_voice.callback_station_claims SET settled_at=clock_timestamp()`,
		`UPDATE v2_voice.callback_reservations SET state='connected'`,
		`UPDATE v2_routing.interactions SET state='callback_active'`,
		`DELETE FROM v2_routing.outbox`,
	} {
		_, err := pickup.ExecContext(ctx, query)
		assertCallbackReceiptSQLDenied(t, "pickup direct table access", err)
	}
	for _, other := range []*sql.DB{router, ingress} {
		_, err := projectCallbackPickup(ctx, other, f.tenant, f.reservation.AttemptID)
		assertCallbackReceiptSQLDenied(t, "foreign runtime pickup invocation", err)
	}
	_, err := pickup.ExecContext(ctx, `SELECT * FROM v2_voice.pilot_project_callback_pickup($1::uuid,$2::uuid,$3::bytea)`,
		f.tenant, f.reservation.AttemptID, callbackReceiptFixtureBody(t, f.bridge))
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42883" {
		t.Fatalf("pickup exposed a caller-supplied evidence signature: %v", err)
	}
}

type callbackPickupQueryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func projectCallbackPickup(ctx context.Context, db callbackPickupQueryer, tenant, attempt string) (callbackPickupResult, error) {
	var got callbackPickupResult
	err := db.QueryRowContext(ctx, callbackPickupQuery, tenant, attempt).Scan(&got.sequence, &got.at, &got.revision, &got.outcome)
	return got, err
}

func (f callbackPickupFixture) grantPickup(t *testing.T, enabled bool) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_pickup_pilot_registry (role_oid,tenant_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,clock_timestamp()-interval '1 minute',clock_timestamp()+interval '1 minute'
		FROM pg_catalog.pg_roles WHERE rolname=$4 ON CONFLICT (role_oid,tenant_id,attempt_id) DO UPDATE
		SET enabled=EXCLUDED.enabled,not_before=EXCLUDED.not_before,not_after=EXCLUDED.not_after`,
		f.tenant, f.reservation.AttemptID, enabled, callbackPickupRuntimeLogin)
}

func (f callbackPickupFixture) assertPickup(t *testing.T, db callbackPickupQueryer, outcome string) {
	t.Helper()
	got, err := projectCallbackPickup(f.ctx, db, f.tenant, f.reservation.AttemptID)
	f.checkPickup(t, got, err, outcome)
}

func (f callbackPickupFixture) checkPickup(t *testing.T, got callbackPickupResult, err error, outcome string) {
	t.Helper()
	if err != nil || got.outcome != outcome || got.sequence != int64(f.bridge.Sequence) || !got.at.Equal(f.bridge.At) || got.revision != f.revision+2 {
		t.Fatalf("pickup returned %+v, %v; want exact %s bridge and revision %d", got, err, outcome, f.revision+2)
	}
}

func (f callbackPickupFixture) denyPickup(t *testing.T, db *sql.DB, tenant, attempt string) {
	t.Helper()
	if got, err := projectCallbackPickup(f.ctx, db, tenant, attempt); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("denied pickup returned %+v, %v", got, err)
	}
}

func (f callbackPickupFixture) bridgeFact() CallbackNativeFact {
	return CallbackNativeFact{Sequence: int64(f.bridge.Sequence), At: f.bridge.At}
}

func (f callbackPickupFixture) assertUnprojected(t *testing.T) {
	t.Helper()
	f.assertCapacityHeld(t)
	f.assertOutbox(t, 0, 0, 0)
	var untouched bool
	f.scan(t, `SELECT j.bridge_seq IS NULL AND j.bridge_at IS NULL AND j.finalized_at IS NULL
		AND c.settled_at IS NULL AND r.state='reserved' FROM v2_voice.callback_joined_attempts j
		JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		WHERE j.tenant_id=$1 AND j.attempt_id=$2`, []any{f.tenant, f.reservation.AttemptID}, &untouched)
	if !untouched {
		t.Fatal("denied or rolled-back pickup changed durable lifecycle state")
	}
}

func (f callbackPickupFixture) assertProjected(t *testing.T, inboxCount int, signedIn bool) {
	t.Helper()
	if signedIn {
		f.assertWorkState(t, "callback_active")
	}
	f.assertOutbox(t, 1, 0, 0)
	assertCallbackReceiptInboxCount(t, f.callbackJoinFixture, inboxCount)
	var exact bool
	f.scan(t, `SELECT j.bridge_seq=$4 AND j.bridge_at=$5 AND j.station_terminal_seq IS NULL
		AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL AND c.settled_at IS NULL AND r.state='connected'
		AND i.state='callback_active' AND i.assigned_agent_id=r.agent_id AND i.revision=$6
		AND e.agent_id=r.agent_id AND e.occurred_at=$5 AND e.revision=$6
		AND q.state='pending' FROM v2_voice.callback_joined_attempts j
		JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		JOIN v2_routing.outbox e ON e.tenant_id=i.tenant_id AND e.interaction_id=i.id AND e.event_kind='interaction.callback_bridged'
		JOIN v2_routing.interactions q ON q.tenant_id=i.tenant_id AND q.id=$3
		WHERE j.tenant_id=$1 AND j.attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID, f.ordinary, f.bridge.Sequence, f.bridge.At, f.revision + 2}, &exact)
	if !exact {
		t.Fatal("projection changed more than the exact pickup or released capacity")
	}
}

func installCallbackPickupCommitFailure(t *testing.T, f callbackPickupFixture) func() {
	t.Helper()
	f.exec(t, `CREATE FUNCTION v2_routing.qa_fail_callback_pickup_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'disposable callback pickup commit fault' USING ERRCODE='23514'; END $$`)
	f.exec(t, `CREATE CONSTRAINT TRIGGER qa_fail_callback_pickup_commit AFTER INSERT ON v2_routing.outbox
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.event_kind='interaction.callback_bridged')
		EXECUTE FUNCTION v2_routing.qa_fail_callback_pickup_commit()`)
	removed := false
	remove := func() {
		if !removed {
			f.exec(t, `DROP TRIGGER qa_fail_callback_pickup_commit ON v2_routing.outbox`)
			f.exec(t, `DROP FUNCTION v2_routing.qa_fail_callback_pickup_commit()`)
			removed = true
		}
	}
	t.Cleanup(remove)
	return remove
}
