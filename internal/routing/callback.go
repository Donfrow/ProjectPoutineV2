package routing

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

const maxDormantCallbacks = 1000

// Eligibility follows the immutable conversion and binding generation rather
// than the original call row, which has a shorter retention period.
// Draining a private station pauses matching without removing queued work.
const callbackOfferLive = `EXISTS (SELECT FROM v2_voice.callback_requests q
	JOIN v2_voice.bindings b ON b.tenant_id=q.tenant_id AND b.generation=q.binding AND b.queue_id=q.queue_id
	JOIN v2_routing.interactions source ON source.tenant_id=q.tenant_id AND source.id=q.source_task
	  AND source.queue_id=q.queue_id AND source.state='callback_converted' AND source.external_id='voice:' || q.call_id::text
	WHERE q.tenant_id=i.tenant_id AND q.queue_id=i.queue_id AND q.callback_task=i.id AND q.source_task=i.callback_source_id
	  AND i.external_id='callback:' || q.id::text AND q.recipient_kind IN ('local_fixture','private_sip') AND q.inbound_ended_at IS NOT NULL
	  AND q.booking_cancelled_at IS NULL AND (q.booked_for IS NULL OR q.booking_admitted_at IS NOT NULL)
	  AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers
	  AND (q.recipient_kind='local_fixture' OR v2_voice.callback_service_recipient(q.tenant_id,q.binding,q.queue_id)))`

// AdmitDueBookings is the Router wake-up step under the tenant lock. The receipt
// survives process replacement, without moving the task or using Call Later.
func AdmitDueBookings(ctx context.Context, tx *sql.Tx, tenant string) (int64, error) {
	r, err := tx.ExecContext(ctx, `WITH due AS (
		SELECT q.id FROM v2_voice.callback_requests q
		JOIN v2_voice.bindings b ON b.tenant_id=q.tenant_id AND b.generation=q.binding AND b.queue_id=q.queue_id
		JOIN v2_routing.interactions i ON i.tenant_id=q.tenant_id AND i.id=q.callback_task AND i.queue_id=q.queue_id
		JOIN v2_routing.interactions s ON s.tenant_id=q.tenant_id AND s.id=q.source_task AND s.queue_id=q.queue_id
		WHERE q.tenant_id=$1 AND q.booked_for<=statement_timestamp()
		  AND q.booking_admitted_at IS NULL AND q.booking_cancelled_at IS NULL
		  AND q.recipient_kind IN ('local_fixture','private_sip') AND q.inbound_ended_at IS NOT NULL
		  AND b.enabled AND b.media_enabled AND b.browser_enabled AND b.local_callback_offers
		  AND i.state='callback_waiting' AND i.callback_source_id=q.source_task AND i.external_id='callback:'||q.id::text
		  AND s.state='callback_converted' AND s.external_id='voice:'||q.call_id::text
		ORDER BY q.booked_for,q.id LIMIT $2 FOR UPDATE OF q
	) UPDATE v2_voice.callback_requests q SET booking_admitted_at=clock_timestamp()
	FROM due WHERE q.tenant_id=$1 AND q.id=due.id AND q.booking_admitted_at IS NULL AND q.booking_cancelled_at IS NULL`, tenant, maxDormantCallbacks)
	if err != nil {
		return 0, err
	}
	return r.RowsAffected()
}

// CancelBooking records a terminal tombstone before due. Retain the original
// conversion and its rank for replay, but free dormant quota immediately.
func (s *Store) CancelBooking(ctx context.Context, tenant, queue, request string) (bool, error) {
	return s.cancelBooking(ctx, tenant, queue, request, nil)
}

// CancelBookingAt fences the Admin action against the displayed UTC instant.
// The original booking time is immutable, including after cancellation.
func (s *Store) CancelBookingAt(ctx context.Context, tenant, queue, request string, expected time.Time) (bool, error) {
	if expected.IsZero() || expected.Nanosecond()%1000 != 0 {
		return false, ErrConflict
	}
	return s.cancelBooking(ctx, tenant, queue, request, &expected)
}

func (s *Store) cancelBooking(ctx context.Context, tenant, queue, request string, expected *time.Time) (bool, error) {
	if !uuidPattern.MatchString(queue) || !uuidPattern.MatchString(request) {
		return false, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (bool, error) {
		var ok bool
		err := tx.QueryRowContext(ctx, `WITH cancelled AS (
			UPDATE v2_voice.callback_requests q SET booking_cancelled_at=statement_timestamp()
			WHERE q.tenant_id=$1 AND q.queue_id=$2 AND q.id=$3 AND q.booked_for>statement_timestamp()
			AND ($4::timestamptz IS NULL OR q.booked_for=$4)
			AND q.booking_admitted_at IS NULL AND q.booking_cancelled_at IS NULL
			AND EXISTS(SELECT FROM v2_routing.interactions i WHERE i.tenant_id=q.tenant_id AND i.id=q.callback_task
			 AND i.queue_id=q.queue_id AND i.state='callback_waiting' AND i.callback_source_id=q.source_task)
			RETURNING id)
			SELECT EXISTS(SELECT FROM cancelled) OR EXISTS(SELECT FROM v2_voice.callback_requests
			WHERE tenant_id=$1 AND queue_id=$2 AND id=$3 AND booking_cancelled_at IS NOT NULL
			AND ($4::timestamptz IS NULL OR booked_for=$4))`, tenant, queue, request, expected).Scan(&ok)
		if err == nil && !ok {
			err = ErrConflict
		}
		return ok, err
	})
}

const callbackOfferOwner = `EXISTS (SELECT FROM v2_routing.queue_members m
	JOIN v2_identity.users u ON u.tenant_id=m.tenant_id AND u.id=m.agent_id
	JOIN v2_routing.agent_state a ON a.tenant_id=m.tenant_id AND a.agent_id=m.agent_id
	WHERE m.tenant_id=i.tenant_id AND m.queue_id=i.queue_id AND m.agent_id=i.assigned_agent_id
	  AND u.active AND u.role='agent' AND a.available)`

func expireCallbackOffers(ctx context.Context, tx *sql.Tx, tenant string) error {
	_, err := tx.ExecContext(ctx, `WITH offers AS (
		SELECT i.id,i.assigned_agent_id,i.offer_expires_at,(`+callbackOfferLive+` AND `+callbackOfferOwner+`) AS eligible
		FROM v2_routing.interactions i WHERE i.tenant_id=$1 AND i.state='callback_offered'
	), requeued AS (
		UPDATE v2_routing.interactions i SET state='callback_waiting',assigned_agent_id=NULL,offer_expires_at=NULL,revision=i.revision+1
		FROM offers o WHERE i.tenant_id=$1 AND i.id=o.id AND (NOT o.eligible OR o.offer_expires_at<=clock_timestamp())
		RETURNING o.assigned_agent_id,o.eligible
	) UPDATE v2_routing.agent_state a SET available=false FROM requeued r
	WHERE a.tenant_id=$1 AND a.agent_id=r.assigned_agent_id AND r.eligible`, tenant)
	return err
}

// ConvertQueueCallback exchanges one held inbound queue task for a dormant
// callback under the caller's InTenant transaction. The callback owns the
// original enqueue timestamp and source ID, which together form its FIFO rank.
func ConvertQueueCallback(ctx context.Context, tx *sql.Tx, tenant, queue, call, request string) (source, callback Interaction, err error) {
	if !uuidPattern.MatchString(queue) || !uuidPattern.MatchString(call) || !uuidPattern.MatchString(request) {
		return Interaction{}, Interaction{}, ErrConflict
	}
	callbackExternalID := "callback:" + strings.ToLower(request)
	source, err = scanInteraction(tx.QueryRowContext(ctx, `SELECT `+interactionFields+`
		FROM v2_routing.interactions WHERE tenant_id=$1 AND queue_id=$2
		  AND external_id='voice:' || ($3::uuid)::text AND work_kind='standard'
		  AND voice_source_id IS NULL AND voice_deadline IS NOT NULL
		  AND state IN ('pending','callback_converted')`, tenant, queue, call))
	if errors.Is(err, sql.ErrNoRows) {
		return Interaction{}, Interaction{}, ErrConflict
	}
	if err != nil {
		return Interaction{}, Interaction{}, err
	}
	if source.State == "callback_converted" {
		callback, err = scanInteraction(tx.QueryRowContext(ctx, `SELECT `+interactionFields+`
			FROM v2_routing.interactions WHERE tenant_id=$1 AND queue_id=$2
			  AND external_id=$3 AND callback_source_id=$4 AND work_kind='callback'`,
			tenant, queue, callbackExternalID, source.ID))
		if errors.Is(err, sql.ErrNoRows) {
			err = ErrConflict
		}
		return source, callback, err
	}

	// Dormant requests have no matcher. Keep their capacity separate from live work.
	var dormant int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM (
		SELECT 1 FROM v2_routing.interactions i WHERE tenant_id=$1 AND state IN ('callback_waiting','callback_offered','callback_reserved')
		AND NOT EXISTS(SELECT FROM v2_voice.callback_requests q WHERE q.tenant_id=i.tenant_id AND q.callback_task=i.id AND q.booking_cancelled_at IS NOT NULL) LIMIT $2
	) AS waiting`, tenant, maxDormantCallbacks).Scan(&dormant); err != nil {
		return Interaction{}, Interaction{}, err
	}
	if dormant >= maxDormantCallbacks {
		return Interaction{}, Interaction{}, ErrConflict
	}

	callback, err = scanInteraction(tx.QueryRowContext(ctx, `WITH converted AS (
		UPDATE v2_routing.interactions i SET state='callback_converted',revision=revision+1
		WHERE i.tenant_id=$1 AND i.queue_id=$2 AND i.id=$3 AND i.revision=$4 AND i.state='pending'
		  AND EXISTS (SELECT FROM v2_voice.calls c
		    JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
		    JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
		    WHERE c.tenant_id=i.tenant_id AND c.id=$6 AND c.queue_id=i.queue_id AND c.visit=1
		      AND c.state='parked' AND c.deadline=i.voice_deadline AND c.deadline>clock_timestamp()
		      AND c.switched_end_at IS NULL AND c.interaction_id IS NULL AND o.retired_at IS NULL AND b.enabled)
		  AND NOT EXISTS (SELECT FROM v2_routing.interactions child
		    WHERE child.tenant_id=i.tenant_id AND (child.external_id=$5 OR child.callback_source_id=i.id))
		RETURNING i.tenant_id,i.queue_id,i.id,i.enqueued_at
	) INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject,state,enqueued_at,work_kind,callback_source_id)
	SELECT tenant_id,queue_id,$5,'Local queue callback','callback_waiting',enqueued_at,'callback',id FROM converted
	RETURNING `+interactionFields, tenant, queue, source.ID, source.Revision, callbackExternalID, call))
	if errors.Is(err, sql.ErrNoRows) {
		return Interaction{}, Interaction{}, ErrConflict
	}
	if err != nil {
		return Interaction{}, Interaction{}, err
	}
	source.State = "callback_converted"
	source.Revision++
	if err := appendEvent(ctx, tx, tenant, source, "interaction.callback_converted", nil); err != nil {
		return Interaction{}, Interaction{}, err
	}
	if err := appendEvent(ctx, tx, tenant, callback, "interaction.callback_queued", nil); err != nil {
		return Interaction{}, Interaction{}, err
	}
	return source, callback, nil
}
