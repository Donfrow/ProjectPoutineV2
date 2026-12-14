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
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/identity"
)

const manualDeferralRole = "v2_callback_manual_deferral_runtime_qa"

type manualDeferralResult struct {
	outcome string
	count   sql.NullInt64
	due     sql.NullTime
	rev     sql.NullInt64
	at      sql.NullTime
}

type manualDeferralFixture struct {
	callbackSettlementFixture
	ownerSession wrapRecoverySession
	slug, email  string
	request      string
}

func QualifyCallbackManualDeferral(t *testing.T, matcher CandidateMatcher) {
	t.Helper()
	_, owner, router := openCallbackStationPostgres(t)
	ctx, cancel := context.WithTimeout(t.Context(), 138*time.Second)
	t.Cleanup(cancel)
	manualDB := openManualDeferralLogin(t, ctx, manualDeferralRole, "V2_CALLBACK_MANUAL_DEFERRAL_PASSWORD")
	scanDB := openManualDeferralLogin(t, ctx, callbackDeferralScanRole, "V2_CALLBACK_DEFERRAL_SCAN_PASSWORD")
	resumeDB := openManualDeferralLogin(t, ctx, callbackDeferralMutateRole, "V2_CALLBACK_DEFERRAL_MUTATE_PASSWORD")
	sweeper, err := NewCallbackDeferralSweeper(ctx, scanDB, resumeDB)
	if err != nil {
		t.Fatal(err)
	}
	store := NewWithMatcher(router.db, matcher)
	identities := identity.New(owner)
	pickup := openCallbackPickupRuntime(t, ctx)
	settlement := openCallbackSettlementRuntime(t, ctx, false)
	legacy := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	timer := openCallbackTimerReceiptRuntime(t, ctx)
	classifier := openCallbackNoAnswerClassifier(t, ctx)
	automatic := openCallbackNoAnswerApplier(t, ctx)

	ca := newCallbackReceiptTestCA(t)
	server := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	legacyLeaf := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	timerLeaf := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	legacyServer := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(legacy, callbackreceipt.ReceiverName))
	timerServer := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(timer, callbackreceipt.ReceiverName))
	legacyClient := newCallbackReceiptTestClient(t, legacyServer, legacyLeaf, ca.roots())
	timerClient := newCallbackReceiptTestClient(t, timerServer, timerLeaf, ca.roots())

	wrap := func(t *testing.T, join callbackJoinFixture, pair bool) callbackSettlementFixture {
		t.Helper()
		join.authorize(t)
		scope := manualDeferralReceiptScope(join)
		entry := callbackSettlementFixture{callbackPickupFixture{join,
			callbackReceiptFixtureFact(t, join, scope, "bridge", fManualSequence(join, 10), scope.Station, scope.Recipient),
			callbackReceiptFixtureFact(t, join, scope, "station_terminal", fManualSequence(join, 20), scope.Station, ""),
			callbackReceiptFixtureFact(t, join, scope, "recipient_terminal", fManualSequence(join, 30), scope.Recipient, ""),
		}}
		base := callbackTimerIngressFixture{callbackJoinFixture: join}
		base.grant(t, legacyLeaf, callbackReceiptRuntimeLogin)
		entry.grantPickup(t, true)
		assertCallbackReceiptSent(t, ctx, legacyClient, entry.bridge, "stored")
		entry.assertPickup(t, pickup, "stored")
		assertCallbackReceiptSent(t, ctx, legacyClient, entry.station, "stored")
		if pair {
			assertCallbackReceiptSent(t, ctx, legacyClient, entry.recipient, "stored")
			entry.grantSettlement(t)
			entry.assertSettlement(t, settlement, "stored")
		} else {
			// Legacy callbacks can fill a real Wrap state, but the new
			// action must still require both authenticated inbox receipts.
			entry.terminal(t, scope.Station, settlementFact(entry.station))
			entry.terminal(t, scope.Recipient, settlementFact(entry.recipient))
			entry.finalize(t, true, "bridged")
		}
		return entry
	}
	newFixture := func(t *testing.T, cap int, pair bool) manualDeferralFixture {
		t.Helper()
		station, slug, email, ownerSession := newWrapRecoveryStation(t, ctx, owner, router, identities)
		join := startCallbackJoinFixture(t, station)
		join.begin(t)
		fixture := manualDeferralFixture{callbackSettlementFixture: wrap(t, join, pair), ownerSession: ownerSession, slug: slug, email: email}
		fixture.scan(t, `SELECT gen_random_uuid()`, nil, &fixture.request)
		fixture.exec(t, `INSERT INTO v2_voice.callback_manual_deferral_pilot_queue_policy (tenant_id,queue_id,effective_reason_ids)
			VALUES ($1,$2,ARRAY[]::uuid[])`, fixture.tenant, fixture.queue)
		fixture.exec(t, `INSERT INTO v2_voice.callback_no_answer_apply_pilot_policy (tenant_id,interaction_id,deferral_minutes,max_attempts)
			VALUES ($1,$2,1,$3)`, fixture.tenant, fixture.callback, cap)
		fixture.grantManualDeferral(t)
		return fixture
	}

	t.Run("max one leaves exact wrap held", func(t *testing.T) {
		capped := newFixture(t, 1, true)
		capped.expectManual(t, manualDB, capped.ownerSession.hash, capped.request, "customer_requested", "exhausted")
		capped.assertWorkState(t, "callback_wrap_up")
		capped.assertManualHistoryCount(t, 0)
		capped.complete(t, capped.revision+3, capped.request, "")
	})

	t.Run("missing authenticated terminal leaves exact wrap held", func(t *testing.T) {
		lost := newFixture(t, 2, false)
		lost.expectManual(t, manualDB, lost.ownerSession.hash, lost.request, "customer_requested", "")
		lost.assertWorkState(t, "callback_wrap_up")
		lost.assertManualHistoryCount(t, 0)
	})

	t.Run("normal completion and manual defer serialize on one original wrap", func(t *testing.T) {
		f := newFixture(t, 2, true)
		for _, query := range []string{
			`SELECT 1 FROM v2_voice.callback_manual_deferral_pilot_episodes`,
			`UPDATE v2_routing.interactions SET revision=2 WHERE false`,
			`SET ROLE v2_callback_manual_deferral_executor`,
		} {
			_, err := manualDB.ExecContext(ctx, query)
			assertCallbackReceiptSQLDenied(t, "manual callback privilege", err)
		}
		start := make(chan struct{})
		manualDone := make(chan error, 1)
		completeDone := make(chan error, 1)
		go func() {
			<-start
			_, err := f.manualDeferral(manualDB, f.ownerSession.hash, f.request, "customer_requested")
			manualDone <- err
		}()
		go func() {
			<-start
			_, err := f.authority.CompleteCallbackJoin(ctx, f.tenant, f.agent, f.reservation.AttemptID, f.callback,
				f.revision+3, f.ownerSession.hash, f.ownerSession.request, "")
			completeDone <- err
		}()
		close(start)
		manualErr, completeErr := <-manualDone, <-completeDone
		if (manualErr == nil) == (completeErr == nil) || manualErr != nil && !errors.Is(manualErr, sql.ErrNoRows) ||
			completeErr != nil && !errors.Is(completeErr, ErrNotFound) && !errors.Is(completeErr, ErrConflict) {
			t.Fatalf("expected a single callback close winner: manual=%v complete=%v", manualErr, completeErr)
		}
		var winnerEvents int
		f.scan(t, `SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1 AND interaction_id=$2 AND revision=$3
			AND event_kind IN ('interaction.callback_deferred','interaction.callback_completed')`,
			[]any{f.tenant, f.callback, f.revision + 4}, &winnerEvents)
		if winnerEvents != 1 {
			t.Fatalf("competing terminal actions wrote %d events", winnerEvents)
		}
	})

	deferAndResume := func(t *testing.T, maximum int) (manualDeferralFixture, manualDeferralResult, func(*testing.T)) {
		t.Helper()
		f := newFixture(t, maximum, true)
		replacement := loginWrapRecoveryAgent(t, f.callbackOfferFixture, identities, f.slug, f.email, f.agent)
		f.expectManual(t, manualDB, replacement.hash, f.request, "customer_requested", "")
		f.expectManual(t, manualDB, f.ownerSession.hash, f.request, "callback_platform_fault", "")
		saved := f.expectManual(t, manualDB, f.ownerSession.hash, f.request, "customer_requested", "stored")
		if saved.count.Int64 != 1 || saved.rev.Int64 != f.revision+4 || saved.due.Time.Sub(saved.at.Time) != time.Minute {
			t.Fatalf("manual action returned wrong charge, revision or policy interval: %+v", saved)
		}
		f.assertManualHistoryCount(t, 1)
		f.assertManualState(t, saved)
		f.assertManualReplay(t, manualDB, saved)
		checkHistory := func(*testing.T) {}
		if maximum == 2 && os.Getenv("V2_CALLBACK_MANUAL_DEFERRAL_HISTORY_QA") == "1" {
			checkHistory = f.projectManualDeferralPickupHistory(t, owner)
		}
		f.grantManualDue(t)
		// The shared helpers default to one minute. Keep the exact old
		// audit authorizations current across the full one-minute due wait.
		f.exec(t, `UPDATE v2_voice.callback_pickup_pilot_registry SET not_after=clock_timestamp()+interval '4 minutes'
			WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.exec(t, `UPDATE v2_voice.callback_settle_pilot_registry SET not_after=clock_timestamp()+interval '4 minutes'
			WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		next := f.next(t, store)
		if next.Work == nil || next.Work.ID != f.ordinary || next.CallbackOffer != nil {
			t.Fatalf("deferred callback leaked into the real Redis matcher: %+v", next)
		}
		if _, err := store.Transition(ctx, f.tenant, f.agent, f.ordinary, "decline", next.Work.Revision); err != nil {
			t.Fatal(err)
		}
		before, err := sweeper.SweepOnce(ctx, CallbackDeferralCursor{}, 16)
		if err != nil || before.Scanned != 0 {
			t.Fatalf("manual callback became runnable before its DB due time: %+v, %v", before, err)
		}
		waitCallbackEndDeadline(t, ctx, owner, saved.due.Time)
		after, err := sweeper.SweepOnce(ctx, CallbackDeferralCursor{}, 16)
		if err != nil || after.Stored != 1 || len(after.Failures) != 0 {
			t.Fatalf("manual callback did not use the existing due workflow: %+v, %v", after, err)
		}
		f.assertManualResume(t, saved)
		f.assertManualReplay(t, manualDB, saved)
		f.assertPickup(t, pickup, "replayed")
		f.assertSettlement(t, settlement, "replayed")
		checkHistory(t)
		return f, saved, checkHistory
	}

	t.Run("real due resume and fresh pickup and wrap", func(t *testing.T) {
		wrappedAgain, saved, checkHistory := deferAndResume(t, 2)
		second := wrappedAgain.reserveManualNextAttempt(t, store, 0)
		newWrap := wrap(t, second, true)
		fresh := manualDeferralFixture{callbackSettlementFixture: newWrap, ownerSession: wrappedAgain.ownerSession}
		fresh.scan(t, `SELECT gen_random_uuid()`, nil, &fresh.request)
		fresh.grantManualDeferral(t)
		fresh.expectManual(t, manualDB, fresh.ownerSession.hash, fresh.request, "customer_requested", "exhausted")
		wrappedAgain.assertManualReplay(t, manualDB, saved)
		wrappedAgain.assertPickup(t, pickup, "replayed")
		wrappedAgain.assertSettlement(t, settlement, "replayed")
		checkHistory(t)
		fresh.assertWorkState(t, "callback_wrap_up")
		fresh.complete(t, fresh.revision+3, fresh.request, "")
	})

	t.Run("real due resume and mixed no-answer ordinal", func(t *testing.T) {
		mixed, saved, _ := deferAndResume(t, 3)
		nonanswer := mixed.reserveManualNextAttempt(t, store, 2*time.Second)
		scope := manualDeferralReceiptScope(nonanswer)
		noAnswer := callbackReceiptFixtureFact(t, nonanswer, scope, "recipient_no_answer", fManualSequence(nonanswer, 30), scope.Recipient, "")
		noAnswer.TimerUTCMicros = nonanswer.fact(t, int64(noAnswer.Sequence)+1).At.UnixMicro()
		inbound := callbackTimerIngressFixture{callbackJoinFixture: nonanswer, noAnswer: noAnswer,
			station: callbackReceiptFixtureFact(t, nonanswer, scope, "station_terminal", fManualSequence(nonanswer, 50), scope.Station, "")}
		inbound.grant(t, legacyLeaf, callbackReceiptRuntimeLogin)
		inbound.grant(t, timerLeaf, callbackTimerReceiptLogin)
		trial := callbackNoAnswerConsumeFixture{callbackNoAnswerFixture: callbackNoAnswerFixture{
			callbackTimerIngressFixture: inbound, ordinaryReceipts: legacyClient, timerReceipts: timerClient,
		}}
		trial.storeRecipient(t)
		trial.storeStation(t)
		trial.grantClassification(t)
		waitCallbackEndDeadline(t, ctx, owner, nonanswer.reservation.Deadline)
		trial.classification = trial.classify(t, classifier, "stored")
		trial.grantConsume(t)
		consumeMixed := func(outcome string) callbackNoAnswerConsumeResult {
			t.Helper()
			got, err := consumeCallbackNoAnswer(ctx, automatic, trial.tenant, trial.reservation.AttemptID)
			if err != nil || got.state != "callback_deferred" || got.outcome != outcome || got.attemptCount != 2 ||
				got.revision != trial.revision+2 || got.appliedAt.IsZero() || got.appliedAt.Before(trial.classification.classifiedAt) ||
				!got.due.Valid || !got.due.Time.Equal(got.appliedAt.Add(time.Minute)) {
				t.Fatalf("mixed no-answer must return %s at ordinal 2 with the exact revision and full policy delay: %+v, %v", outcome, got, err)
			}
			return got
		}
		charged := consumeMixed("stored")
		trial.sameConsume(t, charged, consumeMixed("replayed"))
		mixed.assertManualReplay(t, manualDB, saved)
		mixed.assertPickup(t, pickup, "replayed")
		mixed.assertSettlement(t, settlement, "replayed")
	})
}

func fManualSequence(f callbackJoinFixture, after int64) int64 {
	return f.park.Sequence + after
}

func manualDeferralReceiptScope(f callbackJoinFixture) callbackreceipt.Scope {
	return callbackreceipt.Scope{Tenant: f.tenant, Binding: f.binding, Observation: f.scope.Station.ObservationID,
		Runtime: f.scope.Station.RuntimeID, AdapterBoot: f.scope.Station.AdapterBoot, SwitchCore: f.scope.Station.SwitchCore,
		Attempt: f.reservation.AttemptID, Station: f.scope.StationLeg, Recipient: f.scope.RecipientLeg,
		TokenDigest: hex.EncodeToString(f.scope.TokenDigest[:]), Deadline: f.reservation.Deadline,
		ParkAt: f.park.At, ParkSequence: uint64(f.park.Sequence)}
}

func (f manualDeferralFixture) grantManualDeferral(t *testing.T) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_manual_deferral_pilot_registry (role_oid,tenant_id,attempt_id,enabled,not_before,not_after)
		VALUES ($3::regrole::oid,$1,$2,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '4 minutes')`,
		f.tenant, f.reservation.AttemptID, manualDeferralRole)
}

func (f manualDeferralFixture) manualDeferral(db *sql.DB, session [32]byte, request, reason string) (manualDeferralResult, error) {
	var result manualDeferralResult
	err := db.QueryRowContext(f.ctx, `SELECT outcome,attempt_count,due_at,revision,occurred_at
		FROM v2_voice.pilot_apply_callback_manual_deferral($1,$2,$3,$4,$5,$6,$7,$8)`,
		f.tenant, f.agent, f.reservation.AttemptID, f.callback, f.revision+3, session[:], request, reason).
		Scan(&result.outcome, &result.count, &result.due, &result.rev, &result.at)
	return result, err
}

func (f manualDeferralFixture) expectManual(t *testing.T, db *sql.DB, session [32]byte, request, reason, outcome string) manualDeferralResult {
	t.Helper()
	got, err := f.manualDeferral(db, session, request, reason)
	if outcome == "" && errors.Is(err, sql.ErrNoRows) {
		return got
	}
	metadata := outcome == "stored" || outcome == "replayed"
	if outcome == "" || err != nil || got.outcome != outcome || got.count.Valid != metadata || got.due.Valid != metadata ||
		got.rev.Valid != metadata || got.at.Valid != metadata {
		t.Fatalf("manual callback outcome %q: got %+v, %v", outcome, got, err)
	}
	return got
}

func (f manualDeferralFixture) assertManualReplay(t *testing.T, db *sql.DB, first manualDeferralResult) {
	t.Helper()
	replay := f.expectManual(t, db, f.ownerSession.hash, f.request, "customer_requested", "replayed")
	if first.count != replay.count || first.rev != replay.rev || !first.due.Time.Equal(replay.due.Time) || !first.at.Time.Equal(replay.at.Time) {
		t.Fatalf("manual callback exact replay changed clock or ordinal: first %+v, replay %+v", first, replay)
	}
}

func (f manualDeferralFixture) assertManualHistoryCount(t *testing.T, expected int) {
	t.Helper()
	var actual int
	f.scan(t, `SELECT count(*) FROM v2_voice.callback_manual_deferral_pilot_episodes WHERE tenant_id=$1 AND interaction_id=$2`,
		[]any{f.tenant, f.callback}, &actual)
	if actual != expected {
		t.Fatalf("expected %d manual callback episodes, got %d", expected, actual)
	}
}

func (f manualDeferralFixture) assertManualState(t *testing.T, saved manualDeferralResult) {
	t.Helper()
	var matched bool
	f.scan(t, `SELECT i.state='callback_deferred' AND i.assigned_agent_id IS NULL AND i.enqueued_at=$3 AND i.callback_source_id=$4
		AND r.state='manual_deferred' AND j.final_outcome='bridged' AND a.available AND a.idle_since=$7
		AND d.due_at=$5 AND i.revision=$6 AND h.attempt_count=1 AND h.reason_code='customer_requested'
		AND s.source_kind='manual' AND o.occurred_at=$7 AND o.event_kind='interaction.callback_deferred' AND o.agent_id=r.agent_id
		FROM v2_routing.interactions i JOIN v2_voice.callback_deferral_pilot_outstanding d ON (d.tenant_id,d.interaction_id)=(i.tenant_id,i.id)
		JOIN v2_voice.callback_deferral_pilot_sources s ON (s.tenant_id,s.attempt_id)=(d.tenant_id,d.attempt_id)
		JOIN v2_voice.callback_manual_deferral_pilot_episodes h ON (h.tenant_id,h.attempt_id)=(d.tenant_id,d.attempt_id)
		JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id)=(d.tenant_id,d.attempt_id)
		JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id)=(d.tenant_id,d.attempt_id)
		JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
		JOIN v2_routing.outbox o ON (o.tenant_id,o.interaction_id,o.revision)=(i.tenant_id,i.id,i.revision)
		WHERE (i.tenant_id,i.id) = ($1,$2)`, []any{f.tenant, f.callback, f.queued, f.source, saved.due.Time, saved.rev.Int64, saved.at.Time}, &matched)
	if !matched {
		t.Fatal("manual callback lost its original rank, settlement, held capacity release, due time, or event")
	}
}

func (f manualDeferralFixture) grantManualDue(t *testing.T) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_deferral_pilot_registry (role_oid,tenant_id,purpose,enabled,not_before,not_after)
		SELECT role_name::regrole::oid,$1,purpose,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '4 minutes'
		FROM (VALUES ($2::text,'scan'),($3::text,'resume')) AS x(role_name,purpose)`, f.tenant, callbackDeferralScanRole, callbackDeferralMutateRole)
	f.exec(t, `INSERT INTO v2_voice.callback_deferral_pilot_task_grants (role_oid,tenant_id,interaction_id,purpose,enabled,not_before,not_after)
		VALUES ($3::regrole::oid,$1,$2,'resume',true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '4 minutes')`,
		f.tenant, f.callback, callbackDeferralMutateRole)
}

func (f manualDeferralFixture) assertManualResume(t *testing.T, saved manualDeferralResult) {
	t.Helper()
	var matched bool
	f.scan(t, `SELECT i.state='callback_waiting' AND i.assigned_agent_id IS NULL AND i.enqueued_at=$3 AND i.callback_source_id=$4
		AND h.action='resume' AND h.scheduled_seconds=60 AND h.occurred_at>=h.due_at
		AND NOT EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_outstanding d WHERE d.tenant_id=i.tenant_id AND d.interaction_id=i.id)
		FROM v2_routing.interactions i JOIN v2_voice.callback_deferral_pilot_transitions h ON (h.tenant_id,h.interaction_id,h.revision)=(i.tenant_id,i.id,i.revision)
		WHERE (i.tenant_id,i.id,h.deferred_revision) = ($1,$2,$5)`, []any{f.tenant, f.callback, f.queued, f.source, saved.rev.Int64}, &matched)
	if !matched {
		t.Fatal("manual callback did not resume at exact FIFO rank and scheduled seconds")
	}
}

func (f manualDeferralFixture) projectManualDeferralPickupHistory(t *testing.T, owner *sql.DB) func(*testing.T) {
	t.Helper()
	reader := openQualifiedPickupHistoryLogin(t, f.ctx, owner)
	lanes := openCallbackOutcomeHistory(t, f.ctx, owner)
	staff := identity.New(openQualifiedPickupHistoryRole(t, "v2_identity"))
	const password = "Isolated manual callback Reporting fixture password"
	reporter, err := staff.CreateStaff(f.ctx, f.tenant, identity.AccountInput{
		Email: "manual-pickup-reporting@callback-history.invalid", DisplayName: "Manual Callback Reporting", Password: password,
	}, "reporting")
	if err != nil {
		t.Fatal("create manual callback Reporting identity:", err)
	}
	login, token, err := staff.Login(f.ctx, f.slug, reporter.Email, password)
	if err != nil || token == "" || login.UserID != reporter.ID || login.TenantID != f.tenant || login.Role != "reporting" {
		t.Fatal("authenticate manual callback Reporting identity:", err)
	}
	reportHash := sha256.Sum256([]byte(token))
	from, to := f.bridge.At, f.bridge.At.Add(time.Microsecond)
	assertQualifiedPickupCount(t, f.ctx, reader, f.tenant, reportHash[:], f.queue, from, to, 0)
	original := replayQualifiedPickupHistory(t, f.ctx, lanes, f.callbackPickupFixture)
	check := func(t *testing.T) {
		t.Helper()
		assertQualifiedPickupCount(t, f.ctx, reader, f.tenant, reportHash[:], f.queue, from, to, 1)
		assertQualifiedPickupDenied(t, f.ctx, reader, f.tenant, f.ownerSession.hash[:], f.queue, from, to)
		var exact int
		f.scan(t, `SELECT count(*) FROM v2_history.events h JOIN v2_history.delivery d USING (tenant_id,event_id)
			WHERE (h.tenant_id,h.interaction_id,h.kind,h.revision,h.occurred_at,h.event_id)=($1,$2,'interaction.callback_bridged',$3,$4,$5)`,
			[]any{f.tenant, f.callback, f.revision + 2, f.bridge.At, original.EventID}, &exact)
		if exact != 1 {
			t.Fatal("manual deferral changed the original durable pickup History event")
		}
	}
	check(t)
	return check
}

func (f manualDeferralFixture) reserveManualNextAttempt(t *testing.T, store *Store, offerLifetime time.Duration) callbackJoinFixture {
	t.Helper()
	if _, err := store.SetAvailable(f.ctx, f.tenant, f.agent, true); err != nil {
		t.Fatal(err)
	}
	offer := f.requireOffer(t, f.next(t, store))
	if offerLifetime > 0 {
		f.scan(t, `UPDATE v2_routing.interactions SET offer_expires_at=clock_timestamp()+($3::bigint*interval '1 millisecond')
			WHERE tenant_id=$1 AND id=$2 RETURNING offer_expires_at`, []any{f.tenant, f.callback, offerLifetime.Milliseconds()}, offer.OfferExpiresAt)
	}
	station := f.callbackStationFixture
	station.scan(t, `SELECT gen_random_uuid()`, nil, &station.owner.request)
	reservation, err := store.ReserveCallback(f.ctx, f.tenant, f.agent, f.callback, station.owner.request, offer.Revision, f.ownerSession.hash)
	if err != nil || reservation.AttemptID == "" || reservation.AttemptID == f.reservation.AttemptID {
		t.Fatalf("resumed callback did not create a distinct exact reservation: %+v, %v", reservation, err)
	}
	station.reservation, station.revision = reservation, offer.Revision
	station.digest = sha256.Sum256([]byte("manual deferral next attempt " + reservation.AttemptID))
	join := startCallbackJoinFixture(t, station)
	join.park.Sequence = f.park.Sequence + 100
	join.begin(t)
	return join
}

func openManualDeferralLogin(t *testing.T, ctx context.Context, role, variable string) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	secret := os.Getenv(variable)
	if err != nil || config.User != "station_qa" || secret == "" || secret == config.Password {
		t.Fatal("manual deferral requires a separate disposable database login")
	}
	config.User, config.Password = role, secret
	delete(config.RuntimeParams, "role")
	db := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = db.Close() })
	var login, effective, database string
	if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&login, &effective, &database); err != nil ||
		login != role || effective != role || database != config.Database {
		t.Fatalf("did not authenticate as the exact disposable role %s", role)
	}
	return db
}
