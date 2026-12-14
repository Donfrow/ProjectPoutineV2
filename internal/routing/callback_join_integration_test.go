package routing

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type callbackJoinFixture struct {
	callbackStationFixture
	authority *Store
	scope     CallbackJoinScope
	park      CallbackNativeFact
}

func TestCallbackJoinedLifecyclePostgres(t *testing.T) {
	ctx, owner, role := openCallbackStationPostgres(t)

	t.Run("exact pickup, two terminals and session-owned disposition", func(t *testing.T) {
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, role, 0))
		f.denyRoleWrites(t)
		f.denyBegin(t, role, f.owner.fingerprint, f.scope)
		f.denyBegin(t, f.authority, f.sibling.fingerprint, f.scope)
		foreign := f.scope
		foreign.TokenDigest = [32]byte{1}
		f.denyBegin(t, f.authority, f.owner.fingerprint, foreign)

		joined := f.begin(t)
		if _, err := f.authority.BeginCallbackJoin(ctx, f.tenant, f.agent, joined.AttemptID,
			f.owner.fingerprint, CallbackJoinProof{Scope: f.scope, Park: f.park}); !errors.Is(err, ErrConflict) {
			t.Fatalf("exact join replay did not preserve one-shot authorization: %v", err)
		}
		f.denyRoleStatement(t, "joined attempt update",
			`UPDATE v2_voice.callback_joined_attempts SET attempt_id=attempt_id WHERE tenant_id=$1 AND attempt_id=$2`,
			f.tenant, joined.AttemptID)
		if _, err := f.authority.AuthorizeCallbackBridge(ctx, f.tenant, f.agent, joined.AttemptID, f.sibling.fingerprint, f.scope); err == nil {
			t.Fatal("sibling session authorized native bridge")
		}
		f.denyBridge(t, f.scope, f.fact(t, 20))
		f.assertSettlementDenied(t, f.authority, f.tenant, joined.AttemptID, CallbackStationProof{
			Scope: f.scope.Station, TokenDigest: f.scope.TokenDigest, Kind: "station-terminal",
			StationLeg: f.scope.StationLeg, At: f.fact(t, 22).At,
		})
		f.authorize(t)
		if _, err := f.authority.AuthorizeCallbackBridge(ctx, f.tenant, f.agent, joined.AttemptID,
			f.owner.fingerprint, f.scope); !errors.Is(err, ErrConflict) {
			t.Fatalf("exact bridge authority replay did not preserve one-shot authorization: %v", err)
		}
		f.denyBridge(t, f.scope, f.park)
		bridge := f.fact(t, 25)
		f.denyBridge(t, foreign, bridge)
		f.recordBridge(t, bridge)
		f.recordBridge(t, bridge)
		if _, err := f.authority.RecordCallbackBridge(ctx, f.sibling.request, joined.AttemptID, CallbackBridgeProof{
			Scope: f.scope, Bridge: bridge,
		}); err == nil {
			t.Fatal("foreign tenant obtained an exact replay for the original bridge")
		}
		changed := bridge
		changed.Sequence++
		f.denyBridge(t, f.scope, changed)
		f.assertWorkState(t, "callback_active")
		active := f.status(t, f.owner.fingerprint)
		if active.Work.State != "callback_active" || active.Work.Channel != "callback" || len(active.Dispositions) != 0 {
			t.Fatalf("signed-in callback pickup showed the wrong work state: %+v", active)
		}
		f.denyRoleStatement(t, "release of active callback capacity",
			`UPDATE v2_routing.interactions SET state='callback_waiting',assigned_agent_id=NULL,revision=revision+1
			 WHERE tenant_id=$1 AND id=$2`, f.tenant, f.callback)

		f.denyTerminal(t, f.scope, f.sibling.request, f.fact(t, 27))
		f.denyTerminal(t, f.scope, f.scope.StationLeg, f.park)
		station := f.fact(t, 30)
		f.terminal(t, f.scope.StationLeg, station)
		f.terminal(t, f.scope.StationLeg, station)
		changed = station
		changed.Sequence++
		f.denyTerminal(t, f.scope, f.scope.StationLeg, changed)
		f.denyFinalize(t, true)
		f.assertWorkState(t, "callback_active")
		recipient := f.fact(t, 40)
		f.terminal(t, f.scope.RecipientLeg, recipient)
		f.denyFinalize(t, false)
		final := f.finalize(t, true, "bridged")
		replayed := f.finalize(t, true, "bridged")
		if !replayed.FinalizedAt.Equal(*final.FinalizedAt) {
			t.Fatal("finalize replay changed the exact receipt")
		}
		f.assertWorkState(t, "callback_wrap_up")

		const disposition = "joined-contact"
		if _, err := role.CreateDisposition(ctx, f.tenant, disposition, "Contact reached"); err != nil {
			t.Fatalf("seed the permitted disposition through the normal role: %v", err)
		}
		wrap := f.status(t, f.owner.fingerprint)
		if wrap.Work.State != "callback_wrap_up" || len(wrap.Dispositions) != 1 || wrap.Dispositions[0].ID != disposition {
			t.Fatalf("callback Wrap-up lacked the permitted disposition: %+v", wrap)
		}
		f.denyStatus(t, f.sibling.fingerprint)
		requestID := f.owner.request
		f.denyCompletion(t, f.sibling.fingerprint, wrap.Work.Revision, requestID, disposition)
		f.denyCompletion(t, f.owner.fingerprint, wrap.Work.Revision-1, requestID, disposition)
		f.denyCompletion(t, f.owner.fingerprint, wrap.Work.Revision, requestID, "unavailable")
		if _, err := role.Transition(ctx, f.tenant, f.agent, f.callback, "complete", wrap.Work.Revision); !errors.Is(err, ErrConflict) {
			t.Fatalf("generic completion transition did not refuse joined callback: %v", err)
		}
		if _, err := role.Complete(ctx, f.tenant, f.agent, f.callback, wrap.Work.Revision, requestID, disposition); !errors.Is(err, ErrConflict) {
			t.Fatalf("generic keyed completion did not refuse joined callback: %v", err)
		}
		first := f.complete(t, wrap.Work.Revision, requestID, disposition)
		retry := f.complete(t, wrap.Work.Revision, requestID, disposition)
		if first.Work.Revision != retry.Work.Revision {
			t.Fatal("exact disposition replay changed the callback revision")
		}
		f.denyCompletion(t, f.owner.fingerprint, wrap.Work.Revision, requestID, "")
		f.denyCompletion(t, f.sibling.fingerprint, wrap.Work.Revision, requestID, disposition)
		if _, err := role.Complete(ctx, f.tenant, f.agent, f.callback, wrap.Work.Revision, requestID, disposition); !errors.Is(err, ErrConflict) {
			t.Fatalf("generic completion read a callback's exact keyed receipt: %v", err)
		}
		f.assertOutbox(t, 1, 1, 1)
		var reservation string
		f.scan(t, `SELECT state FROM v2_voice.callback_reservations WHERE tenant_id=$1 AND attempt_id=$2`,
			[]any{f.tenant, f.reservation.AttemptID}, &reservation)
		if reservation != "completed" {
			t.Fatalf("joined callback reservation ended in %s instead of completed", reservation)
		}
		var recorded int
		f.scan(t, `SELECT count(*) FROM v2_routing.completion_receipts
			WHERE tenant_id=$1 AND interaction_id=$2 AND agent_id=$3 AND request_id=$4 AND from_revision=$5
			  AND disposition_id=$6 AND disposition_label='Contact reached'`,
			[]any{f.tenant, f.callback, f.agent, requestID, wrap.Work.Revision, disposition}, &recorded)
		if recorded != 1 {
			t.Fatalf("joined callback disposition receipts = %d, want one exact receipt", recorded)
		}
		if next := f.next(t, role); next.Work == nil || next.Work.ID != f.ordinary {
			t.Fatalf("ordinary work did not receive the released capacity: %+v", next)
		}
	})

	t.Run("historic pickup after logout with terminal-first delivery", func(t *testing.T) {
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, role, 0))
		f.begin(t)
		f.authorize(t)
		bridge := f.fact(t, 20)
		f.exec(t, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, f.owner.fingerprint[:])
		station, recipient := f.fact(t, 30), f.fact(t, 40)
		f.terminal(t, f.scope.RecipientLeg, recipient)
		f.assertCapacityHeld(t)
		f.terminal(t, f.scope.StationLeg, station)
		f.denyFinalize(t, true)
		f.denyBridge(t, f.scope, f.fact(t, 35))
		f.recordBridge(t, bridge)
		f.assertWorkState(t, "callback_active")
		f.finalize(t, true, "bridged")
		f.assertWorkState(t, "callback_wrap_up")
		f.denyStatus(t, f.owner.fingerprint)
		f.denyStatus(t, f.sibling.fingerprint)
		var revision int64
		f.scan(t, `SELECT revision FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.callback}, &revision)
		f.denyCompletion(t, f.owner.fingerprint, revision, f.owner.request, "")
		f.denyCompletion(t, f.sibling.fingerprint, revision, f.owner.request, "")
		f.assertOutbox(t, 1, 1, 0)
	})

	t.Run("expired signed-in owner cannot inspect or complete wrap-up", func(t *testing.T) {
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, role, 0))
		f.begin(t)
		f.authorize(t)
		f.recordBridge(t, f.fact(t, 20))
		f.terminal(t, f.scope.StationLeg, f.fact(t, 30))
		f.terminal(t, f.scope.RecipientLeg, f.fact(t, 40))
		f.finalize(t, true, "bridged")
		wrap := f.status(t, f.owner.fingerprint)
		f.exec(t, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second'
			WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, f.owner.fingerprint[:])
		f.denyStatus(t, f.owner.fingerprint)
		f.denyCompletion(t, f.owner.fingerprint, wrap.Work.Revision, f.owner.request, "")
		f.assertWorkState(t, "callback_wrap_up")
		f.assertOutbox(t, 1, 1, 0)
	})

	t.Run("terminal proof from both legs before no-bridge requeue", func(t *testing.T) {
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, role, 0))
		f.begin(t)
		if got, err := role.CancelCallback(ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint); err != nil || got.State != "reserved" {
			t.Fatalf("joined callback cancel did not retain capacity: %+v, %v", got, err)
		}
		f.terminal(t, f.scope.StationLeg, f.fact(t, 30))
		f.denyFinalize(t, false)
		f.assertCapacityHeld(t)
		f.terminal(t, f.scope.RecipientLeg, f.fact(t, 40))
		f.denyFinalize(t, true)
		f.finalize(t, false, "no-bridge")
		f.finalize(t, false, "no-bridge")
		f.denyBridge(t, f.scope, f.fact(t, 22))
		f.denyStatus(t, f.owner.fingerprint)
		assertCallbackReservationReleased(t, f.callbackOfferFixture)
		f.assertOutbox(t, 0, 0, 0)
	})

	t.Run("elapsed deadline denies new bridge authority but preserves the hold", func(t *testing.T) {
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, role, 750*time.Millisecond))
		f.begin(t)
		timer := time.NewTimer(time.Until(f.reservation.Deadline) + 20*time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		if _, err := f.authority.AuthorizeCallbackBridge(ctx, f.tenant, f.agent, f.reservation.AttemptID,
			f.owner.fingerprint, f.scope); err == nil {
			t.Fatal("expired reservation authorized a new bridge")
		}
		f.assertCapacityHeld(t)
		f.terminal(t, f.scope.StationLeg, f.fact(t, 30))
		f.terminal(t, f.scope.RecipientLeg, f.fact(t, 40))
		f.finalize(t, false, "no-bridge")
		assertCallbackReservationReleased(t, f.callbackOfferFixture)
		f.assertOutbox(t, 0, 0, 0)
	})
}

func startCallbackJoinFixture(t *testing.T, station callbackStationFixture) callbackJoinFixture {
	t.Helper()
	f := callbackJoinFixture{callbackStationFixture: station, authority: New(station.db)}
	station.claim(t, f.authority)
	f.scope.Station, f.scope.TokenDigest = station.scope, station.digest
	f.scan(t, `SELECT gen_random_uuid(),gen_random_uuid()`, nil, &f.scope.StationLeg, &f.scope.RecipientLeg)
	f.park = f.fact(t, 10)
	return f
}

func (f callbackJoinFixture) fact(t *testing.T, sequence int64) CallbackNativeFact {
	t.Helper()
	fact := CallbackNativeFact{Sequence: sequence}
	f.scan(t, `SELECT clock_timestamp()`, nil, &fact.At)
	return fact
}

func (f callbackJoinFixture) denyBegin(t *testing.T, store *Store, session [32]byte, scope CallbackJoinScope) {
	t.Helper()
	if _, err := store.BeginCallbackJoin(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, session,
		CallbackJoinProof{Scope: scope, Park: f.park}); err == nil {
		t.Fatal("untrusted role or changed scope received join authority")
	}
}

func (f callbackJoinFixture) begin(t *testing.T) CallbackJoinedAttempt {
	t.Helper()
	got, err := f.authority.BeginCallbackJoin(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint,
		CallbackJoinProof{Scope: f.scope, Park: f.park})
	if err != nil || got.AttemptID != f.reservation.AttemptID || got.Scope != f.scope || got.Park.Sequence != f.park.Sequence ||
		!got.Park.At.Equal(f.park.At) || got.ClaimedAt.IsZero() {
		t.Fatalf("joined claim lacked the exact committed station scope: %+v, %v", got, err)
	}
	return got
}

func (f callbackJoinFixture) authorize(t *testing.T) {
	t.Helper()
	got, err := f.authority.AuthorizeCallbackBridge(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope)
	if err != nil || got.Scope != f.scope || got.BridgeClaimedAt == nil || !got.BridgeClaimedAt.Before(f.reservation.Deadline) {
		t.Fatalf("expected one exact bridge authorization before cutoff: %+v, %v", got, err)
	}
}

func (f callbackJoinFixture) recordBridge(t *testing.T, fact CallbackNativeFact) {
	t.Helper()
	got, err := f.authority.RecordCallbackBridge(f.ctx, f.tenant, f.reservation.AttemptID, CallbackBridgeProof{Scope: f.scope, Bridge: fact})
	if err != nil || got.Bridge == nil || got.Bridge.Sequence != fact.Sequence || !got.Bridge.At.Equal(fact.At) {
		t.Fatalf("exact native bridge proof did not commit or replay: %+v, %v", got, err)
	}
}

func (f callbackJoinFixture) denyBridge(t *testing.T, scope CallbackJoinScope, fact CallbackNativeFact) {
	t.Helper()
	if _, err := f.authority.RecordCallbackBridge(f.ctx, f.tenant, f.reservation.AttemptID, CallbackBridgeProof{Scope: scope, Bridge: fact}); err == nil {
		t.Fatal("invalid, changed or previously settled native bridge proof was accepted")
	}
}

func (f callbackJoinFixture) terminal(t *testing.T, leg string, fact CallbackNativeFact) {
	t.Helper()
	got, err := f.authority.RecordCallbackTerminal(f.ctx, f.tenant, f.reservation.AttemptID,
		CallbackTerminalProof{Scope: f.scope, Leg: leg, Terminal: fact})
	if err != nil {
		t.Fatalf("exact terminal proof did not commit or replay: %v", err)
	}
	stored := got.StationTerminal
	if leg == f.scope.RecipientLeg {
		stored = got.RecipientTerminal
	}
	if stored == nil || stored.Sequence != fact.Sequence || !stored.At.Equal(fact.At) {
		t.Fatalf("terminal saved the wrong native fact: %+v", stored)
	}
}

func (f callbackJoinFixture) denyTerminal(t *testing.T, scope CallbackJoinScope, leg string, fact CallbackNativeFact) {
	t.Helper()
	if _, err := f.authority.RecordCallbackTerminal(f.ctx, f.tenant, f.reservation.AttemptID,
		CallbackTerminalProof{Scope: scope, Leg: leg, Terminal: fact}); err == nil {
		t.Fatal("invalid or changed native terminal proof was accepted")
	}
}

func (f callbackJoinFixture) finalize(t *testing.T, bridged bool, outcome string) CallbackJoinedAttempt {
	t.Helper()
	got, err := f.authority.FinalizeCallbackJoin(f.ctx, f.tenant, f.reservation.AttemptID, f.scope, bridged)
	if err != nil || got.FinalOutcome != outcome || got.FinalizedAt == nil || got.StationTerminal == nil || got.RecipientTerminal == nil {
		t.Fatalf("joined finalization lacked its exact outcome or terminal pair: %+v, %v", got, err)
	}
	return got
}

func (f callbackJoinFixture) denyFinalize(t *testing.T, bridged bool) {
	t.Helper()
	if _, err := f.authority.FinalizeCallbackJoin(f.ctx, f.tenant, f.reservation.AttemptID, f.scope, bridged); err == nil {
		t.Fatal("joined finalization accepted missing or incompatible bridge/terminal evidence")
	}
}

func (f callbackJoinFixture) assertWorkState(t *testing.T, state string) {
	t.Helper()
	matcher := &callbackOfferTestMatcher{}
	for _, store := range []*Store{f.store, NewWithMatcher(f.store.db, matcher)} {
		if snapshot := f.next(t, store); snapshot.CallbackOffer != nil || snapshot.Work != nil && snapshot.Work.ID != f.callback {
			t.Fatalf("capacity in %s accepted a second assignment: %+v", state, snapshot)
		}
	}
	if len(matcher.tasks) != 0 {
		t.Fatalf("candidate matcher considered competing tasks while %s held capacity", state)
	}
	var actualState, assigned, ordinaryState, parent string
	var enqueued time.Time
	f.scan(t, `SELECT state,assigned_agent_id,callback_source_id,enqueued_at FROM v2_routing.interactions
		WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.callback}, &actualState, &assigned, &parent, &enqueued)
	f.scan(t, `SELECT state FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.ordinary}, &ordinaryState)
	if actualState != state || assigned != f.agent || ordinaryState != "pending" || parent != f.source || !enqueued.Equal(f.queued) {
		t.Fatalf("joined work lost exact state, assignment or lineage: callback=%s ordinary=%s", actualState, ordinaryState)
	}
}

func (f callbackJoinFixture) status(t *testing.T, session [32]byte) CallbackJoinedWork {
	t.Helper()
	got, err := f.authority.CallbackJoinedStatus(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, session)
	if err != nil || got.AttemptID != f.reservation.AttemptID || got.Work.ID != f.callback {
		t.Fatalf("exact owner could not inspect joined work: %+v, %v", got, err)
	}
	return got
}

func (f callbackJoinFixture) denyStatus(t *testing.T, session [32]byte) {
	t.Helper()
	if _, err := f.authority.CallbackJoinedStatus(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, session); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unauthorized session learned joined work status: %v", err)
	}
}

func (f callbackJoinFixture) complete(t *testing.T, revision int64, requestID, disposition string) CallbackJoinedWork {
	t.Helper()
	got, err := f.authority.CompleteCallbackJoin(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, f.callback, revision,
		f.owner.fingerprint, requestID, disposition)
	if err != nil || got.Work.ID != f.callback || got.Work.State != "callback_completed" || got.Work.Revision != revision+1 {
		t.Fatalf("exact disposition did not complete the original callback: %+v, %v", got, err)
	}
	return got
}

func (f callbackJoinFixture) denyCompletion(t *testing.T, session [32]byte, revision int64, requestID, disposition string) {
	t.Helper()
	if _, err := f.authority.CompleteCallbackJoin(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, f.callback, revision,
		session, requestID, disposition); err == nil {
		t.Fatal("invalid or unauthorized callback completion was accepted")
	}
}

func (f callbackJoinFixture) assertOutbox(t *testing.T, pickups, wraps, completions int) {
	t.Helper()
	var gotPickups, gotWraps, gotCompletions int
	f.scan(t, `SELECT count(*) FILTER (WHERE event_kind='interaction.callback_bridged'),
		count(*) FILTER (WHERE event_kind='interaction.callback_wrap_up'),
		count(*) FILTER (WHERE event_kind='interaction.callback_completed')
		FROM v2_routing.outbox WHERE tenant_id=$1 AND interaction_id=$2`,
		[]any{f.tenant, f.callback}, &gotPickups, &gotWraps, &gotCompletions)
	if gotPickups != pickups || gotWraps != wraps || gotCompletions != completions {
		t.Fatalf("callback lifecycle outbox had %d pickup, %d wrap, %d completion events; want %d/%d/%d",
			gotPickups, gotWraps, gotCompletions, pickups, wraps, completions)
	}
}

func (f callbackJoinFixture) denyRoleWrites(t *testing.T) {
	t.Helper()
	for _, statement := range []struct {
		name  string
		query string
		args  []any
	}{
		{"work transition", `UPDATE v2_routing.interactions SET state='callback_active',revision=revision+1
			WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.callback}},
		{"reservation transition", `UPDATE v2_voice.callback_reservations SET state='connected'
			WHERE tenant_id=$1 AND attempt_id=$2`, []any{f.tenant, f.reservation.AttemptID}},
		{"reservation release without terminal evidence", `UPDATE v2_voice.callback_reservations SET state='cancelled'
			WHERE tenant_id=$1 AND attempt_id=$2`, []any{f.tenant, f.reservation.AttemptID}},
		{"work requeue without terminal evidence", `UPDATE v2_routing.interactions
			SET state='callback_waiting',assigned_agent_id=NULL,revision=revision+1
			WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.callback}},
		{"pickup outbox insert", `INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id)
			VALUES ($1,$2,400,'interaction.callback_bridged',$3)`, []any{f.tenant, f.callback, f.agent}},
		{"wrap-up outbox insert", `INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id)
			VALUES ($1,$2,401,'interaction.callback_wrap_up',$3)`, []any{f.tenant, f.callback, f.agent}},
		{"completion outbox insert", `INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id)
			VALUES ($1,$2,402,'interaction.callback_completed',$3)`, []any{f.tenant, f.callback, f.agent}},
		{"generic voice pickup applied to callback outbox", `INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id)
			VALUES ($1,$2,403,'interaction.voice_bridged',$3)`, []any{f.tenant, f.callback, f.agent}},
		{"completion receipt insert", `INSERT INTO v2_routing.completion_receipts
			(tenant_id,interaction_id,agent_id,request_id,from_revision) VALUES ($1,$2,$3,$4,$5)`,
			[]any{f.tenant, f.callback, f.agent, f.owner.request, f.revision + 1}},
	} {
		f.denyRoleStatement(t, statement.name, statement.query, statement.args...)
	}
}

func (f callbackJoinFixture) denyRoleStatement(t *testing.T, name, query string, args ...any) {
	t.Helper()
	_, err := InTenant(f.ctx, f.store.db, f.tenant, func(tx *sql.Tx) (struct{}, error) {
		_, err := tx.ExecContext(f.ctx, query, args...)
		return struct{}{}, err
	})
	var denied *pgconn.PgError
	if !errors.As(err, &denied) || denied.Code != "42501" {
		t.Fatalf("actual v2_routing role was not denied direct %s: %v", name, err)
	}
}
