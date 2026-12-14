package routing

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"projectpoutinev2/internal/voicewire"
)

// The disposable coordinator binds both legs to the exact station claim.
type CallbackJoinScope struct {
	Station                  CallbackStationScope
	TokenDigest              [32]byte
	StationLeg, RecipientLeg string
}

type CallbackNativeFact struct {
	Sequence int64
	At       time.Time
}

type CallbackJoinProof struct {
	Scope CallbackJoinScope
	Park  CallbackNativeFact
}

type CallbackBridgeProof struct {
	Scope  CallbackJoinScope
	Bridge CallbackNativeFact
}

type CallbackTerminalProof struct {
	Scope    CallbackJoinScope
	Leg      string
	Terminal CallbackNativeFact
}

type CallbackJoinedAttempt struct {
	AttemptID                                  string
	Scope                                      CallbackJoinScope
	Park                                       CallbackNativeFact
	ClaimedAt                                  time.Time
	BridgeClaimedAt                            *time.Time
	Bridge, StationTerminal, RecipientTerminal *CallbackNativeFact
	FinalOutcome                               string
	FinalizedAt                                *time.Time
}

type callbackJoinedRow struct {
	CallbackJoinedAttempt
	deadline, now time.Time
}

func (scope CallbackJoinScope) valid(attempt string) bool {
	return voicewire.IsUUID(attempt) && scope.Station.valid() && scope.TokenDigest != ([32]byte{}) &&
		voicewire.IsUUID(scope.StationLeg) && voicewire.IsUUID(scope.RecipientLeg) &&
		scope.StationLeg != scope.RecipientLeg && scope.StationLeg != attempt && scope.RecipientLeg != attempt
}

func normalizeCallbackFact(fact CallbackNativeFact) (CallbackNativeFact, bool) {
	fact.At = fact.At.UTC().Truncate(time.Microsecond)
	return fact, fact.Sequence > 0 && !fact.At.IsZero()
}

func callbackFactMatches(a *CallbackNativeFact, b CallbackNativeFact) bool {
	return a != nil && a.Sequence == b.Sequence && a.At.Equal(b.At)
}

func callbackFactAfter(a, b CallbackNativeFact) bool {
	return a.Sequence > b.Sequence && !a.At.Before(b.At)
}

func callbackNullableTime(value sql.NullTime) *time.Time {
	if !value.Valid {
		return nil
	}
	at := value.Time.UTC()
	return &at
}

func callbackNullableFact(seq sql.NullInt64, at sql.NullTime) *CallbackNativeFact {
	if !seq.Valid || !at.Valid {
		return nil
	}
	return &CallbackNativeFact{Sequence: seq.Int64, At: at.Time.UTC()}
}

func readCallbackJoined(ctx context.Context, tx *sql.Tx, tenant, attempt string, scope CallbackJoinScope) (callbackJoinedRow, error) {
	var result callbackJoinedRow
	result.AttemptID, result.Scope = attempt, scope
	var optional [5]sql.NullTime
	var seq [3]sql.NullInt64
	err := tx.QueryRowContext(ctx, `SELECT j.park_seq,j.park_at,j.claimed_at,j.bridge_claimed_at,
		j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,j.recipient_terminal_seq,j.recipient_terminal_at,
		coalesce(j.final_outcome,''),j.finalized_at,c.deadline,clock_timestamp()
		FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		WHERE j.tenant_id=$1 AND j.attempt_id=$2 AND c.runtime_id=$3 AND c.adapter_boot=$4
		AND c.switch_core=$5 AND c.observation_id=$6 AND c.token_digest=$7 AND j.station_leg=$8 AND j.recipient_leg=$9
		FOR UPDATE OF j`, tenant, attempt, scope.Station.RuntimeID, scope.Station.AdapterBoot, scope.Station.SwitchCore,
		scope.Station.ObservationID, scope.TokenDigest[:], scope.StationLeg, scope.RecipientLeg).
		Scan(&result.Park.Sequence, &result.Park.At, &result.ClaimedAt, &optional[0], &seq[0], &optional[1],
			&seq[1], &optional[2], &seq[2], &optional[3], &result.FinalOutcome, &optional[4], &result.deadline, &result.now)
	if errors.Is(err, sql.ErrNoRows) {
		return callbackJoinedRow{}, ErrNotFound
	}
	result.Park.At, result.ClaimedAt = result.Park.At.UTC(), result.ClaimedAt.UTC()
	result.BridgeClaimedAt, result.FinalizedAt = callbackNullableTime(optional[0]), callbackNullableTime(optional[4])
	result.Bridge = callbackNullableFact(seq[0], optional[1])
	result.StationTerminal = callbackNullableFact(seq[1], optional[2])
	result.RecipientTerminal = callbackNullableFact(seq[2], optional[3])
	return result, err
}

func requireCurrentCallbackJoin(ctx context.Context, tx *sql.Tx, tenant, agent, attempt string, session [32]byte,
	scope CallbackJoinScope) (deadline, issued, now time.Time, err error) {
	if err = RequireAgentSession(ctx, tx, tenant, agent, session); err != nil {
		return
	}
	var owned bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.callback_reservations
		WHERE tenant_id=$1 AND attempt_id=$2 AND agent_id=$3 AND session_hash=$4)`, tenant, attempt, agent, session[:]).Scan(&owned)
	if err != nil {
		return
	}
	if !owned {
		return deadline, issued, now, ErrNotFound
	}
	err = tx.QueryRowContext(ctx, `SELECT c.deadline,c.issued_at,clock_timestamp()
		FROM v2_voice.callback_station_claims c
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_station_runtimes v ON v.tenant_id=c.tenant_id AND v.runtime_id=c.runtime_id
		JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation_id
		JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding AND b.queue_id=c.queue_id
		JOIN v2_voice.callback_requests q ON q.tenant_id=r.tenant_id AND q.callback_task=r.interaction_id
		  AND q.binding=r.binding AND q.queue_id=r.queue_id
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		JOIN v2_routing.queue_members m ON m.tenant_id=r.tenant_id AND m.queue_id=r.queue_id AND m.agent_id=r.agent_id
		JOIN v2_identity.users u ON u.tenant_id=r.tenant_id AND u.id=r.agent_id
		JOIN v2_routing.agent_state a ON a.tenant_id=r.tenant_id AND a.agent_id=r.agent_id
		WHERE c.tenant_id=$1 AND c.attempt_id=$2 AND c.runtime_id=$3 AND c.adapter_boot=$4 AND c.switch_core=$5
		  AND c.observation_id=$6 AND c.token_digest=$7 AND c.stop_reason IS NULL AND c.settled_at IS NULL
		  AND r.state='reserved' AND i.state='callback_reserved' AND i.assigned_agent_id=r.agent_id AND i.revision=r.offer_revision+1
		  AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers AND b.local_callback_reservations
		  AND u.active AND u.role='agent' AND a.available AND v.retired_at IS NULL AND v.drained_at IS NULL
		  AND o.opened_at IS NOT NULL AND o.retired_at IS NULL AND `+callbackOfferLive+`
		FOR SHARE OF b,m,u,a,v,o`, tenant, attempt, scope.Station.RuntimeID, scope.Station.AdapterBoot,
		scope.Station.SwitchCore, scope.Station.ObservationID, scope.TokenDigest[:]).Scan(&deadline, &issued, &now)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !now.Before(deadline)) {
		err = ErrConflict
	}
	return
}

func (s *Store) BeginCallbackJoin(ctx context.Context, tenant, agent, attempt string, session [32]byte,
	proof CallbackJoinProof) (CallbackJoinedAttempt, error) {
	park, valid := normalizeCallbackFact(proof.Park)
	if !valid || !proof.Scope.valid(attempt) || !voicewire.IsUUID(agent) {
		return CallbackJoinedAttempt{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackJoinedAttempt, error) {
		deadline, issued, now, err := requireCurrentCallbackJoin(ctx, tx, tenant, agent, attempt, session, proof.Scope)
		if err != nil {
			return CallbackJoinedAttempt{}, err
		}
		if park.At.Before(issued) || park.At.After(now) || !park.At.Before(deadline) {
			return CallbackJoinedAttempt{}, ErrConflict
		}
		scope := proof.Scope
		var claimed time.Time
		err = tx.QueryRowContext(ctx, `WITH instant AS MATERIALIZED (SELECT clock_timestamp() AS at)
			INSERT INTO v2_voice.callback_joined_attempts (tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at)
			SELECT $1,$2,$3,$4,$5,$6,instant.at FROM instant WHERE instant.at<$7
			AND v2_identity.lock_agent_session($1,$9,$10)
			AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts j
			  JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
			  WHERE j.tenant_id=$1 AND c.switch_core=$8 AND (j.station_leg IN ($3,$4) OR j.recipient_leg IN ($3,$4)))
			AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c
			  WHERE c.tenant_id=$1 AND c.switch_core=$8 AND c.station_leg IN ($3,$4))
			ON CONFLICT DO NOTHING RETURNING claimed_at`, tenant, attempt, scope.StationLeg, scope.RecipientLeg,
			park.Sequence, park.At, deadline, scope.Station.SwitchCore, agent, session[:]).Scan(&claimed)
		if errors.Is(err, sql.ErrNoRows) {
			return CallbackJoinedAttempt{}, ErrConflict
		}
		return CallbackJoinedAttempt{AttemptID: attempt, Scope: scope, Park: park, ClaimedAt: claimed.UTC()}, err
	})
}

func (s *Store) AuthorizeCallbackBridge(ctx context.Context, tenant, agent, attempt string, session [32]byte,
	scope CallbackJoinScope) (CallbackJoinedAttempt, error) {
	if !scope.valid(attempt) || !voicewire.IsUUID(agent) {
		return CallbackJoinedAttempt{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackJoinedAttempt, error) {
		deadline, _, _, err := requireCurrentCallbackJoin(ctx, tx, tenant, agent, attempt, session, scope)
		if err != nil {
			return CallbackJoinedAttempt{}, err
		}
		joined, err := readCallbackJoined(ctx, tx, tenant, attempt, scope)
		if err != nil {
			return CallbackJoinedAttempt{}, err
		}
		var claimed time.Time
		err = tx.QueryRowContext(ctx, `WITH instant AS MATERIALIZED (SELECT clock_timestamp() AS at)
			UPDATE v2_voice.callback_joined_attempts j SET bridge_claimed_at=instant.at FROM instant
			WHERE j.tenant_id=$1 AND j.attempt_id=$2 AND j.bridge_claimed_at IS NULL AND j.finalized_at IS NULL
			  AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND instant.at<$3
			  AND v2_identity.lock_agent_session($1,$4,$5)
			RETURNING bridge_claimed_at`, tenant, attempt, deadline, agent, session[:]).Scan(&claimed)
		if errors.Is(err, sql.ErrNoRows) {
			return CallbackJoinedAttempt{}, ErrConflict
		}
		instant := claimed.UTC()
		joined.BridgeClaimedAt = &instant
		return joined.CallbackJoinedAttempt, err
	})
}

func (s *Store) RecordCallbackBridge(ctx context.Context, tenant, attempt string, proof CallbackBridgeProof) (CallbackJoinedAttempt, error) {
	bridge, valid := normalizeCallbackFact(proof.Bridge)
	if !valid || !proof.Scope.valid(attempt) {
		return CallbackJoinedAttempt{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackJoinedAttempt, error) {
		joined, err := readCallbackJoined(ctx, tx, tenant, attempt, proof.Scope)
		if err != nil {
			return CallbackJoinedAttempt{}, err
		}
		if callbackFactMatches(joined.Bridge, bridge) {
			return joined.CallbackJoinedAttempt, nil
		}
		if joined.Bridge != nil || joined.FinalizedAt != nil || joined.BridgeClaimedAt == nil ||
			bridge.At.Before(*joined.BridgeClaimedAt) || !bridge.At.Before(joined.deadline) || bridge.At.After(joined.now) ||
			!callbackFactAfter(bridge, joined.Park) ||
			(joined.StationTerminal != nil && !callbackFactAfter(*joined.StationTerminal, bridge)) ||
			(joined.RecipientTerminal != nil && !callbackFactAfter(*joined.RecipientTerminal, bridge)) {
			return CallbackJoinedAttempt{}, ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v2_voice.callback_joined_attempts SET bridge_seq=$3,bridge_at=$4
			WHERE tenant_id=$1 AND attempt_id=$2`, tenant, attempt, bridge.Sequence, bridge.At); err != nil {
			return CallbackJoinedAttempt{}, err
		}
		item, err := advanceCallbackJoinedWork(ctx, tx, tenant, attempt, "callback_reserved", "callback_active", "reserved", 1)
		if err != nil {
			return CallbackJoinedAttempt{}, err
		}
		if _, err := updateCallbackJoinedReservation(ctx, tx, tenant, attempt, "reserved", "connected"); err != nil {
			return CallbackJoinedAttempt{}, err
		}
		if err := appendCallbackJoinedEvent(ctx, tx, tenant, attempt, item, "interaction.callback_bridged", bridge.At); err != nil {
			return CallbackJoinedAttempt{}, err
		}
		joined.Bridge = &bridge
		return joined.CallbackJoinedAttempt, nil
	})
}

func (s *Store) RecordCallbackTerminal(ctx context.Context, tenant, attempt string, proof CallbackTerminalProof) (CallbackJoinedAttempt, error) {
	terminal, valid := normalizeCallbackFact(proof.Terminal)
	if !valid || !proof.Scope.valid(attempt) || (proof.Leg != proof.Scope.StationLeg && proof.Leg != proof.Scope.RecipientLeg) {
		return CallbackJoinedAttempt{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackJoinedAttempt, error) {
		joined, err := readCallbackJoined(ctx, tx, tenant, attempt, proof.Scope)
		if err != nil {
			return CallbackJoinedAttempt{}, err
		}
		station := proof.Leg == proof.Scope.StationLeg
		receipt, other := &joined.RecipientTerminal, joined.StationTerminal
		if station {
			receipt, other = &joined.StationTerminal, joined.RecipientTerminal
		}
		if callbackFactMatches(*receipt, terminal) {
			return joined.CallbackJoinedAttempt, nil
		}
		if *receipt != nil || joined.FinalizedAt != nil || terminal.At.Before(joined.ClaimedAt) || terminal.At.After(joined.now) ||
			!callbackFactAfter(terminal, joined.Park) || (other != nil && terminal.Sequence == other.Sequence) ||
			(joined.Bridge != nil && !callbackFactAfter(terminal, *joined.Bridge)) {
			return CallbackJoinedAttempt{}, ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `UPDATE v2_voice.callback_joined_attempts SET
			station_terminal_seq=CASE WHEN $3 THEN $4 ELSE station_terminal_seq END,
			station_terminal_at=CASE WHEN $3 THEN $5 ELSE station_terminal_at END,
			recipient_terminal_seq=CASE WHEN $3 THEN recipient_terminal_seq ELSE $4 END,
			recipient_terminal_at=CASE WHEN $3 THEN recipient_terminal_at ELSE $5 END
			WHERE tenant_id=$1 AND attempt_id=$2`, tenant, attempt, station, terminal.Sequence, terminal.At); err != nil {
			return CallbackJoinedAttempt{}, err
		}
		*receipt = &terminal
		return joined.CallbackJoinedAttempt, nil
	})
}

// FinalizeCallbackJoin requires a trusted final bridge outcome, even with both
// native terminals present. A missing receipt never implies no media bridge.
func (s *Store) FinalizeCallbackJoin(ctx context.Context, tenant, attempt string, scope CallbackJoinScope, bridged bool) (CallbackJoinedAttempt, error) {
	if !scope.valid(attempt) {
		return CallbackJoinedAttempt{}, ErrConflict
	}
	outcome := "no-bridge"
	if bridged {
		outcome = "bridged"
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackJoinedAttempt, error) {
		joined, err := readCallbackJoined(ctx, tx, tenant, attempt, scope)
		if err != nil {
			return CallbackJoinedAttempt{}, err
		}
		if joined.FinalOutcome == outcome {
			return joined.CallbackJoinedAttempt, nil
		}
		if joined.FinalizedAt != nil || joined.StationTerminal == nil || joined.RecipientTerminal == nil || bridged != (joined.Bridge != nil) {
			return CallbackJoinedAttempt{}, ErrConflict
		}
		if !bridged {
			if err := expireCallbackReservations(ctx, tx, tenant); err != nil {
				return CallbackJoinedAttempt{}, err
			}
		}
		result, err := tx.ExecContext(ctx, `UPDATE v2_voice.callback_station_claims
			SET settled_at=clock_timestamp(),settlement_kind='station-terminal',station_leg=$3,evidence_at=$4
			WHERE tenant_id=$1 AND attempt_id=$2 AND settled_at IS NULL`, tenant, attempt, scope.StationLeg, joined.StationTerminal.At)
		if err := requireCallbackJoinedRow(result, err); err != nil {
			return CallbackJoinedAttempt{}, err
		}
		if err := settleCallbackJoinedWork(ctx, tx, tenant, attempt, joined, bridged); err != nil {
			return CallbackJoinedAttempt{}, err
		}
		var finalized time.Time
		err = tx.QueryRowContext(ctx, `UPDATE v2_voice.callback_joined_attempts SET final_outcome=$3,finalized_at=clock_timestamp()
			WHERE tenant_id=$1 AND attempt_id=$2 RETURNING finalized_at`, tenant, attempt, outcome).Scan(&finalized)
		instant := finalized.UTC()
		joined.FinalOutcome, joined.FinalizedAt = outcome, &instant
		return joined.CallbackJoinedAttempt, err
	})
}

func settleCallbackJoinedWork(ctx context.Context, tx *sql.Tx, tenant, attempt string, joined callbackJoinedRow, bridged bool) error {
	if !bridged {
		return releaseCallbackStationClaim(ctx, tx, tenant, attempt)
	}
	item, err := advanceCallbackJoinedWork(ctx, tx, tenant, attempt, "callback_active", "callback_wrap_up", "connected", 2)
	if err != nil {
		return err
	}
	at := joined.StationTerminal.At
	if joined.RecipientTerminal.At.After(at) {
		at = joined.RecipientTerminal.At
	}
	return appendCallbackJoinedEvent(ctx, tx, tenant, attempt, item, "interaction.callback_wrap_up", at)
}

func advanceCallbackJoinedWork(ctx context.Context, tx *sql.Tx, tenant, attempt, from, to, reservation string, revisionOffset int) (Interaction, error) {
	item, err := scanInteraction(tx.QueryRowContext(ctx, `UPDATE v2_routing.interactions i SET state=$4,revision=i.revision+1
		WHERE i.tenant_id=$1 AND i.work_kind='callback' AND i.state=$3 AND EXISTS (
			SELECT FROM v2_voice.callback_reservations r WHERE r.tenant_id=i.tenant_id AND r.attempt_id=$2
			  AND r.interaction_id=i.id AND r.queue_id=i.queue_id AND r.agent_id=i.assigned_agent_id
			  AND r.state=$5 AND i.revision=r.offer_revision+$6)
		RETURNING `+interactionFields, tenant, attempt, from, to, reservation, revisionOffset))
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrConflict
	}
	return item, err
}

func updateCallbackJoinedReservation(ctx context.Context, tx *sql.Tx, tenant, attempt, from, to string) (string, error) {
	var agent string
	err := tx.QueryRowContext(ctx, `UPDATE v2_voice.callback_reservations SET state=$4
		WHERE tenant_id=$1 AND attempt_id=$2 AND state=$3 RETURNING agent_id`, tenant, attempt, from, to).Scan(&agent)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrConflict
	}
	return agent, err
}

func appendCallbackJoinedEvent(ctx context.Context, tx *sql.Tx, tenant, attempt string, item Interaction, kind string, at time.Time) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO v2_routing.outbox (tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
		SELECT tenant_id,interaction_id,$4,$5,agent_id,COALESCE($6::timestamptz,clock_timestamp()) FROM v2_voice.callback_reservations
		WHERE tenant_id=$1 AND attempt_id=$2 AND interaction_id=$3`, tenant, attempt, item.ID, item.Revision, kind, nullableCallbackEventTime(at))
	return requireCallbackJoinedRow(result, err)
}

func nullableCallbackEventTime(at time.Time) any {
	if at.IsZero() {
		return nil
	}
	return at
}

func requireCallbackJoinedRow(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrConflict
	}
	return err
}

type CallbackJoinedWork struct {
	AttemptID    string
	Work         Interaction
	Dispositions []Disposition
}

func (s *Store) CallbackJoinedStatus(ctx context.Context, tenant, agent, attempt string, session [32]byte) (CallbackJoinedWork, error) {
	if !voicewire.IsUUID(agent) || !voicewire.IsUUID(attempt) {
		return CallbackJoinedWork{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackJoinedWork, error) {
		if err := RequireAgentSession(ctx, tx, tenant, agent, session); err != nil {
			return CallbackJoinedWork{}, err
		}
		return readCallbackJoinedWork(ctx, tx, tenant, agent, attempt, session)
	})
}

func readCallbackJoinedWork(ctx context.Context, tx *sql.Tx, tenant, agent, attempt string, session [32]byte) (CallbackJoinedWork, error) {
	result := CallbackJoinedWork{AttemptID: attempt}
	work, err := scanInteraction(tx.QueryRowContext(ctx, `SELECT `+interactionFields+` FROM v2_routing.interactions i
		WHERE i.tenant_id=$1 AND i.assigned_agent_id=$2 AND i.work_kind='callback' AND EXISTS (
			SELECT FROM v2_voice.callback_reservations r JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
			WHERE r.tenant_id=i.tenant_id AND r.interaction_id=i.id AND r.attempt_id=$3 AND r.session_hash=$4
			  AND r.agent_id=i.assigned_agent_id AND r.queue_id=i.queue_id AND j.bridge_seq IS NOT NULL AND
			  ((r.state='connected' AND i.state='callback_active' AND i.revision=r.offer_revision+2) OR
			   (r.state='connected' AND i.state='callback_wrap_up' AND i.revision=r.offer_revision+3 AND j.final_outcome='bridged') OR
			   (r.state='completed' AND i.state='callback_completed' AND i.revision=r.offer_revision+4 AND j.final_outcome='bridged')))`,
		tenant, agent, attempt, session[:]))
	if errors.Is(err, sql.ErrNoRows) {
		return CallbackJoinedWork{}, ErrNotFound
	}
	if err != nil {
		return CallbackJoinedWork{}, err
	}
	result.Work = work
	if work.State == "callback_wrap_up" {
		result.Dispositions, err = dispositionOptions(ctx, tx, tenant, work.QueueID)
	}
	return result, err
}

func (s *Store) CompleteCallbackJoin(ctx context.Context, tenant, agent, attempt, interaction string, revision int64,
	session [32]byte, requestID, dispositionID string) (CallbackJoinedWork, error) {
	if !voicewire.IsUUID(agent) || !voicewire.IsUUID(attempt) || !voicewire.IsUUID(interaction) {
		return CallbackJoinedWork{}, ErrNotFound
	}
	if !voicewire.IsUUID(requestID) || revision < 1 {
		return CallbackJoinedWork{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackJoinedWork, error) {
		if err := RequireAgentSession(ctx, tx, tenant, agent, session); err != nil {
			return CallbackJoinedWork{}, err
		}
		current, err := readCallbackJoinedWork(ctx, tx, tenant, agent, attempt, session)
		if err != nil {
			return CallbackJoinedWork{}, err
		}
		if current.Work.ID != interaction {
			return CallbackJoinedWork{}, ErrNotFound
		}
		completion := keyedCompletion{requestID: requestID, dispositionID: dispositionID}
		replayed, err := completionReplayed(ctx, tx, tenant, agent, interaction, revision, completion)
		if err != nil {
			return CallbackJoinedWork{}, err
		}
		if replayed && current.Work.State == "callback_completed" {
			return current, nil
		}
		if replayed || current.Work.State != "callback_wrap_up" || current.Work.Revision != revision {
			return CallbackJoinedWork{}, ErrConflict
		}
		work, err := advanceCallbackJoinedWork(ctx, tx, tenant, attempt, "callback_wrap_up", "callback_completed", "connected", 3)
		if err != nil {
			return CallbackJoinedWork{}, err
		}
		if err := recordCompletion(ctx, tx, tenant, agent, work, revision, completion); err != nil {
			return CallbackJoinedWork{}, err
		}
		if _, err := updateCallbackJoinedReservation(ctx, tx, tenant, attempt, "connected", "completed"); err != nil {
			return CallbackJoinedWork{}, err
		}
		result, err := tx.ExecContext(ctx, `UPDATE v2_routing.agent_state SET idle_since=clock_timestamp()
			WHERE tenant_id=$1 AND agent_id=$2`, tenant, agent)
		if err := requireCallbackJoinedRow(result, err); err != nil {
			return CallbackJoinedWork{}, err
		}
		if err := appendCallbackJoinedEvent(ctx, tx, tenant, attempt, work, "interaction.callback_completed", time.Time{}); err != nil {
			return CallbackJoinedWork{}, err
		}
		return CallbackJoinedWork{AttemptID: attempt, Work: work}, nil
	})
}
