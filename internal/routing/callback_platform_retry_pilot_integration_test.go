//go:build callbackstationqa

package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	platformRetryReportRole = "v2_callback_platform_fault_report_runtime_qa"
	platformRetryApplyRole  = "v2_callback_platform_fault_apply_runtime_qa"
	platformRetryCancelRole = "v2_callback_deferral_cancel_runtime_qa"
)

type platformRetryFixture struct {
	callbackStationFixture
	input                 voicewire.CallbackPlatformFaultReport
	reportLeaf, applyLeaf [32]byte
}

type platformFaultReportResult struct {
	outcome  string
	digest   []byte
	recorded sql.NullTime
}

type platformRetryResult struct {
	outcome, state string
	count, rev     int64
	due            sql.NullTime
	at             time.Time
}

func QualifyCallbackPlatformRetry(t *testing.T, matcher CandidateMatcher) {
	t.Helper()
	_, owner, router := openCallbackStationPostgres(t)
	ctx, cancel := context.WithTimeout(t.Context(), 275*time.Second)
	t.Cleanup(cancel)
	reporter := openManualDeferralLogin(t, ctx, platformRetryReportRole, "V2_CALLBACK_PLATFORM_FAULT_REPORT_PASSWORD")
	applier := openManualDeferralLogin(t, ctx, platformRetryApplyRole, "V2_CALLBACK_PLATFORM_FAULT_APPLY_PASSWORD")
	claimant := openManualDeferralLogin(t, ctx, callbackStationPilotLogin, "V2_CALLBACK_STATION_AUTHORITY_PASSWORD")
	scanner := openManualDeferralLogin(t, ctx, callbackDeferralScanRole, "V2_CALLBACK_DEFERRAL_SCAN_PASSWORD")
	mutator := openManualDeferralLogin(t, ctx, callbackDeferralMutateRole, "V2_CALLBACK_DEFERRAL_MUTATE_PASSWORD")
	canceller := openManualDeferralLogin(t, ctx, platformRetryCancelRole, "V2_CALLBACK_DEFERRAL_CANCEL_PASSWORD")
	sweeper, err := NewCallbackDeferralSweeper(ctx, scanner, mutator)
	if err != nil {
		t.Fatal(err)
	}
	store := NewWithMatcher(router.db, matcher)
	for _, role := range []*sql.DB{reporter, applier} {
		for _, statement := range []string{
			`SELECT digest FROM v2_voice.callback_platform_fault_pilot_reports`,
			`UPDATE v2_routing.interactions SET revision=2 WHERE false`,
			`SET ROLE v2_callback_platform_fault_apply_executor`,
		} {
			_, denied := role.ExecContext(ctx, statement)
			assertCallbackReceiptSQLDenied(t, "callback platform fault privilege", denied)
		}
	}

	t.Run("a confirmed report followed by a real station claim keeps capacity held", func(t *testing.T) {
		station := newCallbackStationFixture(t, ctx, owner, router, 4*time.Second)
		registerCallbackStationPilot(t, station)
		station.exec(t, `INSERT INTO v2_voice.callback_platform_retry_pilot_policy (tenant_id,interaction_id) VALUES ($1,$2)`, station.tenant, station.callback)
		f := newPlatformRetryFixture(t, station, "trunk_lookup_failed")
		body, digest := f.reportBytes(t, f.input)
		f.expectPlatformApplyDenied(t, applier, f.applyLeaf, digest)
		wrongStage := f.input
		wrongStage.Stage = "timeout_unknown"
		wrongBody, wrongDigest := f.reportBytes(t, wrongStage)
		f.expectFaultReport(t, reporter, f.reportLeaf, wrongBody, wrongDigest, "")
		var denied int
		deniedErr := applier.QueryRowContext(ctx, `SELECT 1 FROM v2_voice.pilot_record_callback_platform_fault($1,$2,$3)`,
			f.applyLeaf[:], body, digest[:]).Scan(&denied)
		assertCallbackReceiptSQLDenied(t, "platform applier attempting to report", deniedErr)
		f.expectFaultReport(t, reporter, f.applyLeaf, body, digest, "")
		first := f.expectFaultReport(t, reporter, f.reportLeaf, body, digest, "stored")
		f.assertCapacityHeld(t)
		winner := beginPlatformRetryRace(t, ctx, claimant)
		loser := beginPlatformRetryRace(t, ctx, applier)
		var issued, deadline time.Time
		if err := queryPlatformStationClaim(winner, station).Scan(&issued, &deadline); err != nil {
			t.Fatal(err)
		}
		applyDone := make(chan error, 1)
		go func() { _, err := f.platformApply(loser, f.applyLeaf, digest); applyDone <- err }()
		// Record the actual conflicting lock before exposing the claim to apply.
		awaitPlatformRetryRace(t, ctx, owner, winner, loser, applyDone, sql.ErrNoRows)
		assertCallbackPilotReceipt(t, station, callbackStationPilotClaim{issuedAt: issued, deadline: deadline}, nil)
		waitCallbackEndDeadline(t, ctx, owner, station.reservation.Deadline)
		f.expectPlatformApplyDenied(t, applier, f.applyLeaf, digest)
		f.assertCapacityHeld(t)
		f.assertFaultReportReplay(t, reporter, body, digest, first)
		var episodes, due int
		f.scan(t, `SELECT (SELECT count(*) FROM v2_voice.callback_platform_retry_pilot_episodes WHERE tenant_id=$1),
			(SELECT count(*) FROM v2_voice.callback_deferral_pilot_outstanding WHERE tenant_id=$1)`, []any{f.tenant}, &episodes, &due)
		if episodes != 0 || due != 0 {
			t.Fatal("unresolved station claim spent a fault or entered the due queue")
		}
	})

	t.Run("fault apply before station claim closes the original reservation once", func(t *testing.T) {
		station := newCallbackStationFixture(t, ctx, owner, router, 0)
		registerCallbackStationPilot(t, station)
		station.exec(t, `INSERT INTO v2_voice.callback_platform_retry_pilot_policy (tenant_id,interaction_id) VALUES ($1,$2)`, station.tenant, station.callback)
		f := newPlatformRetryFixture(t, station, "origination_rejected_before_forward")
		body, digest := f.reportBytes(t, f.input)
		first := f.expectFaultReport(t, reporter, f.reportLeaf, body, digest, "stored")
		changed := f.input
		changed.ObservedAt = changed.ObservedAt.Add(time.Microsecond)
		changedBody, changedDigest := f.reportBytes(t, changed)
		f.expectFaultReport(t, reporter, f.reportLeaf, changedBody, changedDigest, "conflict")
		_, deniedErr := f.platformApply(reporter, f.reportLeaf, digest)
		assertCallbackReceiptSQLDenied(t, "platform reporter attempting to apply", deniedErr)
		f.expectPlatformApplyDenied(t, applier, f.reportLeaf, digest)
		f.expectPlatformApplyDenied(t, applier, f.applyLeaf, changedDigest)
		tx, err := applier.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		f.expectPlatformApply(t, tx, digest, "stored", 1, 5*time.Minute)
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		f.assertCapacityHeld(t)
		winner := beginPlatformRetryRace(t, ctx, applier)
		loser := beginPlatformRetryRace(t, ctx, claimant)
		stored := f.expectPlatformApply(t, winner, digest, "stored", 1, 5*time.Minute)
		claimDone := make(chan error, 1)
		go func() {
			var ignoredAt, ignoredDeadline time.Time
			claimDone <- queryPlatformStationClaim(loser, station).Scan(&ignoredAt, &ignoredDeadline)
		}()
		awaitPlatformRetryRace(t, ctx, owner, winner, loser, claimDone, sql.ErrNoRows)
		f.assertFaultReportReplay(t, reporter, body, digest, first)
		f.assertPlatformReplay(t, applier, digest, stored, 5*time.Minute)
		f.assertPlatformEpisode(t, stored, 0)
	})

	t.Run("one customer attempt then two platform retries and one platform exhaustion", func(t *testing.T) {
		noAnswerLanes, newNoAnswer := newCallbackNoAnswerConsumeFixtures(t, ctx, owner, router)
		first := newNoAnswer(t, 1, 3, true, false)
		first.grantConsumeFor(t, 5*time.Minute)
		charged := first.apply(t, noAnswerLanes.applier, "callback_deferred", "stored", time.Minute)
		station := first.callbackStationFixture
		station.exec(t, `INSERT INTO v2_voice.callback_platform_retry_pilot_policy (tenant_id,interaction_id,retry_minutes) VALUES ($1,$2,1)`,
			station.tenant, station.callback)
		seedPlatformRetryDueGrants(t, station)
		awaitPlatformRetryDue(t, ctx, owner, sweeper, charged.due.Time)
		stages := []string{"trunk_lookup_failed", "telephony_link_unavailable_before_forward", "origination_rejected_before_forward"}
		for index, stage := range stages {
			station = reservePlatformRetryAttempt(t, station, store)
			f := newPlatformRetryFixture(t, station, stage)
			body, digest := f.reportBytes(t, f.input)
			firstReceipt := f.expectFaultReport(t, reporter, f.reportLeaf, body, digest, "stored")
			var delay time.Duration
			if index < 2 {
				delay = time.Minute
			}
			stored := f.expectPlatformApply(t, applier, digest, "stored", int64(index+1), delay)
			f.assertPlatformEpisode(t, stored, 1)
			next := f.next(t, store)
			if next.Work == nil || next.Work.ID != f.ordinary || next.CallbackOffer != nil {
				t.Fatalf("deferred or exhausted platform callback reached the matcher: %+v", next)
			}
			if index == 2 {
				f.assertFaultReportReplay(t, reporter, body, digest, firstReceipt)
				f.assertPlatformReplay(t, applier, digest, stored, delay)
				remaining, err := sweeper.SweepOnce(ctx, CallbackDeferralCursor{}, 16)
				if err != nil || remaining.Scanned != 0 {
					t.Fatalf("terminal platform fault remained in due queue: %+v, %v", remaining, err)
				}
				break
			}
			if _, err := store.Transition(ctx, f.tenant, f.agent, f.ordinary, "decline", next.Work.Revision); err != nil {
				t.Fatal(err)
			}
			if index == 0 {
				// Reuse the first actual platform due row while its original lab
				// binding is active. The second platform retry still uses the scanner.
				if !t.Run("platform due resume wins against cancellation", func(t *testing.T) {
					resumeFirst := platformDueRaceFixture{platformRetryFixture: f, episode: stored, digest: digest}
					resumeFirst.store = store
					resumeFirst.qualify(t, owner, mutator, canceller, applier, "resume")
				}) {
					return
				}
			} else {
				awaitPlatformRetryDue(t, ctx, owner, sweeper, stored.due.Time)
				f.assertPlatformResume(t, stored)
			}
			f.assertFaultReportReplay(t, reporter, body, digest, firstReceipt)
			f.assertPlatformReplay(t, applier, digest, stored, delay)
		}
		first.sameConsume(t, charged, first.apply(t, noAnswerLanes.applier, "callback_deferred", "replayed", time.Minute))
	})
	t.Run("platform cancellation wins against a due resume", func(t *testing.T) {
		// The mixed fixture has finished and its test cleanup has disabled its
		// binding. Keep the fresh fixture's global inactivity check intact.
		cancelFirst := preparePlatformDueRace(t, ctx, owner, store, reporter, applier, mutator, canceller)
		cancelFirst.qualify(t, owner, canceller, mutator, applier, "cancel")
	})
}

type platformDueRaceFixture struct {
	platformRetryFixture
	episode platformRetryResult
	digest  [32]byte
}

type platformDueResult struct {
	outcome string
	state   sql.NullString
	rev     sql.NullInt64
	at      sql.NullTime
}

func preparePlatformDueRace(t *testing.T, ctx context.Context, owner *sql.DB, store *Store,
	reporter, applier, resume, cancel *sql.DB) platformDueRaceFixture {
	t.Helper()
	station := newCallbackStationFixture(t, ctx, owner, store, 0)
	station.exec(t, `INSERT INTO v2_voice.callback_platform_retry_pilot_policy (tenant_id,interaction_id,retry_minutes)
		VALUES ($1,$2,1)`, station.tenant, station.callback)
	station.exec(t, `INSERT INTO v2_voice.callback_deferral_pilot_registry (role_oid,tenant_id,purpose,enabled,not_before,not_after)
		SELECT name::regrole::oid,$1,purpose,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '5 minutes'
		FROM (VALUES ($2::text,'resume'),($3::text,'cancel')) AS grants(name,purpose)`, station.tenant, callbackDeferralMutateRole, platformRetryCancelRole)
	station.exec(t, `INSERT INTO v2_voice.callback_deferral_pilot_task_grants (role_oid,tenant_id,interaction_id,purpose,enabled,not_before,not_after)
		SELECT name::regrole::oid,$1,$2,purpose,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '5 minutes'
		FROM (VALUES ($3::text,'resume'),($4::text,'cancel')) AS grants(name,purpose)`, station.tenant, station.callback,
		callbackDeferralMutateRole, platformRetryCancelRole)
	f := newPlatformRetryFixture(t, station, "trunk_lookup_failed")
	body, digest := f.reportBytes(t, f.input)
	f.expectFaultReport(t, reporter, f.reportLeaf, body, digest, "stored")
	episode := f.expectPlatformApply(t, applier, digest, "stored", 1, time.Minute)
	f.assertPlatformEpisode(t, episode, 0)
	race := platformDueRaceFixture{platformRetryFixture: f, episode: episode, digest: digest}
	for _, test := range []struct {
		db     *sql.DB
		action string
	}{{resume, "resume"}, {resume, "cancel"}, {cancel, "resume"}} {
		if _, err := race.apply(test.db, test.action); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("pre-due or wrong-role action %q disclosed a result: %v", test.action, err)
		}
	}
	before := f.next(t, store)
	if before.CallbackReserved || before.CallbackOffer != nil || before.Work == nil || before.Work.ID != f.ordinary {
		t.Fatalf("a deferred platform fault entered the Redis matcher or kept capacity occupied: %+v", before)
	}
	if _, err := store.Transition(ctx, f.tenant, f.agent, f.ordinary, "decline", before.Work.Revision); err != nil {
		t.Fatal(err)
	}
	return race
}

func (f platformDueRaceFixture) apply(db callbackPickupQueryer, action string) (platformDueResult, error) {
	var result platformDueResult
	err := db.QueryRowContext(f.ctx, `SELECT outcome,interaction_state,revision,occurred_at
		FROM v2_voice.pilot_apply_callback_deferral($1,$2,$3,$4,$5)`,
		f.tenant, f.callback, f.episode.rev, f.episode.due.Time, action).
		Scan(&result.outcome, &result.state, &result.rev, &result.at)
	return result, err
}

func (f platformDueRaceFixture) qualify(t *testing.T, owner, winnerDB, loserDB, applier *sql.DB, action string) {
	t.Helper()
	losingAction, state, event := "resume", "callback_cancelled", "interaction.callback_deferred_cancelled"
	scheduled := 0
	if action == "resume" {
		losingAction, state, event = "cancel", "callback_waiting", "interaction.callback_resumed"
		scheduled = 60
	}
	waitCallbackEndDeadline(t, f.ctx, owner, f.episode.due.Time)
	var wasAvailable bool
	var idleAfterDecline time.Time
	f.scan(t, `SELECT available,idle_since FROM v2_routing.agent_state WHERE (tenant_id,agent_id)=($1,$2)`,
		[]any{f.tenant, f.agent}, &wasAvailable, &idleAfterDecline)
	if wasAvailable || !idleAfterDecline.After(f.episode.at) {
		t.Fatal("declining the ordinary offer did not record the expected unavailable agent before the due race")
	}
	winner := beginPlatformRetryRace(t, f.ctx, winnerDB)
	loser := beginPlatformRetryRace(t, f.ctx, loserDB)
	first, err := f.apply(winner, action)
	if err != nil || first.outcome != "stored" || !first.state.Valid || first.state.String != state ||
		!first.rev.Valid || first.rev.Int64 != f.episode.rev+1 || !first.at.Valid || first.at.Time.Before(f.episode.due.Time) {
		t.Fatalf("first %s did not settle the original due attempt: %+v, %v", action, first, err)
	}
	done := make(chan error, 1)
	go func() {
		result, err := f.apply(loser, losingAction)
		if err == nil && (result.outcome != "conflict" || result.state.Valid || result.rev.Valid || result.at.Valid) {
			err = fmt.Errorf("losing %s did not receive an opaque conflict: %+v", losingAction, result)
		}
		done <- err
	}()
	awaitPlatformRetryRace(t, f.ctx, owner, winner, loser, done, nil)
	replay, err := f.apply(winnerDB, action)
	if err != nil || replay.outcome != "replayed" || replay.state != first.state || replay.rev != first.rev ||
		!replay.at.Valid || !replay.at.Time.Equal(first.at.Time) {
		t.Fatalf("winning %s replay changed the original outcome: %+v, %v", action, replay, err)
	}
	f.assertPlatformReplay(t, applier, f.digest, f.episode, time.Minute)
	var work, originalRank, released, unchangedAgent, originalSource, transition, removedDue, exactEvent bool
	var eventCount int
	f.scan(t, `SELECT i.state=$4 AND i.revision=$5 AND i.work_kind='callback',
		i.enqueued_at=$6 AND i.queue_id=$7 AND i.callback_source_id=$8 AND d.original_enqueued_at=$6 AND d.source_task=$8,
		i.assigned_agent_id IS NULL AND i.offer_expires_at IS NULL AND r.state='platform_fault',
		a.available=$14 AND a.idle_since=$15,
		r.queue_id=$7 AND h.queue_id=$7 AND h.source_task=$8 AND h.original_enqueued_at=$6 AND h.platform_fault_count=1
			AND h.due_at=$9 AND h.applied_at=$16 AND h.with_report_digest=$17 AND s.source_kind='platform_fault',
		d.due_at=$9 AND d.deferred_revision=$5-1 AND d.occurred_at=$10 AND d.action=$11 AND d.scheduled_seconds=$12,
		NOT EXISTS (SELECT FROM v2_voice.callback_deferral_pilot_outstanding q WHERE (q.tenant_id,q.interaction_id)=(i.tenant_id,i.id)),
		(SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id)=(i.tenant_id,i.id)
			AND o.revision>=d.revision AND o.event_kind IN ('interaction.callback_deferred_cancelled','interaction.callback_resumed')),
		EXISTS (SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision)=(i.tenant_id,i.id,i.revision)
			AND o.event_kind=$13 AND o.occurred_at=$10 AND o.agent_id IS NULL)
		FROM v2_voice.callback_deferral_pilot_transitions d JOIN v2_voice.callback_deferral_pilot_sources s USING(tenant_id,attempt_id)
		JOIN v2_voice.callback_platform_retry_pilot_episodes h USING(tenant_id,attempt_id)
		JOIN v2_voice.callback_reservations r USING(tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(d.tenant_id,d.interaction_id)
		JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
		WHERE (d.tenant_id,d.interaction_id,d.attempt_id)=($1,$2,$3)`,
		[]any{f.tenant, f.callback, f.input.Attempt, state, first.rev.Int64, f.queued, f.queue, f.source,
			f.episode.due.Time, first.at.Time, action, scheduled, event, wasAvailable, idleAfterDecline, f.episode.at, f.digest[:]},
		&work, &originalRank, &released, &unchangedAgent, &originalSource, &transition, &removedDue, &eventCount, &exactEvent)
	if !work || !originalRank || !released || !unchangedAgent || !originalSource || !transition || !removedDue || eventCount != 1 || !exactEvent {
		t.Fatalf("%s race (%s against %s, due %s) did not preserve exact facts: work=%t rank=%t released=%t unchanged_agent=%t source=%t transition=%t due_removed=%t event_count=%d exact_event=%t",
			action, callbackDeferralMutateRole, platformRetryCancelRole, f.episode.due.Time.UTC().Format(time.RFC3339Nano),
			work, originalRank, released, unchangedAgent, originalSource, transition, removedDue, eventCount, exactEvent)
	}
	if _, err := f.store.SetAvailable(f.ctx, f.tenant, f.agent, true); err != nil {
		t.Fatal(err)
	}
	after := f.next(t, f.store)
	if action == "resume" {
		offer := f.requireOffer(t, after)
		if offer.Revision != first.rev.Int64+1 {
			t.Fatalf("Redis matcher did not offer the resumed callback at its next exact revision: %+v", offer)
		}
	} else if after.CallbackReserved || after.CallbackOffer != nil || after.Work == nil || after.Work.ID != f.ordinary {
		t.Fatalf("Redis matcher reoffered the cancelled callback or failed to use released capacity: %+v", after)
	}
	t.Logf("CALLBACK_PLATFORM_DUE_LOCK_ORDER winner=%s loser=%s revision=%d", action, losingAction, first.rev.Int64)
}

func queryPlatformStationClaim(db callbackPickupQueryer, f callbackStationFixture) *sql.Row {
	return db.QueryRowContext(f.ctx, callbackStationPilotClaimSQL, f.tenant, f.agent, f.reservation.AttemptID,
		f.owner.fingerprint[:], f.scope.RuntimeID, f.scope.AdapterBoot, f.scope.SwitchCore, f.scope.ObservationID, f.digest[:])
}

type platformRetryRaceTx struct {
	*sql.Tx
	pid int
}

func beginPlatformRetryRace(t *testing.T, ctx context.Context, db *sql.DB) platformRetryRaceTx {
	t.Helper()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback() })
	var pid int
	if err = tx.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil || pid <= 0 {
		t.Fatalf("could not measure race backend: %v", err)
	}
	return platformRetryRaceTx{Tx: tx, pid: pid}
}

func awaitPlatformRetryRace(t *testing.T, ctx context.Context, observer *sql.DB, winner, loser platformRetryRaceTx, done <-chan error, wantErr error) {
	t.Helper()
	lockCtx, cancel := context.WithTimeout(ctx, 180*time.Millisecond)
	defer cancel()
	for {
		var waiting bool
		err := observer.QueryRowContext(lockCtx, `SELECT $1::int=ANY(pg_blocking_pids($2))`, winner.pid, loser.pid).Scan(&waiting)
		if err != nil {
			t.Fatalf("loser did not wait on the winning tenant transaction: %v", err)
		}
		if waiting {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("loser completed before the winning tenant transaction committed: %v", err)
		case <-lockCtx.Done():
			t.Fatal("loser did not contend for the exact tenant lock")
		case <-time.After(3 * time.Millisecond):
		}
	}
	if err := winner.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, wantErr) {
			t.Fatalf("loser did not match its expected result after winner committed: got %v, want %v", err, wantErr)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := loser.Rollback(); err != nil {
		t.Fatal(err)
	}
}

func newPlatformRetryFixture(t *testing.T, station callbackStationFixture, stage string) platformRetryFixture {
	t.Helper()
	f := platformRetryFixture{callbackStationFixture: station, input: voicewire.CallbackPlatformFaultReport{
		Tenant: station.tenant, Attempt: station.reservation.AttemptID, Interaction: station.callback,
		Revision: station.revision + 1, Stage: stage,
	}}
	f.reportLeaf = sha256.Sum256([]byte("disposable platform fault reporter scope " + f.input.Attempt))
	f.applyLeaf = sha256.Sum256([]byte("disposable platform fault applier scope " + f.input.Attempt))
	f.scan(t, `SELECT gen_random_uuid(),clock_timestamp()`, nil, &f.input.Request, &f.input.ObservedAt)
	f.input.ObservedAt = f.input.ObservedAt.UTC()
	f.exec(t, `INSERT INTO v2_voice.callback_platform_retry_pilot_preparations(tenant_id,attempt_id,interaction_id,reserved_revision,
		request_id,stage,report_leaf_fingerprint,apply_leaf_fingerprint,enabled,not_before,not_after)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '4 minutes')`,
		f.tenant, f.input.Attempt, f.callback, f.input.Revision, f.input.Request, f.input.Stage, f.reportLeaf[:], f.applyLeaf[:])
	return f
}

func (f platformRetryFixture) reportBytes(t *testing.T, input voicewire.CallbackPlatformFaultReport) ([]byte, [32]byte) {
	t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return body, sha256.Sum256(body)
}

func (f platformRetryFixture) expectFaultReport(t *testing.T, db callbackPickupQueryer, leaf [32]byte, body []byte, digest [32]byte, outcome string) platformFaultReportResult {
	t.Helper()
	var got platformFaultReportResult
	err := db.QueryRowContext(f.ctx, `SELECT outcome,digest,recorded_at FROM v2_voice.pilot_record_callback_platform_fault($1,$2,$3)`,
		leaf[:], body, digest[:]).Scan(&got.outcome, &got.digest, &got.recorded)
	if outcome == "" && errors.Is(err, sql.ErrNoRows) {
		return got
	}
	positive := outcome == "stored" || outcome == "replayed"
	if outcome == "" || err != nil || got.outcome != outcome || got.recorded.Valid != positive ||
		positive && (!bytes.Equal(got.digest, digest[:]) || got.recorded.Time.Before(f.input.ObservedAt)) || !positive && got.digest != nil {
		t.Fatalf("platform fault report %q mismatch: outcome=%q clock_set=%t err=%v", outcome, got.outcome, got.recorded.Valid, err)
	}
	return got
}

func (f platformRetryFixture) assertFaultReportReplay(t *testing.T, db *sql.DB, body []byte, digest [32]byte, first platformFaultReportResult) {
	t.Helper()
	replay := f.expectFaultReport(t, db, f.reportLeaf, body, digest, "replayed")
	if !first.recorded.Time.Equal(replay.recorded.Time) {
		t.Fatal("platform fault report replay changed the original receipt clock")
	}
}

func (f platformRetryFixture) platformApply(db callbackPickupQueryer, leaf [32]byte, digest [32]byte) (platformRetryResult, error) {
	var got platformRetryResult
	err := db.QueryRowContext(f.ctx, `SELECT outcome,platform_fault_count,interaction_state,revision,due_at,occurred_at
		FROM v2_voice.pilot_apply_callback_platform_fault($1,$2,$3,$4)`, leaf[:], f.tenant, f.input.Attempt, digest[:]).
		Scan(&got.outcome, &got.count, &got.state, &got.rev, &got.due, &got.at)
	return got, err
}

func (f platformRetryFixture) expectPlatformApplyDenied(t *testing.T, db *sql.DB, leaf [32]byte, digest [32]byte) {
	t.Helper()
	if got, err := f.platformApply(db, leaf, digest); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("denied platform apply returned %+v, %v", got, err)
	}
}

func (f platformRetryFixture) expectPlatformApply(t *testing.T, db callbackPickupQueryer, digest [32]byte, outcome string, ordinal int64, delay time.Duration) platformRetryResult {
	t.Helper()
	got, err := f.platformApply(db, f.applyLeaf, digest)
	state := "callback_platform_exhausted"
	if delay > 0 {
		state = "callback_deferred"
	}
	if err != nil || got.outcome != outcome || got.state != state || got.count != ordinal || got.rev != f.input.Revision+1 ||
		got.at.Before(f.input.ObservedAt) || got.due.Valid != (delay > 0) || got.due.Valid && got.due.Time.Sub(got.at) != delay {
		t.Fatalf("platform apply should be %s at ordinal %d with state %s and delay %s: got %+v, %v", outcome, ordinal, state, delay, got, err)
	}
	return got
}

func (f platformRetryFixture) assertPlatformReplay(t *testing.T, db *sql.DB, digest [32]byte, first platformRetryResult, delay time.Duration) {
	t.Helper()
	replay := f.expectPlatformApply(t, db, digest, "replayed", first.count, delay)
	if !first.at.Equal(replay.at) || !first.due.Time.Equal(replay.due.Time) {
		t.Fatal("platform retry replay changed the occurrence or due time")
	}
}

func (f platformRetryFixture) assertPlatformEpisode(t *testing.T, stored platformRetryResult, customerCount int) {
	t.Helper()
	var exact bool
	var autoCount, manualCount, dueRows, notices, nativeClaims int
	f.scan(t, `SELECT i.state=$3 AND i.assigned_agent_id IS NULL AND i.enqueued_at=$4 AND i.callback_source_id=$5
		AND r.state='platform_fault' AND h.platform_fault_count=$6 AND h.original_enqueued_at=$4
		AND h.reason_code='callback_platform_fault' AND h.delay_source='platform_fault' AND h.applied_at=$7 AND a.available AND a.idle_since=$7,
		(SELECT count(*) FROM v2_voice.callback_no_answer_apply_pilot_consumptions x WHERE (x.tenant_id,x.interaction_id)=(i.tenant_id,i.id)),
		(SELECT count(*) FROM v2_voice.callback_manual_deferral_pilot_episodes x WHERE (x.tenant_id,x.interaction_id)=(i.tenant_id,i.id)),
		(SELECT count(*) FROM v2_voice.callback_deferral_pilot_outstanding d WHERE (d.tenant_id,d.interaction_id)=(i.tenant_id,i.id)),
		(SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision)=(i.tenant_id,i.id,i.revision)
		  AND o.event_kind=$8 AND o.occurred_at=$7 AND o.agent_id=r.agent_id),
		(SELECT count(*) FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id))
		FROM v2_voice.callback_platform_retry_pilot_episodes AS h JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id,i.revision)=(h.tenant_id,h.interaction_id,h.revision)
		JOIN v2_routing.agent_state AS a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
		WHERE (h.tenant_id,h.attempt_id)=($1,$2)`, []any{f.tenant, f.input.Attempt, stored.state, f.queued, f.source, stored.count, stored.at,
		platformFaultEvent(stored)}, &exact, &autoCount, &manualCount, &dueRows, &notices, &nativeClaims)
	expectedDue := 0
	if stored.due.Valid {
		expectedDue = 1
	}
	if !exact || autoCount != customerCount || manualCount != 0 || dueRows != expectedDue || notices != 1 || nativeClaims != 0 {
		t.Fatalf("platform episode did not preserve rank, separate customer budget and unique capacity release: exact=%t automatic=%d manual=%d due=%d notice=%d native=%d",
			exact, autoCount, manualCount, dueRows, notices, nativeClaims)
	}
}

func platformFaultEvent(stored platformRetryResult) string {
	if stored.due.Valid {
		return "interaction.callback_platform_fault_deferred"
	}
	return "interaction.callback_platform_exhausted"
}

func seedPlatformRetryDueGrants(t *testing.T, f callbackStationFixture) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_deferral_pilot_registry (role_oid,tenant_id,purpose,enabled,not_before,not_after)
		SELECT name::regrole::oid,$1,purpose,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '5 minutes'
		FROM (VALUES ($2::text,'scan'),($3::text,'resume'),($4::text,'cancel')) AS x(name,purpose)`,
		f.tenant, callbackDeferralScanRole, callbackDeferralMutateRole, platformRetryCancelRole)
	f.exec(t, `INSERT INTO v2_voice.callback_deferral_pilot_task_grants (role_oid,tenant_id,interaction_id,purpose,enabled,not_before,not_after)
		SELECT name::regrole::oid,$1,$2,purpose,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '5 minutes'
		FROM (VALUES ($3::text,'resume'),($4::text,'cancel')) AS x(name,purpose)`, f.tenant, f.callback, callbackDeferralMutateRole, platformRetryCancelRole)
}

func awaitPlatformRetryDue(t *testing.T, ctx context.Context, db *sql.DB, sweeper *CallbackDeferralSweeper, due time.Time) {
	t.Helper()
	before, err := sweeper.SweepOnce(ctx, CallbackDeferralCursor{}, 16)
	if err != nil || before.Scanned != 0 {
		t.Fatalf("callback was discovered before its due time: %+v, %v", before, err)
	}
	waitCallbackEndDeadline(t, ctx, db, due)
	after, err := sweeper.SweepOnce(ctx, CallbackDeferralCursor{}, 16)
	if err != nil || after.Scanned != 1 || after.Stored != 1 || len(after.Failures) != 0 {
		t.Fatalf("callback did not resume through the real due scanner: %+v, %v", after, err)
	}
}

func reservePlatformRetryAttempt(t *testing.T, f callbackStationFixture, store *Store) callbackStationFixture {
	t.Helper()
	if _, err := store.SetAvailable(f.ctx, f.tenant, f.agent, true); err != nil {
		t.Fatal(err)
	}
	offer := f.requireOffer(t, f.next(t, store))
	f.scan(t, `SELECT gen_random_uuid()`, nil, &f.owner.request)
	reservation, err := store.ReserveCallback(f.ctx, f.tenant, f.agent, f.callback, f.owner.request, offer.Revision, f.owner.fingerprint)
	if err != nil || reservation.AttemptID == "" || reservation.AttemptID == f.reservation.AttemptID {
		t.Fatalf("expected a distinct reservation at the original callback rank: %+v, %v", reservation, err)
	}
	f.reservation, f.revision = reservation, offer.Revision
	f.digest = sha256.Sum256([]byte("disposable platform retry station token " + reservation.AttemptID))
	return f
}

func (f platformRetryFixture) assertPlatformResume(t *testing.T, stored platformRetryResult) {
	t.Helper()
	var exact bool
	f.scan(t, `SELECT i.state='callback_waiting' AND i.assigned_agent_id IS NULL AND i.enqueued_at=$3 AND i.callback_source_id=$4
		AND d.action='resume' AND d.scheduled_seconds=60 AND d.due_at=$5 AND d.occurred_at>=d.due_at
		FROM v2_routing.interactions i JOIN v2_voice.callback_deferral_pilot_transitions d ON (d.tenant_id,d.interaction_id,d.revision)=(i.tenant_id,i.id,i.revision)
		WHERE (i.tenant_id,i.id,d.attempt_id)=($1,$2,$6)`, []any{f.tenant, f.callback, f.queued, f.source, stored.due.Time, f.input.Attempt}, &exact)
	if !exact {
		t.Fatal("platform due resume changed the original FIFO or the scheduled interval")
	}
}
