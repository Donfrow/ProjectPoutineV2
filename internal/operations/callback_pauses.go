package operations

import (
	"context"
	"database/sql"
	"time"
)

type CallbackPause struct {
	PlatformFault bool      `json:"platformFault,omitempty"`
	InteractionID string    `json:"interactionId"`
	QueueID       string    `json:"queueId"`
	ReasonLabel   string    `json:"reasonLabel"`
	Note          string    `json:"note"`
	DeferredAt    time.Time `json:"deferredAt"`
	DueAt         time.Time `json:"dueAt"`
}

func (s *Store) CallbackPauses(ctx context.Context, tenant, user string) ([]CallbackPause, error) {
	return tenantTx(ctx, s.supervisorDB, tenant, true, func(tx *sql.Tx) ([]CallbackPause, error) {
		if _, err := tx.ExecContext(ctx, "SELECT set_config('app.current_supervisor',$1,true)", user); err != nil {
			return nil, err
		}
		return CallbackPauses(ctx, tx, tenant, user, true)
	})
}
func CallbackPauses(ctx context.Context, tx *sql.Tx, tenant, user string, supervisor bool) ([]CallbackPause, error) {
	// Supervisor RLS limits both tables to the current queue grants.
	filter := "i.state IN ('callback_reserved','callback_active','callback_wrap_up') AND i.assigned_agent_id=$2"
	args := []any{tenant, user}
	if supervisor {
		filter = "i.state='callback_deferred'"
		args = args[:1]
	}
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.queue_id,p.reason_label,coalesce(n.note,''),p.deferred_at,p.due_at,p.reason_kind='system' AND p.reason_label='Platform fault'
 FROM v2_routing.interactions i
 JOIN LATERAL (SELECT * FROM v2_routing.callback_pauses p WHERE p.tenant_id=i.tenant_id AND p.interaction_id=i.id AND p.queue_id=i.queue_id
 ORDER BY revision DESC LIMIT 1) p ON true
 LEFT JOIN LATERAL (SELECT note FROM v2_routing.callback_pauses n WHERE n.tenant_id=i.tenant_id AND n.interaction_id=i.id AND n.queue_id=i.queue_id AND note<>''
 ORDER BY revision DESC LIMIT 1) n ON true
 WHERE i.tenant_id=$1 AND i.work_kind='callback' AND `+filter+` ORDER BY p.due_at,i.id LIMIT 500`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []CallbackPause{}
	for rows.Next() {
		var p CallbackPause
		if err := rows.Scan(&p.InteractionID, &p.QueueID, &p.ReasonLabel, &p.Note, &p.DeferredAt, &p.DueAt, &p.PlatformFault); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
