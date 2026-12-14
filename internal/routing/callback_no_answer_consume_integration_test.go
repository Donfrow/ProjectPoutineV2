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
	callbackNoAnswerApplyLogin = "v2_callback_no_answer_apply_runtime_qa"
	applyCallbackNoAnswerSQL   = `SELECT attempt_count,due_at,interaction_state,revision,applied_at,outcome
		FROM v2_voice.pilot_apply_callback_no_answer($1::uuid,$2::uuid)`
)

type callbackNoAnswerConsumeResult struct {
	attemptCount int
	due          sql.NullTime
	state        string
	revision     int64
	appliedAt    time.Time
	outcome      string
}

type callbackNoAnswerConsumeFixture struct {
	callbackNoAnswerFixture
	classification callbackNoAnswerClassification
}

func TestCallbackNoAnswerConsumePostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_NO_ANSWER_CONSUME") != "1" {
		t.Skip("requires the disposable exact callback no-answer consume pilot")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	historyLane := openCallbackOutcomeHistory(t, ctx, owner)
	lanes, newFixture := newCallbackNoAnswerConsumeFixtures(t, ctx, owner, router)
	applier, classifier, legacy, timer := lanes.applier, lanes.classifier, lanes.legacy, lanes.timer

	t.Run("max two charges once and defers the original source for the full policy delay", func(t *testing.T) {
		f := newFixture(t, 1, 2, true, false)
		f.grantConsume(t)
		f.assertHeldClassification(t, "", 1, 2, false)
		f.assertCapacityHeld(t)
		f.assertHeldClassification(t, "expired", 1, 2, false)
		applied := f.apply(t, applier, "callback_deferred", "stored", time.Minute)
		f.assertConsumeState(t, applied, 1, 2)
		f.assertOrdinaryReceivesCapacity(t)
		historyLane.verify(t, f, applied)
		f.sameConsume(t, applied, f.apply(t, applier, "callback_deferred", "replayed", time.Minute))
		f.assertConsumeState(t, applied, 1, 2)
		// Existing Go callers can only replay the historical exact facts and
		// outcome. A legacy settlement call must not requeue the deferred row.
		f.terminal(t, f.scope.StationLeg, settlementFact(f.station))
		f.terminal(t, f.scope.RecipientLeg, settlementFact(f.noAnswer))
		prior := f.finalize(t, false, "no-bridge")
		if prior.FinalizedAt == nil || !prior.FinalizedAt.Equal(applied.appliedAt) {
			t.Fatal("legacy exact finalization did not return the original recorded outcome")
		}
		f.assertConsumeState(t, applied, 1, 2)
	})

	t.Run("max one records distinct no-conversation exhaustion and releases the same slot", func(t *testing.T) {
		f := newFixture(t, 7, 1, true, false)
		f.grantConsume(t)
		applied := f.apply(t, applier, "callback_exhausted", "stored", 0)
		f.assertConsumeState(t, applied, 7, 1)
		f.assertOrdinaryReceivesCapacity(t)
		historyLane.verify(t, f, applied)
		f.sameConsume(t, applied, f.apply(t, applier, "callback_exhausted", "replayed", 0))
		f.assertConsumeState(t, applied, 7, 1)
	})

	t.Run("deferred commit fault rolls back exact release then parallel redelivery charges once", func(t *testing.T) {
		f := newFixture(t, 2, 2, true, false)
		f.grantConsume(t)
		remove := installNoAnswerConsumeCommitFault(t, f)
		tx, err := applier.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		f.apply(t, tx, "callback_deferred", "stored", 2*time.Minute)
		var pgErr *pgconn.PgError
		if err := tx.Commit(); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("deferred consume commit fault did not abort the transaction: %v", err)
		}
		f.assertHeldClassification(t, "", 1, 2, false)
		f.assertNoConsumedAttempt(t)
		remove()
		first, second := runCallbackEndRace(func() (callbackNoAnswerConsumeResult, error) {
			return consumeCallbackNoAnswer(ctx, applier, f.tenant, f.reservation.AttemptID)
		})
		if first.value.outcome != "stored" {
			first, second = second, first
		}
		f.checkConsume(t, first.value, first.err, "callback_deferred", "stored", 2*time.Minute)
		f.checkConsume(t, second.value, second.err, "callback_deferred", "replayed", 2*time.Minute)
		f.sameConsume(t, first.value, second.value)
		f.assertConsumeState(t, first.value, 2, 2)
	})

	t.Run("exact consume alone can change held work and cannot use a stale snapshot", func(t *testing.T) {
		f := newFixture(t, 0, 0, false, false)
		f.rejectConsume(t, applier, f.tenant, f.reservation.AttemptID)
		f.grantConsume(t)
		f.seedPolicy(t, 1, 2)
		f.rejectConsume(t, applier, f.tenant, f.reservation.AttemptID)
		f.classification = f.classify(t, classifier, "stored")
		f.requireConsumeSQLPermissions(t, applier, router.db, classifier, legacy, timer)
		f.rejectConsume(t, applier, f.sibling.request, f.reservation.AttemptID)
		f.rejectConsume(t, applier, f.tenant, f.sibling.request)
		badDigest := sha256.Sum256([]byte("disposable post-classification inbox corruption"))
		f.exec(t, `UPDATE v2_voice.callback_receipt_pilot_inbox SET digest=$3
			WHERE tenant_id=$1 AND attempt_id=$2 AND kind='recipient_no_answer'`, f.tenant, f.reservation.AttemptID, badDigest[:])
		f.rejectConsume(t, applier, f.tenant, f.reservation.AttemptID)
		authenticatedDigest := sha256.Sum256(callbackReceiptFixtureBody(t, f.noAnswer))
		f.exec(t, `UPDATE v2_voice.callback_receipt_pilot_inbox SET digest=$3
			WHERE tenant_id=$1 AND attempt_id=$2 AND kind='recipient_no_answer'`, f.tenant, f.reservation.AttemptID, authenticatedDigest[:])
		f.exec(t, `UPDATE v2_voice.callback_no_answer_apply_pilot_registry SET enabled=false
			WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.rejectConsume(t, applier, f.tenant, f.reservation.AttemptID)
		f.grantConsume(t)
		stale, err := applier.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
		if err != nil {
			t.Fatal(err)
		}
		defer stale.Rollback()
		var snapshot string
		if err := stale.QueryRowContext(ctx, `SELECT pg_current_snapshot()::text`).Scan(&snapshot); err != nil || snapshot == "" {
			t.Fatalf("could not establish a real Repeatable Read snapshot: %v", err)
		}
		f.rejectConsume(t, stale, f.tenant, f.reservation.AttemptID)
		if err := stale.Rollback(); err != nil {
			t.Fatal(err)
		}
		f.assertHeldClassification(t, "", 1, 2, false)
		f.assertNoConsumedAttempt(t)
		applied := f.apply(t, applier, "callback_deferred", "stored", time.Minute)
		f.assertConsumeState(t, applied, 1, 2)
		f.denyRoleStatement(t, "deferred callback early requeue",
			`UPDATE v2_routing.interactions SET state='callback_waiting',revision=revision+1 WHERE tenant_id=$1 AND id=$2`, f.tenant, f.callback)
		f.assertOrdinaryReceivesCapacity(t)
	})

	t.Run("classified older raw terminal clock cannot release or charge", func(t *testing.T) {
		f := newFixture(t, 1, 2, true, true)
		f.grantConsume(t)
		f.rejectConsume(t, applier, f.tenant, f.reservation.AttemptID)
		f.assertNoConsumedAttempt(t)
		f.assertHeldClassification(t, "", 1, 2, false)
		f.assertCapacityHeld(t)
	})

	t.Run("legacy no-bridge finalization that wins first blocks consume and a second release", func(t *testing.T) {
		f := newFixture(t, 1, 2, true, false)
		f.grantConsume(t)
		f.terminal(t, f.scope.StationLeg, settlementFact(f.station))
		f.terminal(t, f.scope.RecipientLeg, settlementFact(f.noAnswer))
		old := f.finalize(t, false, "no-bridge")
		f.rejectConsume(t, applier, f.tenant, f.reservation.AttemptID)
		f.assertNoConsumedAttempt(t)
		var unchanged bool
		f.scan(t, `SELECT i.state='callback_waiting' AND i.assigned_agent_id IS NULL AND i.enqueued_at=$3 AND i.callback_source_id=$4
			AND i.revision=$5 AND c.settled_at IS NOT NULL AND j.finalized_at=$6
			AND (SELECT count(*) FROM v2_routing.outbox o WHERE o.tenant_id=j.tenant_id)= $7
			FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
			JOIN v2_routing.interactions i ON i.tenant_id=j.tenant_id AND i.id=$8 WHERE j.tenant_id=$1 AND j.attempt_id=$2`,
			[]any{f.tenant, f.reservation.AttemptID, f.queued, f.source, f.revision + 2, *old.FinalizedAt, f.priorOutbox, f.callback}, &unchanged)
		if !unchanged {
			t.Fatal("denied consume changed the exact legacy no-bridge outcome")
		}
	})
}

type callbackNoAnswerConsumeLanes struct {
	applier, classifier, legacy, timer *sql.DB
}

func newCallbackNoAnswerConsumeFixtures(t *testing.T, ctx context.Context, owner *sql.DB, router *Store) (callbackNoAnswerConsumeLanes, func(*testing.T, int, int, bool, bool) callbackNoAnswerConsumeFixture) {
	t.Helper()
	applier := openCallbackNoAnswerApplier(t, ctx)
	classifier := openCallbackNoAnswerClassifier(t, ctx)
	legacy := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	timer := openCallbackTimerReceiptRuntime(t, ctx)
	ca := newCallbackReceiptTestCA(t)
	server := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	legacyServer := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(legacy, callbackreceipt.ReceiverName))
	timerServer := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(timer, callbackreceipt.ReceiverName))
	newFixture := func(t *testing.T, minutes, maximum int, classify, earlyStationClock bool) callbackNoAnswerConsumeFixture {
		t.Helper()
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, router, 2*time.Second))
		f.begin(t)
		scope := callbackreceipt.Scope{
			Tenant: f.tenant, Binding: f.binding, Observation: f.scope.Station.ObservationID,
			Runtime: f.scope.Station.RuntimeID, AdapterBoot: f.scope.Station.AdapterBoot, SwitchCore: f.scope.Station.SwitchCore,
			Attempt: f.reservation.AttemptID, Station: f.scope.StationLeg, Recipient: f.scope.RecipientLeg,
			TokenDigest: hex.EncodeToString(f.scope.TokenDigest[:]), Deadline: f.reservation.Deadline,
			ParkAt: f.park.At, ParkSequence: uint64(f.park.Sequence),
		}
		noAnswer := callbackReceiptFixtureFact(t, f, scope, "recipient_no_answer", 40, scope.Recipient, "")
		noAnswer.TimerUTCMicros = f.fact(t, 41).At.UnixMicro()
		base := callbackTimerIngressFixture{callbackJoinFixture: f, noAnswer: noAnswer,
			station: callbackReceiptFixtureFact(t, f, scope, "station_terminal", 60, scope.Station, "")}
		if earlyStationClock {
			base.station.At = scope.ParkAt.Add(-time.Microsecond)
		}
		ordinaryLeaf := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
		timerLeaf := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
		base.grant(t, ordinaryLeaf, callbackReceiptRuntimeLogin)
		base.grant(t, timerLeaf, callbackTimerReceiptLogin)
		// This scratch fixture inserts the converted callback directly. Include
		// the original event normally written by conversion to test relay order.
		f.exec(t, `INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,occurred_at)
			VALUES ($1,$2,1,'interaction.callback_queued',$3)`, f.tenant, f.callback, f.queued)
		var outbox int
		f.scan(t, `SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1`, []any{f.tenant}, &outbox)
		trial := callbackNoAnswerConsumeFixture{callbackNoAnswerFixture: callbackNoAnswerFixture{
			base, newCallbackReceiptTestClient(t, legacyServer, ordinaryLeaf, ca.roots()),
			newCallbackReceiptTestClient(t, timerServer, timerLeaf, ca.roots()), outbox,
		}}
		trial.storeRecipient(t)
		trial.storeStation(t)
		trial.grantClassification(t)
		if maximum != 0 {
			trial.seedPolicy(t, minutes, maximum)
		}
		waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
		if classify {
			trial.classification = trial.classify(t, classifier, "stored")
		}
		return trial
	}
	return callbackNoAnswerConsumeLanes{applier, classifier, legacy, timer}, newFixture
}

func openCallbackNoAnswerApplier(t *testing.T, ctx context.Context) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	password := os.Getenv("V2_CALLBACK_NO_ANSWER_CONSUME_PASSWORD")
	if err != nil || config.User != "station_qa" || password == "" || password == config.Password ||
		password == os.Getenv("V2_CALLBACK_NO_ANSWER_CLASSIFICATION_PASSWORD") ||
		password == os.Getenv("V2_CALLBACK_TIMER_RECEIPT_INGRESS_PASSWORD") || password == os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD") {
		t.Fatal("no-answer consume requires its own recoverable scratch database login")
	}
	delete(config.RuntimeParams, "role")
	for _, role := range []string{config.User, callbackNoAnswerClassifier, callbackTimerReceiptLogin, callbackReceiptRuntimeLogin} {
		assertCallbackSettlementAuthDenied(t, ctx, config, role, password)
	}
	config.User, config.Password = callbackNoAnswerApplyLogin, password
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	var user, effective, database string
	if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&user, &effective, &database); err != nil ||
		user != callbackNoAnswerApplyLogin || effective != user || database != config.Database {
		t.Fatal("could not authenticate as the exact no-answer consume scratch role")
	}
	return db
}

func (f callbackNoAnswerConsumeFixture) seedPolicy(t *testing.T, minutes, max int) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_no_answer_apply_pilot_policy (tenant_id,interaction_id,deferral_minutes,max_attempts)
		VALUES ($1,$2,$3,$4)`, f.tenant, f.callback, minutes, max)
}

func (f callbackNoAnswerConsumeFixture) grantConsume(t *testing.T) {
	t.Helper()
	f.grantConsumeFor(t, time.Minute)
}

func (f callbackNoAnswerConsumeFixture) grantConsumeFor(t *testing.T, lifetime time.Duration) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_no_answer_apply_pilot_registry (role_oid,tenant_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,true,clock_timestamp()-interval '1 minute',clock_timestamp()+($4::bigint * interval '1 microsecond')
		FROM pg_catalog.pg_roles WHERE rolname=$3 ON CONFLICT (role_oid,tenant_id,attempt_id) DO UPDATE
		SET enabled=EXCLUDED.enabled,not_before=EXCLUDED.not_before,not_after=EXCLUDED.not_after`,
		f.tenant, f.reservation.AttemptID, callbackNoAnswerApplyLogin, lifetime.Microseconds())
}

func consumeCallbackNoAnswer(ctx context.Context, db callbackPickupQueryer, tenant, attempt string) (callbackNoAnswerConsumeResult, error) {
	var result callbackNoAnswerConsumeResult
	err := db.QueryRowContext(ctx, applyCallbackNoAnswerSQL, tenant, attempt).
		Scan(&result.attemptCount, &result.due, &result.state, &result.revision, &result.appliedAt, &result.outcome)
	return result, err
}

func (f callbackNoAnswerConsumeFixture) apply(t *testing.T, db callbackPickupQueryer, state, outcome string, delay time.Duration) callbackNoAnswerConsumeResult {
	t.Helper()
	got, err := consumeCallbackNoAnswer(f.ctx, db, f.tenant, f.reservation.AttemptID)
	f.checkConsume(t, got, err, state, outcome, delay)
	return got
}

func (f callbackNoAnswerConsumeFixture) checkConsume(t *testing.T, got callbackNoAnswerConsumeResult, err error, state, outcome string, delay time.Duration) {
	t.Helper()
	if err != nil || got.state != state || got.outcome != outcome || got.attemptCount != 1 || got.revision != f.revision+2 ||
		got.appliedAt.IsZero() || got.appliedAt.Before(f.classification.classifiedAt) || got.due.Valid != (delay > 0) ||
		(got.due.Valid && !got.due.Time.Equal(got.appliedAt.Add(delay))) {
		t.Fatalf("no-answer consume did not return the exact %s/%s with the full policy delay: %+v, %v", state, outcome, got, err)
	}
}

func (f callbackNoAnswerConsumeFixture) sameConsume(t *testing.T, first, replay callbackNoAnswerConsumeResult) {
	t.Helper()
	if first.state != replay.state || first.revision != replay.revision || first.attemptCount != replay.attemptCount ||
		!first.appliedAt.Equal(replay.appliedAt) || first.due.Valid != replay.due.Valid || !first.due.Time.Equal(replay.due.Time) {
		t.Fatal("historical no-answer consume replay changed the original outcome, revision, or delay")
	}
}

func (f callbackNoAnswerConsumeFixture) rejectConsume(t *testing.T, db callbackPickupQueryer, tenant, attempt string) {
	t.Helper()
	if got, err := consumeCallbackNoAnswer(f.ctx, db, tenant, attempt); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("denied no-answer consume returned %+v, %v", got, err)
	}
}

func (f callbackNoAnswerConsumeFixture) assertNoConsumedAttempt(t *testing.T) {
	t.Helper()
	var count int
	f.scan(t, `SELECT count(*) FROM v2_voice.callback_no_answer_apply_pilot_consumptions WHERE tenant_id=$1 AND attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID}, &count)
	if count != 0 {
		t.Fatal("denied or rolled-back consume still charged the callback")
	}
}

func (f callbackNoAnswerConsumeFixture) assertConsumeState(t *testing.T, result callbackNoAnswerConsumeResult, minutes, max int) {
	t.Helper()
	var due any
	if result.due.Valid {
		due = result.due.Time
	}
	event := "interaction.callback_deferred"
	if result.state == "callback_exhausted" {
		event = "interaction.callback_exhausted"
	}
	var exact bool
	f.scan(t, `SELECT i.state=$3 AND i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL AND i.revision=$4
		AND i.callback_source_id=$5 AND i.enqueued_at=$6 AND r.state='no_answer' AND r.agent_id=$7 AND r.session_hash=$8
		AND c.settlement_kind='station-terminal' AND c.settled_at=$9 AND c.station_leg=j.station_leg AND c.evidence_at=$10
		AND j.final_outcome='no-bridge' AND j.finalized_at=$9 AND j.station_terminal_at=$10 AND j.station_terminal_seq=$11
		AND j.recipient_terminal_at=$12 AND j.recipient_terminal_seq=$13 AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL
		AND a.interaction_id=i.id AND a.source_task=$5 AND a.agent_id=$7 AND a.original_enqueued_at=$6
		AND a.from_revision=$4-1 AND a.revision=$4 AND a.attempt_count=1 AND a.deferral_minutes=$14 AND a.max_attempts=$15
		AND a.due_at IS NOT DISTINCT FROM $16::timestamptz AND a.interaction_state=$3 AND a.reason='callback_unreachable' AND a.applied_at=$9
		AND EXISTS (SELECT FROM v2_routing.outbox o WHERE o.tenant_id=i.tenant_id AND o.interaction_id=i.id AND o.event_kind=$17
			AND o.revision=$4 AND o.occurred_at=$9)
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE o.tenant_id=i.tenant_id AND o.interaction_id=i.id
			AND o.event_kind IN ('interaction.callback_deferred','interaction.callback_exhausted'))=1
		AND NOT EXISTS (SELECT FROM v2_routing.completion_receipts e WHERE e.tenant_id=i.tenant_id AND e.interaction_id=i.id)
		AND EXISTS (SELECT FROM v2_routing.agent_state b WHERE b.tenant_id=r.tenant_id AND b.agent_id=r.agent_id AND b.available)
		FROM v2_voice.callback_reservations r
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		JOIN v2_voice.callback_station_claims c ON c.tenant_id=r.tenant_id AND c.attempt_id=r.attempt_id
		JOIN v2_voice.callback_joined_attempts j ON j.tenant_id=r.tenant_id AND j.attempt_id=r.attempt_id
		JOIN v2_voice.callback_no_answer_apply_pilot_consumptions a ON a.tenant_id=r.tenant_id AND a.attempt_id=r.attempt_id
		WHERE r.tenant_id=$1 AND r.attempt_id=$2`, []any{f.tenant, f.reservation.AttemptID, result.state, result.revision,
		f.source, f.queued, f.agent, f.owner.fingerprint[:], result.appliedAt, f.station.At, f.station.Sequence,
		f.noAnswer.At, f.noAnswer.Sequence, minutes, max, due, event}, &exact)
	if !exact {
		t.Fatal("consume did not preserve original rank and exact terminal bytes or wrote another conversation outcome")
	}
	f.assertOutbox(t, 0, 0, 0)
	f.assertExactClassification(t, f.classification)
}

func (f callbackNoAnswerConsumeFixture) assertOrdinaryReceivesCapacity(t *testing.T) {
	t.Helper()
	matcher := &callbackOfferTestMatcher{}
	first := f.next(t, NewWithMatcher(f.store.db, matcher))
	if first.Work == nil || first.Work.ID != f.ordinary || first.CallbackOffer != nil || first.CallbackReserved ||
		len(matcher.tasks) != 1 || matcher.tasks[0] != f.ordinary {
		t.Fatalf("existing matcher saw a deferred/exhausted callback or failed to use its released slot: %+v queue=%v", first, matcher.tasks)
	}
	next := f.next(t, f.store)
	if next.Work == nil || next.Work.ID != first.Work.ID || next.Work.Revision != first.Work.Revision || next.CallbackOffer != nil || next.CallbackReserved {
		t.Fatal("ordinary assignment changed when the released slot was queried again")
	}
	var offers int
	f.scan(t, `SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1 AND interaction_id=$2 AND event_kind='offer.created'`,
		[]any{f.tenant, f.ordinary}, &offers)
	if offers != 1 {
		t.Fatalf("ordinary task received %d offers from one released capacity slot", offers)
	}
}

func (f callbackNoAnswerConsumeFixture) requireConsumeSQLPermissions(t *testing.T, applier *sql.DB, denied ...*sql.DB) {
	t.Helper()
	for _, query := range []string{
		`SET ROLE v2_callback_no_answer_apply_executor`,
		`SET ROLE v2_routing`,
		`SELECT * FROM v2_voice.callback_no_answer_apply_pilot_policy`,
		`UPDATE v2_voice.callback_no_answer_apply_pilot_registry SET enabled=true WHERE false`,
		`DELETE FROM v2_voice.callback_no_answer_apply_pilot_consumptions WHERE false`,
		`UPDATE v2_voice.callback_reservations SET state='no_answer' WHERE false`,
		`UPDATE v2_routing.interactions SET state='callback_deferred' WHERE false`,
		`UPDATE v2_voice.callback_station_claims SET settled_at=clock_timestamp() WHERE false`,
	} {
		_, err := applier.ExecContext(f.ctx, query)
		assertCallbackReceiptSQLDenied(t, query, err)
	}
	for _, other := range denied {
		_, err := consumeCallbackNoAnswer(f.ctx, other, f.tenant, f.reservation.AttemptID)
		assertCallbackReceiptSQLDenied(t, "foreign no-answer consume invocation", err)
	}
}

func installNoAnswerConsumeCommitFault(t *testing.T, f callbackNoAnswerConsumeFixture) func() {
	t.Helper()
	f.exec(t, `CREATE FUNCTION v2_voice.qa_fail_no_answer_consume_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'disposable no-answer consume commit fault' USING ERRCODE='23514'; END $$`)
	f.exec(t, `CREATE CONSTRAINT TRIGGER qa_fail_no_answer_consume_commit AFTER INSERT ON v2_voice.callback_no_answer_apply_pilot_consumptions
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION v2_voice.qa_fail_no_answer_consume_commit()`)
	removed := false
	remove := func() {
		if !removed {
			f.exec(t, `DROP TRIGGER qa_fail_no_answer_consume_commit ON v2_voice.callback_no_answer_apply_pilot_consumptions`)
			f.exec(t, `DROP FUNCTION v2_voice.qa_fail_no_answer_consume_commit()`)
			removed = true
		}
	}
	t.Cleanup(remove)
	return remove
}
