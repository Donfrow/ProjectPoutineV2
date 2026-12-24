package routing

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type CallbackReservation struct {
	AttemptID     string    `json:"attemptId"`
	InteractionID string    `json:"interactionId"`
	Deadline      time.Time `json:"deadline"`
	State         string    `json:"state"`
}

const reservationFields = `attempt_id,interaction_id,deadline,state`

// The caller also uses callbackOfferLive to verify the original request and binding.
const callbackReservationEnabled = `EXISTS (SELECT FROM v2_voice.bindings b
	WHERE b.tenant_id=q.tenant_id AND b.generation=q.binding AND b.queue_id=q.queue_id AND b.local_callback_reservations)`

// RequireAgentSession orders the routing decision and logout on the exact session row.
func RequireAgentSession(ctx context.Context, tx *sql.Tx, tenant, agent string, session [32]byte) error {
	var active bool
	if err := tx.QueryRowContext(ctx, `SELECT v2_identity.lock_agent_session($1,$2,$3)`, tenant, agent, session[:]).Scan(&active); err != nil {
		return err
	}
	if !active {
		return ErrNotFound
	}
	return nil
}

func scanCallbackReservation(row scanner, extra ...any) (CallbackReservation, error) {
	var result CallbackReservation
	fields := []any{&result.AttemptID, &result.InteractionID, &result.Deadline, &result.State}
	err := row.Scan(append(fields, extra...)...)
	result.Deadline = result.Deadline.UTC()
	return result, err
}

func expireCallbackReservations(ctx context.Context, tx *sql.Tx, tenant string) error {
	_, err := tx.ExecContext(ctx, `WITH checked AS (
		SELECT r.attempt_id,s.attempt_id IS NOT NULL AS station_held,
		  CASE WHEN NOT (`+callbackOfferLive+` AND `+callbackOfferOwner+` AND `+callbackReservationEnabled+`) THEN 'withdrawn'
		       WHEN r.deadline<=clock_timestamp() THEN 'expired'
		       WHEN s.attempt_id IS NOT NULL AND s.stop_reason IS NULL THEN
		         CASE WHEN NOT v2_identity.lock_agent_session(r.tenant_id,r.agent_id,r.session_hash) THEN 'session-ended' END
		  END AS stop_reason
		FROM v2_voice.callback_reservations r
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		JOIN v2_voice.callback_requests q ON q.tenant_id=r.tenant_id AND q.callback_task=r.interaction_id
		  AND q.binding=r.binding AND q.queue_id=r.queue_id
		LEFT JOIN v2_voice.callback_station_claims s ON s.tenant_id=r.tenant_id AND s.attempt_id=r.attempt_id AND s.settled_at IS NULL
		WHERE r.tenant_id=$1 AND r.state='reserved'
	), stopping AS (
		UPDATE v2_voice.callback_station_claims s SET stop_reason=c.stop_reason FROM checked c
		WHERE s.tenant_id=$1 AND s.attempt_id=c.attempt_id AND s.settled_at IS NULL AND s.stop_reason IS NULL
		  AND c.station_held AND c.stop_reason IS NOT NULL
	), ended AS (
		UPDATE v2_voice.callback_reservations r SET state=c.stop_reason
		FROM checked c WHERE r.tenant_id=$1 AND r.attempt_id=c.attempt_id AND NOT c.station_held AND c.stop_reason IS NOT NULL
		RETURNING r.interaction_id,r.agent_id,r.offer_revision,r.state
	), requeued AS (
		UPDATE v2_routing.interactions i SET state='callback_waiting',assigned_agent_id=NULL,revision=i.revision+1
		FROM ended e WHERE i.tenant_id=$1 AND i.id=e.interaction_id AND i.assigned_agent_id=e.agent_id
		  AND i.state='callback_reserved' AND i.revision=e.offer_revision+1
		RETURNING e.agent_id,e.state
	) UPDATE v2_routing.agent_state a SET available=false FROM requeued r
	WHERE a.tenant_id=$1 AND a.agent_id=r.agent_id AND r.state='expired'`, tenant)
	return err
}

// The privileged settlement transaction has just recorded the exact receipt.
func releaseCallbackStationClaim(ctx context.Context, tx *sql.Tx, tenant, attempt string) error {
	var released bool
	err := tx.QueryRowContext(ctx, `WITH exact AS (
		SELECT r.interaction_id,r.agent_id,r.offer_revision,COALESCE(s.stop_reason,'cancelled') AS reason
		FROM v2_voice.callback_station_claims s JOIN v2_voice.callback_reservations r
		  ON r.tenant_id=s.tenant_id AND r.attempt_id=s.attempt_id
		WHERE s.tenant_id=$1 AND s.attempt_id=$2 AND s.settled_at IS NOT NULL AND r.state='reserved'
	), requeued AS (
		UPDATE v2_routing.interactions i SET state='callback_waiting',assigned_agent_id=NULL,revision=i.revision+1
		FROM exact e WHERE i.tenant_id=$1 AND i.id=e.interaction_id AND i.assigned_agent_id=e.agent_id
		  AND i.state='callback_reserved' AND i.revision=e.offer_revision+1
		RETURNING e.agent_id,e.reason
	), ended AS (
		UPDATE v2_voice.callback_reservations r SET state=CASE q.reason WHEN 'session-ended' THEN 'withdrawn' ELSE q.reason END
		FROM requeued q WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND r.state='reserved'
		RETURNING q.agent_id,q.reason
	), unavailable AS (
		UPDATE v2_routing.agent_state a SET available=false FROM ended e
		WHERE a.tenant_id=$1 AND a.agent_id=e.agent_id AND e.reason IN ('expired','cancelled','session-ended')
	) SELECT EXISTS (SELECT FROM ended)`, tenant, attempt).Scan(&released)
	if err == nil && !released {
		return ErrConflict
	}
	return err
}

func (s *Store) ReserveCallback(ctx context.Context, tenant, agent, interaction, request string, revision int64, session [32]byte) (CallbackReservation, error) {
	if !uuidPattern.MatchString(agent) || !uuidPattern.MatchString(interaction) || !uuidPattern.MatchString(request) || revision < 1 {
		return CallbackReservation{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackReservation, error) {
		if err := RequireAgentSession(ctx, tx, tenant, agent, session); err != nil {
			return CallbackReservation{}, err
		}
		if err := expireCallbackReservations(ctx, tx, tenant); err != nil {
			return CallbackReservation{}, err
		}
		var sameSession bool
		var offeredRevision int64
		receipt, err := scanCallbackReservation(tx.QueryRowContext(ctx, `SELECT `+reservationFields+`,session_hash=$4,offer_revision
			FROM v2_voice.callback_reservations WHERE tenant_id=$1 AND agent_id=$2 AND request_id=$3`,
			tenant, agent, request, session[:]), &sameSession, &offeredRevision)
		if err == nil {
			if !sameSession {
				return CallbackReservation{}, ErrNotFound
			}
			if receipt.InteractionID != strings.ToLower(interaction) || offeredRevision != revision {
				return CallbackReservation{}, ErrConflict
			}
			return receipt, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return CallbackReservation{}, err
		}
		receipt, err = scanCallbackReservation(tx.QueryRowContext(ctx, `WITH offer AS (
			SELECT i.id,i.offer_expires_at,q.binding,q.queue_id
			FROM v2_routing.interactions i JOIN v2_voice.callback_requests q ON q.tenant_id=i.tenant_id AND q.callback_task=i.id
			WHERE i.tenant_id=$1 AND i.id=$2 AND i.assigned_agent_id=$3 AND i.revision=$4 AND i.state='callback_offered'
			  AND `+callbackOfferLive+` AND `+callbackOfferOwner+` AND `+callbackReservationEnabled+`
		), reserved AS (
			UPDATE v2_routing.interactions i SET state='callback_reserved',offer_expires_at=NULL,revision=i.revision+1
			FROM offer o WHERE i.tenant_id=$1 AND i.id=o.id AND o.offer_expires_at>clock_timestamp()
			RETURNING i.id,o.binding,o.queue_id,o.offer_expires_at
		) INSERT INTO v2_voice.callback_reservations (tenant_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline)
		SELECT $1,id,binding,queue_id,$3,$4,$5,$6,offer_expires_at FROM reserved WHERE offer_expires_at>clock_timestamp()
		RETURNING `+reservationFields, tenant, interaction, agent, revision, request, session[:]))
		var denied *pgconn.PgError
		if errors.Is(err, sql.ErrNoRows) || (errors.As(err, &denied) && denied.Code == "23514" && denied.ConstraintName == "callback_service_unavailable") {
			return CallbackReservation{}, ErrConflict
		}
		return receipt, err
	})
}

func (s *Store) CallbackReservation(ctx context.Context, tenant, agent string, session [32]byte) (*CallbackReservation, error) {
	if !uuidPattern.MatchString(agent) {
		return nil, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (*CallbackReservation, error) {
		if err := RequireAgentSession(ctx, tx, tenant, agent, session); err != nil {
			return nil, err
		}
		if err := expireCallbackReservations(ctx, tx, tenant); err != nil {
			return nil, err
		}
		result, err := scanCallbackReservation(tx.QueryRowContext(ctx, `SELECT `+reservationFields+`
			FROM v2_voice.callback_reservations r WHERE tenant_id=$1 AND agent_id=$2 AND session_hash=$3
			  AND state='reserved' AND deadline>clock_timestamp()
			  AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims s WHERE s.tenant_id=r.tenant_id
			    AND s.attempt_id=r.attempt_id AND s.settled_at IS NULL AND s.stop_reason IS NOT NULL)`, tenant, agent, session[:]))
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return &result, err
	})
}

func (s *Store) CancelCallback(ctx context.Context, tenant, agent, attempt string, session [32]byte) (CallbackReservation, error) {
	if !uuidPattern.MatchString(agent) || !uuidPattern.MatchString(attempt) {
		return CallbackReservation{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (CallbackReservation, error) {
		if err := RequireAgentSession(ctx, tx, tenant, agent, session); err != nil {
			return CallbackReservation{}, err
		}
		if err := expireCallbackReservations(ctx, tx, tenant); err != nil {
			return CallbackReservation{}, err
		}
		result, err := scanCallbackReservation(tx.QueryRowContext(ctx, `SELECT `+reservationFields+`
			FROM v2_voice.callback_reservations WHERE tenant_id=$1 AND agent_id=$2 AND attempt_id=$3 AND session_hash=$4`,
			tenant, agent, attempt, session[:]))
		if errors.Is(err, sql.ErrNoRows) {
			return CallbackReservation{}, ErrNotFound
		}
		if err != nil || result.State != "reserved" {
			return result, err
		}
		// A possible native claim keeps the assignment occupied until exact settlement.
		var stationHeld bool
		err = tx.QueryRowContext(ctx, `WITH stopped AS (
			UPDATE v2_voice.callback_station_claims SET stop_reason='cancelled'
			WHERE tenant_id=$1 AND attempt_id=$2 AND settled_at IS NULL AND stop_reason IS NULL
		) SELECT EXISTS (SELECT FROM v2_voice.callback_station_claims
			WHERE tenant_id=$1 AND attempt_id=$2 AND settled_at IS NULL)`, tenant, attempt).Scan(&stationHeld)
		if err != nil || stationHeld {
			return result, err
		}
		var state string
		err = tx.QueryRowContext(ctx, `WITH released AS (
			UPDATE v2_voice.callback_reservations SET state=CASE WHEN deadline<=clock_timestamp() THEN 'expired' ELSE 'cancelled' END
			WHERE tenant_id=$1 AND attempt_id=$2 AND state='reserved' RETURNING interaction_id,agent_id,offer_revision,state
		), requeued AS (
			UPDATE v2_routing.interactions i SET state='callback_waiting',assigned_agent_id=NULL,revision=i.revision+1
			FROM released r WHERE i.tenant_id=$1 AND i.id=r.interaction_id AND i.assigned_agent_id=r.agent_id
			  AND i.state='callback_reserved' AND i.revision=r.offer_revision+1 RETURNING r.agent_id,r.state
		) UPDATE v2_routing.agent_state a SET available=false FROM requeued r
		WHERE a.tenant_id=$1 AND a.agent_id=r.agent_id RETURNING r.state`, tenant, attempt).Scan(&state)
		if errors.Is(err, sql.ErrNoRows) {
			return CallbackReservation{}, ErrConflict
		}
		result.State = state
		return result, err
	})
}
