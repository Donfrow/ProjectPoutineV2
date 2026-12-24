package history

import (
	"context"
	"database/sql"
	"time"
)

// DeferredCallback is the private part of a task.deferred notification.
// Routing envelopes and generic history never serialize this type.
type DeferredCallback struct {
	EventID       string    `json:"eventId"`
	InteractionID string    `json:"interactionId"`
	Revision      int64     `json:"revision"`
	OccurredAt    time.Time `json:"occurredAt"`
	Kind          string    `json:"kind"`
	ReasonKind    string    `json:"reasonKind"`
	ReasonID      string    `json:"reasonId,omitempty"`
	ReasonLabel   string    `json:"reasonLabel"`
	Note          string    `json:"note,omitempty"`
	Minutes       int       `json:"minutes"`
	Source        string    `json:"source"`
	PlatformFault bool      `json:"platformFault"`
}

type CallbackAccess interface {
	CanReadCallbackQueue(context.Context, string, string, string) (bool, error)
}

// ReadDeferredCallback dereferences a projected event only when the exact
// outbox identity, event type, task revision, timestamp and queue still match.
func ReadDeferredCallback(ctx context.Context, db *sql.DB, access CallbackAccess, tenant, user, id string) (DeferredCallback, error) {
	var zero, result DeferredCallback
	if !uuid.MatchString(tenant) || !uuid.MatchString(user) || !uuid.MatchString(id) || access == nil {
		return zero, sql.ErrNoRows
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if err = scope(ctx, tx, tenant); err != nil {
		return zero, err
	}
	var queue string
	err = tx.QueryRowContext(ctx, `SELECT d.event_id,d.interaction_id,d.revision,d.occurred_at,d.kind,d.reason_kind,
 coalesce(d.reason_id::text,''),d.reason_label,d.note,d.minutes,d.source,d.platform_fault,i.queue_id
 FROM v2_history.events h JOIN v2_routing.callback_deferred_events d
 USING (tenant_id,event_id,interaction_id,revision,occurred_at)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(d.tenant_id,d.interaction_id)
 JOIN v2_routing.callback_pauses p ON (p.tenant_id,p.interaction_id,p.revision,p.queue_id,p.deferred_at)
    =(d.tenant_id,d.interaction_id,d.revision,i.queue_id,d.occurred_at)
 WHERE h.tenant_id=$1 AND h.event_id=$2 AND h.kind=CASE WHEN d.platform_fault THEN
 'interaction.callback_platform_fault_deferred' ELSE 'interaction.callback_deferred' END`, tenant, id).Scan(
		&result.EventID, &result.InteractionID, &result.Revision, &result.OccurredAt, &result.Kind, &result.ReasonKind, &result.ReasonID,
		&result.ReasonLabel, &result.Note, &result.Minutes, &result.Source, &result.PlatformFault, &queue)
	if err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	allowed, err := access.CanReadCallbackQueue(ctx, tenant, user, queue)
	if err != nil {
		return zero, err
	}
	if !allowed {
		return zero, sql.ErrNoRows
	}
	return result, nil
}
