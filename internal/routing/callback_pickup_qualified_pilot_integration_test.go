//go:build callbackstationqa

package routing

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
)

const (
	qualifiedPickupHistoryRole  = "v2_callback_pickup_history_runtime_qa"
	qualifiedPickupHistoryQuery = `SELECT outcome,pickup_visits,logical_callbacks FROM
		v2_history.pilot_count_qualified_callback_pickups($1::uuid,$2::bytea,$3::uuid,$4::timestamptz,$5::timestamptz)`
)

func TestCallbackQualifiedPickupHistoryPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_PICKUP_QUALIFIED_HISTORY_QA") != "1" {
		t.Skip("requires disposable authenticated pickup and History projection")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	reader := openQualifiedPickupHistoryLogin(t, ctx, owner)
	_, denied := reader.ExecContext(ctx, `SELECT event_id FROM v2_history.events LIMIT 0`)
	assertCallbackReceiptSQLDenied(t, "direct History table read by aggregate-only login", denied)
	lanes := openCallbackOutcomeHistory(t, ctx, owner)
	staff := identity.New(openQualifiedPickupHistoryRole(t, "v2_identity"))
	grants := operations.New(openQualifiedPickupHistoryRole(t, "v2_ops_scope"), nil, nil)
	pickup := openCallbackPickupRuntime(t, ctx)
	ingress := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	ca := newCallbackReceiptTestCA(t)
	witness := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	server := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	srv := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(ingress, callbackreceipt.ReceiverName))
	client := newCallbackReceiptTestClient(t, srv, witness, ca.roots())
	fingerprint := sha256.Sum256(witness.Leaf.Raw)

	newFixture := func(t *testing.T) callbackPickupFixture {
		t.Helper()
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, router, 0))
		f.exec(t, `UPDATE v2_identity.tenants SET slug=$2 WHERE id=$1`, f.tenant, "hqa-"+f.tenant)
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
		return callbackPickupFixture{callbackJoinFixture: f,
			bridge:    callbackReceiptFixtureFact(t, f, scope, "bridge", 20, scope.Station, scope.Recipient),
			station:   callbackReceiptFixtureFact(t, f, scope, "station_terminal", 30, scope.Station, ""),
			recipient: callbackReceiptFixtureFact(t, f, scope, "recipient_terminal", 40, scope.Recipient, "")}
	}

	t.Run("qualified pickup replay and current scope", func(t *testing.T) {
		f := newFixture(t)
		f.grantPickup(t, true)
		assertCallbackReceiptSent(t, ctx, client, f.bridge, "stored")
		f.assertPickup(t, pickup, "stored")
		f.assertPickup(t, pickup, "replayed")
		reporter, reportToken := qualifiedPickupHistoryStaff(t, ctx, staff, f.tenant, "reporting")
		supervisor, supervisorToken := qualifiedPickupHistoryStaff(t, ctx, staff, f.tenant, "supervisor")
		reportHash, supervisorHash := sha256.Sum256([]byte(reportToken)), sha256.Sum256([]byte(supervisorToken))
		from, to := f.bridge.At, f.bridge.At.Add(time.Microsecond)
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, reportHash[:], f.queue, from, to, 0)
		event := replayQualifiedPickupHistory(t, ctx, lanes, f)
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, reportHash[:], f.queue, from, to, 1)
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, reportHash[:], f.queue, from.Add(-time.Microsecond), from, 0)
		assertQualifiedPickupDenied(t, ctx, reader, f.tenant, reportHash[:], f.queue, from, from.Add(32*24*time.Hour))
		assertQualifiedPickupDenied(t, ctx, reader, f.tenant, supervisorHash[:], f.queue, from, to)
		assertQualifiedPickupDenied(t, ctx, reader, f.tenant, f.owner.fingerprint[:], f.queue, from, to)

		var otherQueue, foreignQueue string
		f.scan(t, `INSERT INTO v2_routing.queues (tenant_id,name) VALUES ($1,'Other local queue') RETURNING id::text`, []any{f.tenant}, &otherQueue)
		f.scan(t, `INSERT INTO v2_routing.queues (tenant_id,name) VALUES ($1,'Foreign opened queue') RETURNING id::text`, []any{lanes.otherTenant}, &foreignQueue)
		if f.revision < 2 {
			t.Fatal("qualified pickup fixture needs room for a prior non-pickup reservation")
		}
		f.exec(t, `INSERT INTO v2_voice.callback_reservations
			(tenant_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline,state)
			SELECT tenant_id,interaction_id,binding,queue_id,agent_id,offer_revision-1,gen_random_uuid(),session_hash,
				$3::timestamptz-interval '1 second','cancelled'
			FROM v2_voice.callback_reservations WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID, from)
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, reportHash[:], f.queue, from, to, 1)
		// Deliberately alter the task's mutable queue under the disposable
		// owner. An opened queue must still be the immutable visit queue.
		f.exec(t, `UPDATE v2_routing.interactions SET queue_id=$3 WHERE tenant_id=$1 AND id=$2`, f.tenant, f.callback, otherQueue)
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, reportHash[:], f.queue, from, to, 1)
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, reportHash[:], otherQueue, from, to, 0)
		f.exec(t, `UPDATE v2_routing.interactions SET queue_id=$3 WHERE tenant_id=$1 AND id=$2`, f.tenant, f.callback, f.queue)
		assertQualifiedPickupDenied(t, ctx, reader, f.tenant, reportHash[:], foreignQueue, from, to)
		assertQualifiedPickupDenied(t, ctx, reader, lanes.otherTenant, reportHash[:], foreignQueue, from, to)
		if _, err := grants.ReplaceScopes(ctx, f.tenant, supervisor.ID, []string{f.queue}); err != nil {
			t.Fatal("grant exact opened callback queue:", err)
		}
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, supervisorHash[:], f.queue, from, to, 1)
		assertQualifiedPickupDenied(t, ctx, reader, f.tenant, supervisorHash[:], otherQueue, from, to)
		if _, err := grants.ReplaceScopes(ctx, f.tenant, supervisor.ID, []string{otherQueue}); err != nil {
			t.Fatal("revoke original queue on the same authorization:", err)
		}
		assertQualifiedPickupDenied(t, ctx, reader, f.tenant, supervisorHash[:], f.queue, from, to)
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, supervisorHash[:], otherQueue, from, to, 0)
		assertQualifiedPickupOverflow(t, ctx, lanes, reader, event, reportHash[:], f.queue, from, to)
		f.exec(t, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second'
			WHERE tenant_id=$1 AND user_id=$2 AND token_hash=$3`, f.tenant, reporter.ID, reportHash[:])
		assertQualifiedPickupDenied(t, ctx, reader, f.tenant, reportHash[:], f.queue, from, to)
		assertQualifiedPickupHistoryUnchanged(t, f, event)
	})

	t.Run("matched outbox without native receipt earns no pickup", func(t *testing.T) {
		f := newFixture(t)
		f.recordBridge(t, f.bridgeFact())
		event := replayQualifiedPickupHistory(t, ctx, lanes, f)
		_, token := qualifiedPickupHistoryStaff(t, ctx, staff, f.tenant, "reporting")
		hash := sha256.Sum256([]byte(token))
		from, to := f.bridge.At, f.bridge.At.Add(time.Microsecond)
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, hash[:], f.queue, from, to, 0)
		wrong := f.bridge
		wrong.Scope.Recipient = f.sibling.request
		wrong.Peer = wrong.Scope.Recipient
		assertCallbackReceiptHTTPStatus(t, ctx, client, callbackReceiptFixtureBody(t, wrong), http.StatusForbidden, nil)
		assertQualifiedPickupCount(t, ctx, reader, f.tenant, hash[:], f.queue, from, to, 0)
		assertQualifiedPickupHistoryUnchanged(t, f, event)
	})
}

func openQualifiedPickupHistoryLogin(t *testing.T, ctx context.Context, owner *sql.DB) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil || config.User != "station_qa" || !strings.HasPrefix(config.Database, "ppv2_offer_qa_") {
		t.Fatal("expected a disposable qualified History database")
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		t.Fatal(err)
	}
	config.User, config.Password = qualifiedPickupHistoryRole, hex.EncodeToString(secret[:])
	if _, err := owner.ExecContext(ctx, "ALTER ROLE "+qualifiedPickupHistoryRole+" PASSWORD '"+config.Password+"'"); err != nil {
		t.Fatal("could not provision the dedicated History read login")
	}
	delete(config.RuntimeParams, "role")
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	var actual bool
	if err := db.QueryRowContext(ctx, "SELECT session_user=$1 AND current_user=$1", qualifiedPickupHistoryRole).Scan(&actual); err != nil || !actual {
		t.Fatal("qualified History reader did not use its dedicated authenticated login")
	}
	return db
}

func openQualifiedPickupHistoryRole(t *testing.T, role string) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil {
		t.Fatal("could not parse the disposable database credentials")
	}
	db := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE "+pgx.Identifier{role}.Sanitize())
		return err
	}))
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func qualifiedPickupHistoryStaff(t *testing.T, ctx context.Context, store *identity.Store, tenant, role string) (identity.Staff, string) {
	t.Helper()
	const password = "Isolated callback history fixture password"
	email := role + "@callback-history.invalid"
	account, err := store.CreateStaff(ctx, tenant, identity.AccountInput{Email: email, DisplayName: "Callback History " + role, Password: password}, role)
	if err != nil {
		t.Fatal("create the exact History reader:", err)
	}
	session, token, err := store.Login(ctx, "hqa-"+tenant, email, password)
	if err != nil || token == "" || session.UserID != account.ID || session.Role != role || session.TenantID != tenant {
		t.Fatal("authenticate the exact History reader:", err)
	}
	return account, token
}

func assertQualifiedPickupCount(t *testing.T, ctx context.Context, db *sql.DB, tenant string, hash []byte, queue string, from, to time.Time, count int64) {
	t.Helper()
	var outcome string
	var visits, logical int64
	if err := db.QueryRowContext(ctx, qualifiedPickupHistoryQuery, tenant, hash, queue, from, to).Scan(&outcome, &visits, &logical); err != nil ||
		outcome != "ok" || visits != count || logical != count {
		t.Fatalf("qualified volume and logical callback counts = %q %d/%d, want ok %d/%d: %v", outcome, visits, logical, count, count, err)
	}
}

func assertQualifiedPickupDenied(t *testing.T, ctx context.Context, db *sql.DB, tenant string, hash []byte, queue string, from, to time.Time) {
	t.Helper()
	var outcome string
	var visits, logical sql.NullInt64
	if err := db.QueryRowContext(ctx, qualifiedPickupHistoryQuery, tenant, hash, queue, from, to).Scan(&outcome, &visits, &logical); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("out-of-scope or malformed History read was not a uniform denial: outcome=%q counts=%t/%t err=%v", outcome, visits.Valid, logical.Valid, err)
	}
}

func assertQualifiedPickupOverflow(t *testing.T, ctx context.Context, lanes *callbackOutcomeHistory, reader *sql.DB,
	pickup history.Event, hash []byte, queue string, from, to time.Time) {
	t.Helper()
	// Model malformed upstream candidates with real projector writes. Only
	// the original event has a matching typed pickup and committed outbox.
	for i := 1; i <= 512; i++ {
		extra := pickup
		extra.EventID = fmt.Sprintf("7bb41d70-6339-4ae5-97c0-%012x", i)
		extra.Revision += int64(i + 100)
		body, err := json.Marshal(extra)
		if err != nil {
			t.Fatal(err)
		}
		lanes.sequence++
		if err := history.Project(ctx, lanes.projector, extra.Subject(), body, lanes.sequence); err != nil {
			t.Fatal("project the bounded candidate cohort:", err)
		}
		if i == 511 {
			assertQualifiedPickupCount(t, ctx, reader, pickup.TenantID, hash, queue, from, to, 1)
		}
	}
	var outcome string
	var visits, logical sql.NullInt64
	if err := reader.QueryRowContext(ctx, qualifiedPickupHistoryQuery, pickup.TenantID, hash, queue, from, to).
		Scan(&outcome, &visits, &logical); err != nil || outcome != "overflow" || visits.Valid || logical.Valid {
		t.Fatalf("513 candidates did not return overflow with no partial counts: %q %+v/%+v, %v", outcome, visits, logical, err)
	}
}

func replayQualifiedPickupHistory(t *testing.T, ctx context.Context, lanes *callbackOutcomeHistory, fixture callbackPickupFixture) history.Event {
	t.Helper()
	var original []byte
	var pickup history.Event
	lost := errors.New("History publish accepted the pickup but its acknowledgement was lost")
	publish := func(ctx context.Context, event history.Event) (int64, error) {
		body, err := json.Marshal(event)
		if err != nil {
			return 0, err
		}
		if event.TenantID != fixture.tenant {
			t.Fatal("History relay attempted to publish a sibling tenant")
		}
		lanes.sequence++
		if err := history.Project(ctx, lanes.projector, event.Subject(), body, lanes.sequence); err != nil {
			return 0, err
		}
		if event.Kind != "interaction.callback_bridged" {
			return lanes.sequence, nil
		}
		if event.InteractionID != fixture.callback || event.Revision != fixture.revision+2 || !event.OccurredAt.Equal(fixture.bridge.At) {
			t.Fatal("History relay changed the original exact pickup scope")
		}
		if original == nil {
			original, pickup = body, event
			return 0, lost
		}
		if !bytes.Equal(original, body) {
			t.Fatal("History relay changed the exact pickup on redelivery")
		}
		return lanes.sequence, nil
	}
	ackLost := 0
	for count := 0; count < 20; count++ {
		delivered, err := history.RelayOne(ctx, lanes.relay, fixture.tenant, publish)
		if errors.Is(err, lost) && !delivered {
			ackLost++
			continue
		}
		if err != nil {
			t.Fatal("publish actual qualified pickup History event:", err)
		}
		if !delivered {
			if ackLost != 1 || pickup.EventID == "" {
				t.Fatal("History did not deliver and replay one exact pickup under a lost acknowledgement")
			}
			return pickup
		}
	}
	t.Fatal("actual History relay did not reach an empty cursor")
	return history.Event{}
}

func assertQualifiedPickupHistoryUnchanged(t *testing.T, fixture callbackPickupFixture, event history.Event) {
	t.Helper()
	var count int
	fixture.scan(t, `SELECT count(*) FROM v2_history.events h JOIN v2_history.delivery d USING (tenant_id,event_id)
		WHERE h.tenant_id=$1 AND h.event_id=$2 AND h.interaction_id=$3 AND h.revision=$4
		AND h.kind='interaction.callback_bridged' AND h.occurred_at=$5`,
		[]any{fixture.tenant, event.EventID, fixture.callback, fixture.revision + 2, fixture.bridge.At}, &count)
	if count != 1 {
		t.Fatal("qualified reads or History replay changed the original durable pickup")
	}
	fixture.assertOutbox(t, 1, 0, 0)
	fixture.assertWorkState(t, "callback_active")
}
