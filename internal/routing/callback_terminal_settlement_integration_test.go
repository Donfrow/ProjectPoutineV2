//go:build callbackstationqa

package routing

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/callbackreceipt"
)

const (
	callbackSettlementLogin = "v2_callback_settle_runtime_qa"
	callbackSettlementQuery = `SELECT station_seq,recipient_seq,occurred_at,revision,outcome FROM v2_voice.pilot_project_callback_wrap_up($1::uuid,$2::uuid)`
)

type callbackSettlementResult struct {
	station, recipient, revision int64
	at                           time.Time
	outcome                      string
}

type callbackSettlementFixture struct {
	callbackPickupFixture
}

func TestCallbackTerminalSettlementPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_TERMINAL_SETTLEMENT") != "1" {
		t.Skip("requires the disposable callback terminal settlement pilot")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	settler := openCallbackSettlementRuntime(t, ctx, true)
	pickup := openCallbackPickupRuntime(t, ctx)
	ingress := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	ca := newCallbackReceiptTestCA(t)
	server := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	witness := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	srv := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(ingress, callbackreceipt.ReceiverName))
	client := newCallbackReceiptTestClient(t, srv, witness, ca.roots())
	fingerprint := sha256.Sum256(witness.Leaf.Raw)

	newFixture := func(t *testing.T, ttl time.Duration, project bool) callbackSettlementFixture {
		t.Helper()
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, router, ttl))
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
		trial := callbackSettlementFixture{callbackPickupFixture{f,
			callbackReceiptFixtureFact(t, f, scope, "bridge", 20, scope.Station, scope.Recipient),
			callbackReceiptFixtureFact(t, f, scope, "station_terminal", 30, scope.Station, ""),
			callbackReceiptFixtureFact(t, f, scope, "recipient_terminal", 40, scope.Recipient, ""),
		}}
		if project {
			trial.grantPickup(t, true)
			assertCallbackReceiptSent(t, ctx, client, trial.bridge, "stored")
			trial.assertPickup(t, pickup, "stored")
		}
		return trial
	}
	sendPair := func(t *testing.T, first, second callbackreceipt.Receipt) {
		t.Helper()
		assertCallbackReceiptSent(t, ctx, client, first, "stored")
		assertCallbackReceiptSent(t, ctx, client, second, "stored")
	}

	t.Run("recipient first, after original cutoff and expired agent session", func(t *testing.T) {
		f := newFixture(t, 2*time.Second, true)
		assertCallbackSettlementPermissions(t, f, settler, router.db, ingress, pickup)
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		f.grantSettlement(t)
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		if _, err := owner.ExecContext(ctx, `SELECT pg_sleep(GREATEST(0, EXTRACT(epoch FROM ($1::timestamptz-clock_timestamp())))+.005)`, f.reservation.Deadline); err != nil {
			t.Fatal(err)
		}
		f.recipient.At = f.fact(t, int64(f.recipient.Sequence)).At.UTC()
		f.station.At = f.fact(t, int64(f.station.Sequence)).At.UTC()
		if !f.recipient.At.After(f.reservation.Deadline) || !f.station.At.After(f.reservation.Deadline) {
			t.Fatal("fixture did not exercise terminal evidence after the original bridge cutoff")
		}
		assertCallbackReceiptSent(t, ctx, client, f.recipient, "stored")
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		f.assertProjected(t, 2, true)
		assertCallbackReceiptSent(t, ctx, client, f.station, "stored")
		f.denySettlement(t, settler, f.sibling.request, f.reservation.AttemptID)
		f.denySettlement(t, settler, f.tenant, f.sibling.request)
		f.exec(t, `UPDATE v2_voice.callback_settle_pilot_registry SET enabled=false WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		f.exec(t, `UPDATE v2_voice.callback_settle_pilot_registry SET enabled=true,
			not_before=clock_timestamp()-interval '2 minutes',not_after=clock_timestamp()-interval '1 minute'
			WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		f.grantSettlement(t)
		f.exec(t, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second'
			WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, f.owner.fingerprint[:])
		connection, err := settler.Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer connection.Close()
		f.assertSettlement(t, connection, "stored")
		f.exec(t, `UPDATE v2_voice.callback_settle_pilot_registry SET enabled=false WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.denySettlement(t, connection, f.tenant, f.reservation.AttemptID)
		f.grantSettlement(t)
		f.assertSettlement(t, connection, "replayed")
		f.assertWrap(t, false)
		f.denyStatus(t, f.owner.fingerprint)
		f.denyStatus(t, f.sibling.fingerprint)
		f.denyCompletion(t, f.owner.fingerprint, f.revision+3, f.owner.request, "")
		f.denyCompletion(t, f.sibling.fingerprint, f.revision+3, f.owner.request, "")
	})

	t.Run("station first, deferred rollback and lost result", func(t *testing.T) {
		f := newFixture(t, 0, true)
		f.grantSettlement(t)
		assertCallbackReceiptSent(t, ctx, client, f.station, "stored")
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		f.assertProjected(t, 2, true)
		assertCallbackReceiptSent(t, ctx, client, f.recipient, "stored")
		removeFault := installCallbackSettlementCommitFault(t, f)
		tx, err := settler.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		f.assertSettlement(t, tx, "stored")
		var pgErr *pgconn.PgError
		if err := tx.Commit(); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("deferred terminal settlement fault did not reject commit: %v", err)
		}
		f.assertProjected(t, 3, true)
		removeFault()
		// Exec commits the operation and discards its result. Reopening a fresh
		// pool must read the original, already committed settlement.
		if _, err := settler.ExecContext(ctx, callbackSettlementQuery, f.tenant, f.reservation.AttemptID); err != nil {
			t.Fatal(err)
		}
		f.assertSettlement(t, openCallbackSettlementRuntime(t, ctx, false), "replayed")
		f.assertWrap(t, true)
		f.terminal(t, f.scope.StationLeg, settlementFact(f.station))
		f.terminal(t, f.scope.RecipientLeg, settlementFact(f.recipient))
		f.finalize(t, true, "bridged")
		f.assertWrap(t, true)
	})

	t.Run("parallel exact settlement with an existing Go terminal", func(t *testing.T) {
		f := newFixture(t, 0, true)
		f.grantSettlement(t)
		f.terminal(t, f.scope.StationLeg, settlementFact(f.station))
		sendPair(t, f.recipient, f.station)
		start := make(chan struct{})
		type result struct {
			settlement callbackSettlementResult
			err        error
		}
		results := make(chan result, 2)
		for range 2 {
			go func() {
				<-start
				outcome, err := projectCallbackSettlement(ctx, settler, f.tenant, f.reservation.AttemptID)
				results <- result{outcome, err}
			}()
		}
		close(start)
		seen := map[string]int{}
		for range 2 {
			got := <-results
			f.checkSettlement(t, got.settlement, got.err, got.settlement.outcome)
			seen[got.settlement.outcome]++
		}
		if seen["stored"] != 1 || seen["replayed"] != 1 {
			t.Fatalf("parallel exact settlement outcomes were %v", seen)
		}
		f.assertWrap(t, true)
	})

	t.Run("Go wrap and completion retain the historical settlement", func(t *testing.T) {
		f := newFixture(t, 0, true)
		f.grantSettlement(t)
		sendPair(t, f.station, f.recipient)
		f.terminal(t, f.scope.StationLeg, settlementFact(f.station))
		f.terminal(t, f.scope.RecipientLeg, settlementFact(f.recipient))
		f.finalize(t, true, "bridged")
		f.assertSettlement(t, settler, "replayed")
		f.assertWrap(t, true)
		const disposition = "terminal-settlement-contact"
		if _, err := router.CreateDisposition(ctx, f.tenant, disposition, "Contact reached"); err != nil {
			t.Fatal(err)
		}
		wrap := f.status(t, f.owner.fingerprint)
		f.denyCompletion(t, f.sibling.fingerprint, wrap.Work.Revision, f.owner.request, disposition)
		f.complete(t, wrap.Work.Revision, f.owner.request, disposition)
		f.assertSettlement(t, settler, "replayed")
		f.assertOutbox(t, 1, 1, 1)
		if next := f.next(t, router); next.Work == nil || next.Work.ID != f.ordinary {
			t.Fatal("authorized disposition did not release the held capacity")
		}
	})

	t.Run("inbox bridge and pair alone cannot authorize pickup", func(t *testing.T) {
		f := newFixture(t, 0, false)
		f.grantSettlement(t)
		sendPair(t, f.station, f.recipient)
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		assertCallbackReceiptSent(t, ctx, client, f.bridge, "stored")
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		assertCallbackReceiptInboxCount(t, f.callbackJoinFixture, 3)
		f.assertUnprojected(t)
	})

	t.Run("sequence alone cannot override the joined terminal clock constraints", func(t *testing.T) {
		f := newFixture(t, 0, true)
		f.grantSettlement(t)
		f.station.At = f.bridge.At.Add(-time.Microsecond)
		sendPair(t, f.station, f.recipient)
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		f.assertProjected(t, 3, true)
	})

	t.Run("corrupt inbox and conflicting existing Go facts cannot settle", func(t *testing.T) {
		f := newFixture(t, 0, true)
		f.grantSettlement(t)
		sendPair(t, f.station, f.recipient)
		badDigest := sha256.Sum256([]byte("damaged scratch inbox digest"))
		f.exec(t, `UPDATE v2_voice.callback_receipt_pilot_inbox SET digest=$3
			WHERE tenant_id=$1 AND attempt_id=$2 AND kind='recipient_terminal'`, f.tenant, f.reservation.AttemptID, badDigest[:])
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		f.assertProjected(t, 3, true)
		canonical := sha256.Sum256(callbackReceiptFixtureBody(t, f.recipient))
		f.exec(t, `UPDATE v2_voice.callback_receipt_pilot_inbox SET digest=$3
			WHERE tenant_id=$1 AND attempt_id=$2 AND kind='recipient_terminal'`, f.tenant, f.reservation.AttemptID, canonical[:])
		changed := settlementFact(f.recipient)
		changed.Sequence++
		f.terminal(t, f.scope.RecipientLeg, changed)
		f.denySettlement(t, settler, f.tenant, f.reservation.AttemptID)
		f.assertWorkState(t, "callback_active")
		f.assertOutbox(t, 1, 0, 0)
		var untouched bool
		f.scan(t, `SELECT j.recipient_terminal_seq=$3 AND j.station_terminal_seq IS NULL AND j.finalized_at IS NULL AND c.settled_at IS NULL
			FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
			WHERE j.tenant_id=$1 AND j.attempt_id=$2`, []any{f.tenant, f.reservation.AttemptID, changed.Sequence}, &untouched)
		if !untouched {
			t.Fatal("denied settlement altered an existing exact terminal or settled the claim")
		}
	})
}

func openCallbackSettlementRuntime(t *testing.T, ctx context.Context, assertIsolation bool) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil {
		t.Fatal("invalid disposable terminal settlement database configuration")
	}
	password := os.Getenv("V2_CALLBACK_TERMINAL_SETTLEMENT_PASSWORD")
	if config.User != "station_qa" || password == "" || password == config.Password {
		t.Fatal("terminal settlement cannot share the administrator credential")
	}
	delete(config.RuntimeParams, "role")
	if assertIsolation {
		for login, variable := range map[string]string{
			"station_qa": "", callbackReceiptRuntimeLogin: "V2_CALLBACK_RECEIPT_INGRESS_PASSWORD",
			callbackPickupRuntimeLogin: "V2_CALLBACK_PICKUP_PROJECTION_PASSWORD", "v2_callback_station_runtime_qa": "V2_CALLBACK_STATION_AUTHORITY_PASSWORD",
		} {
			foreign := config.Copy()
			if variable != "" {
				foreign.Password = os.Getenv(variable)
				if foreign.Password == "" && login == "v2_callback_station_runtime_qa" {
					continue
				}
				if foreign.Password == "" || foreign.Password == password {
					t.Fatalf("terminal settlement lacks separate credentials for %s", login)
				}
			}
			// Verify each active login rejects the other role's password.
			assertCallbackSettlementAuthDenied(t, ctx, config, login, password)
			assertCallbackSettlementAuthDenied(t, ctx, config, callbackSettlementLogin, foreign.Password)
		}
	}
	config.User, config.Password = callbackSettlementLogin, password
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	var login, effective, database string
	if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&login, &effective, &database); err != nil || login != callbackSettlementLogin || effective != login || database != config.Database {
		t.Fatal("could not authenticate as the exact disposable terminal settlement login")
	}
	return db
}

func assertCallbackSettlementAuthDenied(t *testing.T, ctx context.Context, config *pgx.ConnConfig, login, password string) {
	t.Helper()
	foreign := config.Copy()
	foreign.User, foreign.Password = login, password
	conn, err := pgx.ConnectConfig(ctx, foreign)
	if err == nil {
		_ = conn.Close(ctx)
		t.Fatalf("a foreign password authenticated as %s", login)
	}
	var authErr *pgconn.PgError
	if !errors.As(err, &authErr) || authErr.Code != "28P01" {
		t.Fatalf("foreign credential for %s did not receive password denial", login)
	}
}

func assertCallbackSettlementPermissions(t *testing.T, f callbackSettlementFixture, settler *sql.DB, denied ...*sql.DB) {
	t.Helper()
	for _, role := range []string{"station_qa", "v2_routing", "v2_callback_settle_executor", callbackReceiptRuntimeLogin, callbackPickupRuntimeLogin} {
		_, err := settler.ExecContext(f.ctx, `SET ROLE `+role)
		assertCallbackReceiptSQLDenied(t, "settlement role elevation", err)
	}
	for _, query := range []string{
		`UPDATE v2_voice.callback_settle_pilot_registry SET enabled=true`,
		`SELECT * FROM v2_voice.callback_receipt_pilot_inbox`,
		`UPDATE v2_voice.callback_joined_attempts SET finalized_at=clock_timestamp()`,
		`UPDATE v2_voice.callback_station_claims SET settled_at=clock_timestamp()`,
		`UPDATE v2_voice.callback_reservations SET state='completed'`,
		`UPDATE v2_routing.interactions SET state='callback_wrap_up'`,
		`DELETE FROM v2_routing.outbox`,
	} {
		_, err := settler.ExecContext(f.ctx, query)
		assertCallbackReceiptSQLDenied(t, "settlement direct table access", err)
	}
	for _, other := range denied {
		_, err := projectCallbackSettlement(f.ctx, other, f.tenant, f.reservation.AttemptID)
		assertCallbackReceiptSQLDenied(t, "foreign settlement invocation", err)
	}
	_, err := settler.ExecContext(f.ctx, `SELECT * FROM v2_voice.pilot_project_callback_wrap_up($1::uuid,$2::uuid,$3::bytea)`,
		f.tenant, f.reservation.AttemptID, callbackReceiptFixtureBody(t, f.station))
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42883" {
		t.Fatalf("settlement exposed a caller-supplied evidence signature: %v", err)
	}
}

func projectCallbackSettlement(ctx context.Context, db callbackPickupQueryer, tenant, attempt string) (callbackSettlementResult, error) {
	var got callbackSettlementResult
	err := db.QueryRowContext(ctx, callbackSettlementQuery, tenant, attempt).Scan(&got.station, &got.recipient, &got.at, &got.revision, &got.outcome)
	return got, err
}

func (f callbackSettlementFixture) grantSettlement(t *testing.T) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_settle_pilot_registry (role_oid,tenant_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,true,clock_timestamp()-interval '1 minute',clock_timestamp()+interval '1 minute'
		FROM pg_catalog.pg_roles WHERE rolname=$3 ON CONFLICT (role_oid,tenant_id,attempt_id) DO UPDATE
		SET enabled=EXCLUDED.enabled,not_before=EXCLUDED.not_before,not_after=EXCLUDED.not_after`,
		f.tenant, f.reservation.AttemptID, callbackSettlementLogin)
}

func (f callbackSettlementFixture) denySettlement(t *testing.T, db callbackPickupQueryer, tenant, attempt string) {
	t.Helper()
	if got, err := projectCallbackSettlement(f.ctx, db, tenant, attempt); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("denied settlement returned %+v, %v", got, err)
	}
}

func (f callbackSettlementFixture) assertSettlement(t *testing.T, db callbackPickupQueryer, outcome string) {
	t.Helper()
	got, err := projectCallbackSettlement(f.ctx, db, f.tenant, f.reservation.AttemptID)
	f.checkSettlement(t, got, err, outcome)
}

func (f callbackSettlementFixture) checkSettlement(t *testing.T, got callbackSettlementResult, err error, outcome string) {
	t.Helper()
	if err != nil || got.outcome != outcome || got.station != int64(f.station.Sequence) || got.recipient != int64(f.recipient.Sequence) ||
		!got.at.Equal(f.wrapAt()) || got.revision != f.revision+3 {
		t.Fatalf("settlement returned %+v, %v; want exact %s terminal pair and revision %d", got, err, outcome, f.revision+3)
	}
}

func (f callbackSettlementFixture) wrapAt() time.Time {
	if f.station.At.After(f.recipient.At) {
		return f.station.At
	}
	return f.recipient.At
}

func settlementFact(receipt callbackreceipt.Receipt) CallbackNativeFact {
	return CallbackNativeFact{Sequence: int64(receipt.Sequence), At: receipt.At}
}

func (f callbackSettlementFixture) assertWrap(t *testing.T, signedIn bool) {
	t.Helper()
	if signedIn {
		f.assertWorkState(t, "callback_wrap_up")
	}
	f.assertOutbox(t, 1, 1, 0)
	assertCallbackReceiptInboxCount(t, f.callbackJoinFixture, 3)
	var exact bool
	f.scan(t, `SELECT j.bridge_seq=$4 AND j.bridge_at=$5 AND j.station_terminal_seq=$6 AND j.station_terminal_at=$7
		AND j.recipient_terminal_seq=$8 AND j.recipient_terminal_at=$9 AND j.final_outcome='bridged' AND j.finalized_at IS NOT NULL
		AND c.settled_at IS NOT NULL AND c.settlement_kind='station-terminal' AND c.station_leg=j.station_leg AND c.evidence_at=$7
		AND r.state='connected' AND i.state='callback_wrap_up' AND i.assigned_agent_id=r.agent_id AND i.revision=$10
		AND e.agent_id=r.agent_id AND e.occurred_at=$11 AND e.revision=$10 AND q.state='pending'
		FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		JOIN v2_routing.outbox e ON e.tenant_id=i.tenant_id AND e.interaction_id=i.id AND e.event_kind='interaction.callback_wrap_up'
		JOIN v2_routing.interactions q ON q.tenant_id=i.tenant_id AND q.id=$3 WHERE j.tenant_id=$1 AND j.attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID, f.ordinary, f.bridge.Sequence, f.bridge.At, f.station.Sequence, f.station.At,
			f.recipient.Sequence, f.recipient.At, f.revision + 3, f.wrapAt()}, &exact)
	if !exact {
		t.Fatal("settlement did not preserve exact evidence or Wrap-up capacity")
	}
}

func installCallbackSettlementCommitFault(t *testing.T, f callbackSettlementFixture) func() {
	t.Helper()
	f.exec(t, `CREATE FUNCTION v2_routing.qa_fail_callback_settle_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'disposable callback settlement commit fault' USING ERRCODE='23514'; END $$`)
	f.exec(t, `CREATE CONSTRAINT TRIGGER qa_fail_callback_settle_commit AFTER INSERT ON v2_routing.outbox
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.event_kind='interaction.callback_wrap_up')
		EXECUTE FUNCTION v2_routing.qa_fail_callback_settle_commit()`)
	removed := false
	remove := func() {
		if !removed {
			f.exec(t, `DROP TRIGGER qa_fail_callback_settle_commit ON v2_routing.outbox`)
			f.exec(t, `DROP FUNCTION v2_routing.qa_fail_callback_settle_commit()`)
			removed = true
		}
	}
	t.Cleanup(remove)
	return remove
}
