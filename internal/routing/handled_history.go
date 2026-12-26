package routing

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

const handledPageSize = 50

var ErrHistoryFilter = errors.New("invalid handled work filter")

type HistoryFilter struct {
	From, To                                    time.Time
	Queue, Channel, Disposition, TaskID, Cursor string
}

type HandledLeg struct {
	TaskID      string     `json:"taskId"`
	Queue       string     `json:"queue"`
	Kind        string     `json:"kind"`
	Channel     string     `json:"channel"`
	State       string     `json:"state"`
	EnqueuedAt  time.Time  `json:"enqueuedAt"`
	AcceptedAt  time.Time  `json:"acceptedAt"`
	WrapAt      *time.Time `json:"wrapAt,omitempty"`
	EndedAt     *time.Time `json:"endedAt,omitempty"`
	Receipt     bool       `json:"receipt"`
	Disposition *string    `json:"disposition,omitempty"`
	revision    int64
}

type HandledPage struct {
	AsOf       time.Time    `json:"asOf"`
	Rows       []HandledLeg `json:"rows"`
	NextCursor string       `json:"nextCursor,omitempty"`
}

// HRP-5. The cursor is only a position. Authorization, handled membership
// and all filters are reapplied, including on exact task searches.
func historyCursor(leg HandledLeg) string {
	key := leg.AcceptedAt.UTC().Format(time.RFC3339Nano) + "/" + leg.TaskID + "/" + strconv.FormatInt(leg.revision, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(key))
}

func (f HistoryFilter) validate() (HandledLeg, error) {
	var after HandledLeg
	// The gateway validates 31 civil days. Allow a time change at this UTC boundary.
	if f.From.IsZero() || !f.To.After(f.From) || f.To.Sub(f.From) > 32*24*time.Hour ||
		f.TaskID != "" && !uuidPattern.MatchString(f.TaskID) ||
		f.Queue != "" && !validText(f.Queue, 100) || f.Disposition != "" && !validText(f.Disposition, 100) || len(f.Cursor) > 160 {
		return after, ErrHistoryFilter
	}
	switch f.Channel {
	case "", "sms", "chat", "email", "whatsapp", "customapi", "voice", "voicemail", "callback", "synthetic":
	default:
		return after, ErrHistoryFilter
	}
	if f.Cursor == "" {
		return after, nil
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(f.Cursor)
	parts := strings.Split(string(raw), "/")
	if err != nil || len(parts) != 3 || !uuidPattern.MatchString(parts[1]) {
		return after, ErrHistoryFilter
	}
	after.TaskID = parts[1]
	after.AcceptedAt, err = time.Parse(time.RFC3339Nano, parts[0])
	if err != nil || after.AcceptedAt.Before(f.From) || !after.AcceptedAt.Before(f.To) || after.AcceptedAt.Nanosecond()%1000 != 0 {
		return after, ErrHistoryFilter
	}
	after.revision, err = strconv.ParseInt(parts[2], 10, 64)
	if err != nil || after.revision < 1 || historyCursor(after) != f.Cursor {
		return after, ErrHistoryFilter
	}
	return after, nil
}

// REP-2. Match the signed-in session. An agent can check past work while
// unavailable, independent of the current presence lease.
func (s *Store) HandledHistory(ctx context.Context, tenant, agent string, f HistoryFilter) (HandledPage, error) {
	after, err := f.validate()
	if err != nil {
		return HandledPage{}, err
	}
	session, ok := ctx.Value(snapshotSessionKey{}).([32]byte)
	if !ok || session == ([32]byte{}) || !uuidPattern.MatchString(tenant) || !uuidPattern.MatchString(agent) {
		return HandledPage{}, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelReadCommitted})
	if err != nil {
		return HandledPage{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, tenant); err != nil {
		return HandledPage{}, err
	}
	page := HandledPage{Rows: []HandledLeg{}}
	check := func() error {
		var active bool
		if err := tx.QueryRowContext(ctx, `SELECT transaction_timestamp(),EXISTS (
            SELECT FROM v2_identity.users WHERE tenant_id=$1 AND id=$2 AND role='agent' AND active
            AND v2_identity.position_online($1,$2,$3))`, tenant, agent, session[:]).Scan(&page.AsOf, &active); err != nil {
			return err
		}
		if !active {
			return ErrNotFound
		}
		return nil
	}
	if err := check(); err != nil {
		return HandledPage{}, err
	}
	rows, err := tx.QueryContext(ctx, handledHistoryQuery, tenant, agent, f.From, f.To, f.Queue, f.Channel, f.Disposition, f.TaskID,
		after.AcceptedAt, after.TaskID, after.revision, handledPageSize+1)
	if err != nil {
		return HandledPage{}, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Rows) == handledPageSize {
			page.NextCursor = historyCursor(page.Rows[handledPageSize-1])
			break
		}
		var row HandledLeg
		if err := rows.Scan(&row.TaskID, &row.Queue, &row.Kind, &row.Channel, &row.State, &row.EnqueuedAt, &row.AcceptedAt,
			&row.revision, &row.WrapAt, &row.EndedAt, &row.Receipt, &row.Disposition); err != nil {
			return HandledPage{}, err
		}
		page.Rows = append(page.Rows, row)
	}
	if err := rows.Close(); err != nil {
		return HandledPage{}, err
	}
	if err := rows.Err(); err != nil {
		return HandledPage{}, err
	}
	// A new read-committed snapshot observes revocation during a slow query.
	if err := check(); err != nil {
		return HandledPage{}, err
	}
	page.AsOf = page.AsOf.UTC()
	return page, tx.Commit()
}

// Source and destination transfers are independent tasks. Never follow the
// adjacent task or assume an offer granted access. Only expose the agent's
// own receipt and confirmed stage times, with no customer content.
const handledHistoryQuery = `WITH page AS MATERIALIZED (
    SELECT p.tenant_id,p.interaction_id,p.revision,p.occurred_at,q.name,i.work_kind,i.state,i.enqueued_at,
        CASE WHEN i.work_kind='callback' THEN 'callback'
            ELSE v2_routing.task_channel(i.work_kind,i.voice_deadline,i.external_id) END AS channel,
        c.request_id IS NOT NULL AS receipt,c.disposition_label
    FROM v2_routing.outbox p
    JOIN v2_routing.interactions i ON i.tenant_id=p.tenant_id AND i.id=p.interaction_id
    JOIN v2_routing.queues q ON q.tenant_id=i.tenant_id AND q.id=i.queue_id
    LEFT JOIN v2_routing.completion_receipts c ON c.tenant_id=p.tenant_id AND c.interaction_id=p.interaction_id
        AND c.agent_id=p.agent_id AND c.from_revision>=p.revision
    WHERE p.tenant_id=$1 AND p.agent_id=$2
        AND p.event_kind IN ('offer.accepted','interaction.voice_bridged','interaction.callback_bridged')
        AND p.occurred_at >= $3 AND p.occurred_at < $4
        AND ($5='' OR strpos(lower(q.name),lower($5))>0)
        AND ($6='' OR $6=CASE WHEN i.work_kind='callback' THEN 'callback'
            ELSE v2_routing.task_channel(i.work_kind,i.voice_deadline,i.external_id) END)
        AND ($7='' OR strpos(lower(c.disposition_label),lower($7))>0)
        AND ($8='' OR p.interaction_id=nullif($8,'')::uuid)
        AND ($10='' OR (p.occurred_at,p.interaction_id,p.revision)<($9::timestamptz,nullif($10,'')::uuid,$11))
    ORDER BY p.occurred_at DESC,p.interaction_id DESC,p.revision DESC LIMIT $12
)
SELECT p.interaction_id,p.name,p.work_kind,p.channel,p.state,p.enqueued_at,p.occurred_at,p.revision,
    t.wrap_at,t.ended_at,p.receipt,p.disposition_label
FROM page p
LEFT JOIN LATERAL (
    SELECT min(e.occurred_at) FILTER (WHERE e.event_kind IN ('interaction.wrap_up','interaction.callback_wrap_up')) AS wrap_at,
        min(e.occurred_at) FILTER (WHERE e.event_kind IN ('interaction.completed','interaction.callback_completed','interaction.voice_transferred')) AS ended_at
    FROM v2_routing.outbox e WHERE e.tenant_id=p.tenant_id AND e.interaction_id=p.interaction_id
        AND e.agent_id=$2 AND e.revision>p.revision AND e.occurred_at>=p.occurred_at
) t ON true
ORDER BY p.occurred_at DESC,p.interaction_id DESC,p.revision DESC`
