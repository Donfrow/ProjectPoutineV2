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
	callbackNoAnswerClassifier  = "v2_callback_no_answer_runtime_qa"
	classifyCallbackNoAnswerSQL = `SELECT station_seq,recipient_seq,timer_utc_micros,classified_at,outcome
		FROM v2_voice.pilot_classify_callback_no_answer($1::uuid,$2::uuid)`
)

type callbackNoAnswerClassification struct {
	station, recipient, timer int64
	classifiedAt              time.Time
	outcome                   string
}

type callbackNoAnswerFixture struct {
	callbackTimerIngressFixture
	ordinaryReceipts, timerReceipts *http.Client
	priorOutbox                     int
}

func TestCallbackNoAnswerClassificationPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_NO_ANSWER_CLASSIFICATION") != "1" {
		t.Skip("requires the disposable callback no-answer classification pilot")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	classifier := openCallbackNoAnswerClassifier(t, ctx)
	legacy := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	timer := openCallbackTimerReceiptRuntime(t, ctx)
	ca := newCallbackReceiptTestCA(t)
	server := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	legacyServer := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(legacy, callbackreceipt.ReceiverName))
	timerServer := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(timer, callbackreceipt.ReceiverName))
	newFixture := func(t *testing.T, authorizeBridge bool) callbackNoAnswerFixture {
		t.Helper()
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, router, 2*time.Second))
		f.begin(t)
		if authorizeBridge {
			f.authorize(t)
		}
		scope := callbackreceipt.Scope{
			Tenant: f.tenant, Binding: f.binding, Observation: f.scope.Station.ObservationID,
			Runtime: f.scope.Station.RuntimeID, AdapterBoot: f.scope.Station.AdapterBoot, SwitchCore: f.scope.Station.SwitchCore,
			Attempt: f.reservation.AttemptID, Station: f.scope.StationLeg, Recipient: f.scope.RecipientLeg,
			TokenDigest: hex.EncodeToString(f.scope.TokenDigest[:]), Deadline: f.reservation.Deadline,
			ParkAt: f.park.At, ParkSequence: uint64(f.park.Sequence),
		}
		typed := callbackReceiptFixtureFact(t, f, scope, "recipient_no_answer", 40, scope.Recipient, "")
		typed.TimerUTCMicros = f.fact(t, 41).At.UnixMicro()
		trial := callbackTimerIngressFixture{f, typed,
			callbackReceiptFixtureFact(t, f, scope, "recipient_terminal", 50, scope.Recipient, ""),
			callbackReceiptFixtureFact(t, f, scope, "station_terminal", 60, scope.Station, ""),
			callbackReceiptFixtureFact(t, f, scope, "bridge", 20, scope.Station, scope.Recipient),
		}
		ordinaryLeaf := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
		timerLeaf := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
		trial.grant(t, ordinaryLeaf, callbackReceiptRuntimeLogin)
		trial.grant(t, timerLeaf, callbackTimerReceiptLogin)
		var priorOutbox int
		f.scan(t, `SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1`, []any{f.tenant}, &priorOutbox)
		return callbackNoAnswerFixture{trial, newCallbackReceiptTestClient(t, legacyServer, ordinaryLeaf, ca.roots()),
			newCallbackReceiptTestClient(t, timerServer, timerLeaf, ca.roots()), priorOutbox}
	}

	t.Run("typed recipient first classifies only after cutoff and replays through ordinary expiry", func(t *testing.T) {
		f := newFixture(t, false)
		f.storeRecipient(t)
		f.storeStation(t)
		f.grantClassification(t)
		f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
		f.assertHeldClassification(t, "", 0, 2, false)
		waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
		first := f.classify(t, classifier, "stored")
		f.assertExactClassification(t, first)
		f.assertHeldClassification(t, "", 1, 2, false)
		// Run the real routing expiry transition only after observing that
		// classification itself did not write the stop reason or free the slot.
		f.assertCapacityHeld(t)
		f.assertHeldClassification(t, "expired", 1, 2, false)
		f.requireSameClassification(t, first, f.classify(t, classifier, "replayed"))
		f.exec(t, `UPDATE v2_voice.callback_no_answer_pilot_registry SET enabled=false WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
		f.assertHeldClassification(t, "expired", 1, 2, false)
	})

	t.Run("station first with independent raw clock, rollback and concurrent exact replay", func(t *testing.T) {
		f := newFixture(t, false)
		// A and B have independent native ordinals and cached UTC. Neither
		// need agree with the fresh UTC sampled at the recipient timer.
		f.station.Sequence = f.noAnswer.Sequence - 5
		f.station.At = f.park.At.Add(-time.Microsecond)
		f.noAnswer.At = f.park.At.Add(-2 * time.Microsecond)
		f.storeStation(t)
		f.storeRecipient(t)
		f.grantClassification(t)
		waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
		f.assertCapacityHeld(t)
		f.assertHeldClassification(t, "expired", 0, 2, false)
		remove := installNoAnswerClassificationCommitFault(t, f)
		tx, err := classifier.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		f.classify(t, tx, "stored")
		var pgErr *pgconn.PgError
		if err := tx.Commit(); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("deferred classification fault did not abort commit: %v", err)
		}
		f.assertHeldClassification(t, "expired", 0, 2, false)
		remove()
		first, second := runCallbackEndRace(func() (callbackNoAnswerClassification, error) {
			return readCallbackNoAnswerClassification(ctx, classifier, f.tenant, f.reservation.AttemptID)
		})
		if first.value.outcome != "stored" {
			first, second = second, first
		}
		f.checkClassification(t, first.value, first.err, "stored")
		f.checkClassification(t, second.value, second.err, "replayed")
		f.requireSameClassification(t, first.value, second.value)
		f.assertExactClassification(t, first.value)
		f.assertHeldClassification(t, "expired", 1, 2, false)
	})

	t.Run("actual runtime denies unregistered scope, role, revocation and Repeatable Read", func(t *testing.T) {
		f := newFixture(t, false)
		f.storeStation(t)
		f.storeRecipient(t)
		assertNoAnswerClassificationPermissions(t, f, classifier, router.db, legacy, timer)
		waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
		f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
		f.grantClassification(t)
		f.denyClassification(t, classifier, f.sibling.request, f.reservation.AttemptID)
		f.denyClassification(t, classifier, f.tenant, f.sibling.request)
		f.exec(t, `UPDATE v2_voice.callback_no_answer_pilot_registry SET enabled=false WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
		f.grantClassification(t)
		f.exec(t, `UPDATE v2_voice.callback_no_answer_pilot_registry SET not_before=clock_timestamp()-interval '2 minutes',
			not_after=clock_timestamp()-interval '1 minute' WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
		f.grantClassification(t)
		stale, err := classifier.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		if err != nil {
			t.Fatal(err)
		}
		defer stale.Rollback()
		var snapshot string
		if err := stale.QueryRowContext(ctx, `SELECT pg_current_snapshot()::text`).Scan(&snapshot); err != nil || snapshot == "" {
			t.Fatalf("could not establish real Repeatable Read snapshot: %v", err)
		}
		f.denyClassification(t, stale, f.tenant, f.reservation.AttemptID)
		if err := stale.Rollback(); err != nil {
			t.Fatal(err)
		}
		f.assertHeldClassification(t, "", 0, 2, false)
		f.assertExactClassification(t, f.classify(t, classifier, "stored"))
	})

	for _, missing := range []string{"station", "typed recipient"} {
		t.Run("missing "+missing+" leaves capacity held", func(t *testing.T) {
			f := newFixture(t, false)
			if missing == "station" {
				f.storeRecipient(t)
			} else {
				f.storeStation(t)
			}
			f.grantClassification(t)
			waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
			f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
			f.assertCapacityHeld(t)
			f.assertHeldClassification(t, "expired", 0, 1, false)
		})
	}

	t.Run("generic recipient cannot substitute for typed timer evidence", func(t *testing.T) {
		f := newFixture(t, false)
		f.storeStation(t)
		assertCallbackReceiptSent(t, ctx, f.ordinaryReceipts, f.genericRecipient, "stored")
		f.grantClassification(t)
		waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
		f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
		f.assertHeldClassification(t, "", 0, 2, false)
	})

	t.Run("noncanonical and wrong digest inbox proof never classify", func(t *testing.T) {
		f := newFixture(t, false)
		f.storeStation(t)
		f.storeRecipient(t)
		f.grantClassification(t)
		waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
		wrong := sha256.Sum256([]byte("damaged test proof"))
		f.exec(t, `UPDATE v2_voice.callback_receipt_pilot_inbox SET digest=$3
			WHERE tenant_id=$1 AND attempt_id=$2 AND kind='recipient_no_answer'`, f.tenant, f.reservation.AttemptID, wrong[:])
		f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
		body := append(callbackReceiptFixtureBody(t, f.noAnswer), ' ')
		digest := sha256.Sum256(body)
		f.exec(t, `UPDATE v2_voice.callback_receipt_pilot_inbox SET canonical_body=$3,digest=$4
			WHERE tenant_id=$1 AND attempt_id=$2 AND kind='recipient_no_answer'`, f.tenant, f.reservation.AttemptID, body, digest[:])
		f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
		f.assertHeldClassification(t, "", 0, 2, false)
	})

	for _, earlier := range []bool{true, false} {
		name := "bridge claim after exact timer cannot classify"
		if earlier {
			name = "bridge claim before exact timer cannot classify"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, earlier)
			f.storeRecipient(t)
			if !earlier {
				f.authorize(t)
			}
			f.storeStation(t)
			f.grantClassification(t)
			waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
			f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
			f.assertHeldClassification(t, "", 0, 2, true)
		})
	}

	for _, stopped := range []string{"cancelled", "withdrawn", "session-ended"} {
		t.Run(stopped+" after authenticated receipts prevents classification", func(t *testing.T) {
			f := newFixture(t, false)
			f.storeStation(t)
			f.storeRecipient(t)
			f.grantClassification(t)
			switch stopped {
			case "cancelled":
				if got, err := router.CancelCallback(ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint); err != nil || got.State != "reserved" {
					t.Fatalf("real cancellation did not retain protected callback capacity: %+v, %v", got, err)
				}
			case "withdrawn":
				f.exec(t, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp() WHERE tenant_id=$1 AND generation=$2`, f.tenant, f.binding)
				f.assertCapacityHeld(t)
			case "session-ended":
				f.exec(t, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, f.owner.fingerprint[:])
				f.assertCapacityHeld(t)
			}
			f.assertHeldClassification(t, stopped, 0, 2, false)
			waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
			f.denyClassification(t, classifier, f.tenant, f.reservation.AttemptID)
			f.assertHeldClassification(t, stopped, 0, 2, false)
		})
	}
}

func openCallbackNoAnswerClassifier(t *testing.T, ctx context.Context) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	password := os.Getenv("V2_CALLBACK_NO_ANSWER_CLASSIFICATION_PASSWORD")
	if err != nil || config.User != "station_qa" || password == "" || password == config.Password ||
		password == os.Getenv("V2_CALLBACK_TIMER_RECEIPT_INGRESS_PASSWORD") || password == os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD") {
		t.Fatal("no-answer classification requires its own disposable credential")
	}
	delete(config.RuntimeParams, "role")
	for _, role := range []string{config.User, callbackReceiptRuntimeLogin, callbackTimerReceiptLogin} {
		assertCallbackSettlementAuthDenied(t, ctx, config, role, password)
	}
	config.User, config.Password = callbackNoAnswerClassifier, password
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	var user, effective, database string
	if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&user, &effective, &database); err != nil ||
		user != callbackNoAnswerClassifier || effective != user || database != config.Database {
		t.Fatal("could not authenticate as the actual disposable no-answer classifier")
	}
	return db
}

func (f callbackNoAnswerFixture) grantClassification(t *testing.T) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_no_answer_pilot_registry (role_oid,tenant_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,true,clock_timestamp()-interval '1 minute',clock_timestamp()+interval '1 minute'
		FROM pg_catalog.pg_roles WHERE rolname=$3 ON CONFLICT (role_oid,tenant_id,attempt_id) DO UPDATE
		SET enabled=EXCLUDED.enabled,not_before=EXCLUDED.not_before,not_after=EXCLUDED.not_after`,
		f.tenant, f.reservation.AttemptID, callbackNoAnswerClassifier)
}

func (f callbackNoAnswerFixture) storeRecipient(t *testing.T) {
	t.Helper()
	assertCallbackReceiptSent(t, f.ctx, f.timerReceipts, f.noAnswer, "stored")
}

func (f callbackNoAnswerFixture) storeStation(t *testing.T) {
	t.Helper()
	assertCallbackReceiptSent(t, f.ctx, f.ordinaryReceipts, f.station, "stored")
}

func readCallbackNoAnswerClassification(ctx context.Context, db callbackPickupQueryer, tenant, attempt string) (callbackNoAnswerClassification, error) {
	var got callbackNoAnswerClassification
	err := db.QueryRowContext(ctx, classifyCallbackNoAnswerSQL, tenant, attempt).
		Scan(&got.station, &got.recipient, &got.timer, &got.classifiedAt, &got.outcome)
	return got, err
}

func (f callbackNoAnswerFixture) classify(t *testing.T, db callbackPickupQueryer, outcome string) callbackNoAnswerClassification {
	t.Helper()
	got, err := readCallbackNoAnswerClassification(f.ctx, db, f.tenant, f.reservation.AttemptID)
	f.checkClassification(t, got, err, outcome)
	return got
}

func (f callbackNoAnswerFixture) checkClassification(t *testing.T, got callbackNoAnswerClassification, err error, outcome string) {
	t.Helper()
	if err != nil || got.outcome != outcome || got.station != int64(f.station.Sequence) || got.recipient != int64(f.noAnswer.Sequence) ||
		got.timer != f.noAnswer.TimerUTCMicros || got.classifiedAt.Before(f.reservation.Deadline) {
		t.Fatalf("classifier did not return the exact post-cutoff %s result: %+v, %v", outcome, got, err)
	}
}

func (f callbackNoAnswerFixture) denyClassification(t *testing.T, db callbackPickupQueryer, tenant, attempt string) {
	t.Helper()
	if got, err := readCallbackNoAnswerClassification(f.ctx, db, tenant, attempt); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("denied no-answer classifier returned %+v, %v", got, err)
	}
}

func (f callbackNoAnswerFixture) requireSameClassification(t *testing.T, original, replay callbackNoAnswerClassification) {
	t.Helper()
	if original.station != replay.station || original.recipient != replay.recipient || original.timer != replay.timer ||
		!original.classifiedAt.Equal(replay.classifiedAt) {
		t.Fatal("classification replay changed the durable exact result")
	}
}

func (f callbackNoAnswerFixture) assertExactClassification(t *testing.T, expected callbackNoAnswerClassification) {
	t.Helper()
	station := sha256.Sum256(callbackReceiptFixtureBody(t, f.station))
	recipient := sha256.Sum256(callbackReceiptFixtureBody(t, f.noAnswer))
	var exact bool
	f.scan(t, `SELECT interaction_id=$3 AND agent_id=$4 AND queue_id=$5 AND source_task=$6 AND enqueued_at=$7 AND reserved_revision=$8
		AND station_seq=$9 AND station_raw_at=$10 AND station_digest=$11 AND recipient_seq=$12 AND recipient_raw_at=$13
		AND recipient_digest=$14 AND timer_utc_micros=$15 AND classified_at=$16
		FROM v2_voice.callback_no_answer_pilot_classifications WHERE tenant_id=$1 AND attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID, f.callback, f.agent, f.queue, f.source, f.queued, f.revision + 1,
			expected.station, f.station.At, station[:], expected.recipient, f.noAnswer.At, recipient[:], expected.timer, expected.classifiedAt}, &exact)
	if !exact {
		t.Fatal("classification changed the native receipts or original rank and assignment")
	}
}

func (f callbackNoAnswerFixture) assertHeldClassification(t *testing.T, stop string, classifications, receipts int, bridgeClaimed bool) {
	t.Helper()
	assertCallbackReceiptInboxCount(t, f.callbackJoinFixture, receipts)
	var unchanged bool
	f.scan(t, `SELECT r.state='reserved' AND r.agent_id=$3 AND r.queue_id=$4 AND r.deadline=$5 AND r.offer_revision+1=$6
		AND i.state='callback_reserved' AND i.assigned_agent_id=$3 AND i.revision=$6 AND i.enqueued_at=$7 AND i.callback_source_id=$8
		AND c.settled_at IS NULL AND COALESCE(c.stop_reason,'')=$9 AND (j.bridge_claimed_at IS NOT NULL)=$10
		AND j.bridge_seq IS NULL AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL
		AND (SELECT count(*) FROM v2_voice.callback_no_answer_pilot_classifications n WHERE n.tenant_id=r.tenant_id AND n.attempt_id=r.attempt_id)=$11
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE o.tenant_id=r.tenant_id)=$12
		AND EXISTS (SELECT FROM v2_routing.interactions y WHERE y.tenant_id=r.tenant_id AND y.id=$13 AND y.state='pending' AND y.assigned_agent_id IS NULL)
		FROM v2_voice.callback_reservations r
		JOIN v2_voice.callback_station_claims c ON c.tenant_id=r.tenant_id AND c.attempt_id=r.attempt_id
		JOIN v2_voice.callback_joined_attempts j ON j.tenant_id=r.tenant_id AND j.attempt_id=r.attempt_id
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		WHERE r.tenant_id=$1 AND r.attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID, f.agent, f.queue, f.reservation.Deadline, f.revision + 1,
			f.queued, f.source, stop, bridgeClaimed, classifications, f.priorOutbox, f.ordinary}, &unchanged)
	if !unchanged {
		t.Fatalf("classification changed held ownership, rank, lifecycle, or outbox (expected stop=%q, private rows=%d)", stop, classifications)
	}
}

func assertNoAnswerClassificationPermissions(t *testing.T, f callbackNoAnswerFixture, classifier *sql.DB, denied ...*sql.DB) {
	t.Helper()
	for _, query := range []string{
		`SET ROLE v2_callback_no_answer_executor`,
		`SET ROLE v2_routing`,
		`SET ROLE v2_callback_timer_receipt_runtime_qa`,
		`SELECT * FROM v2_voice.callback_no_answer_pilot_registry`,
		`DELETE FROM v2_voice.callback_no_answer_pilot_classifications WHERE false`,
		`SELECT * FROM v2_voice.callback_receipt_pilot_inbox`,
		`UPDATE v2_voice.callback_joined_attempts SET finalized_at=clock_timestamp() WHERE false`,
		`UPDATE v2_voice.callback_station_claims SET settled_at=clock_timestamp() WHERE false`,
		`UPDATE v2_routing.interactions SET state='callback_waiting' WHERE false`,
		`DELETE FROM v2_routing.outbox WHERE false`,
	} {
		_, err := classifier.ExecContext(f.ctx, query)
		assertCallbackReceiptSQLDenied(t, query, err)
	}
	for _, db := range denied {
		_, err := readCallbackNoAnswerClassification(f.ctx, db, f.tenant, f.reservation.AttemptID)
		assertCallbackReceiptSQLDenied(t, "foreign role classification", err)
	}
}

func installNoAnswerClassificationCommitFault(t *testing.T, f callbackNoAnswerFixture) func() {
	t.Helper()
	f.exec(t, `CREATE FUNCTION v2_voice.qa_fail_no_answer_classification_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'disposable no-answer classification commit fault' USING ERRCODE='23514'; END $$`)
	f.exec(t, `CREATE CONSTRAINT TRIGGER qa_fail_no_answer_classification_commit AFTER INSERT ON v2_voice.callback_no_answer_pilot_classifications
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION v2_voice.qa_fail_no_answer_classification_commit()`)
	removed := false
	remove := func() {
		if !removed {
			f.exec(t, `DROP TRIGGER qa_fail_no_answer_classification_commit ON v2_voice.callback_no_answer_pilot_classifications`)
			f.exec(t, `DROP FUNCTION v2_voice.qa_fail_no_answer_classification_commit()`)
			removed = true
		}
	}
	t.Cleanup(remove)
	return remove
}
