package operations

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

const maxLiveRows = 100

type LiveWorkRow struct {
	TaskID         string     `json:"taskId"`
	QueueID        string     `json:"queueId"`
	Queue          string     `json:"queue"`
	Kind           string     `json:"kind"`
	State          string     `json:"state"`
	EnqueuedAt     time.Time  `json:"enqueuedAt"`
	OfferExpiresAt *time.Time `json:"offerExpiresAt,omitempty"`
	Agent          string     `json:"agent,omitempty"`
}

type LiveWork struct {
	AsOf      time.Time     `json:"asOf"`
	Rows      []LiveWorkRow `json:"rows"`
	Total     int64         `json:"total"`
	Truncated bool          `json:"truncated"`
}

// ACD-26. Queue views mirror queueSnapshots. Agent views cover occupied
// slots, including reserved callbacks. Forced RLS limits every join to
// currently granted queues and to agents visible through membership.
func (s *Store) SupervisorWork(ctx context.Context, tenant, supervisor, queue, agent, state string) (LiveWork, error) {
	if (queue == "") == (agent == "") || queue != "" && !uuidPattern.MatchString(queue) ||
		agent != "" && !uuidPattern.MatchString(agent) ||
		state != "" && (queue == "" || state != "pending" && state != "offered") {
		return LiveWork{}, ErrInput
	}
	if !uuidPattern.MatchString(supervisor) {
		return LiveWork{}, ErrNotFound
	}
	var queues, agents []string
	if queue != "" {
		queues = append(queues, queue)
	} else {
		agents = append(agents, agent)
	}

	current := func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_supervisor',$1,true)`, supervisor); err != nil {
			return err
		}
		var allowed bool
		err := tx.QueryRowContext(ctx, `SELECT NOT EXISTS (
            SELECT FROM unnest(string_to_array($3,',')::uuid[]) q(id)
            WHERE NOT EXISTS (SELECT FROM v2_operations.supervisor_queues g
                WHERE g.tenant_id=$1 AND g.supervisor_id=$2 AND g.queue_id=q.id)
        ) AND NOT EXISTS (
            SELECT FROM unnest(string_to_array($4,',')::uuid[]) a(id)
            WHERE NOT EXISTS (SELECT FROM v2_identity.users u
                WHERE u.tenant_id=$1 AND u.id=a.id AND u.role='agent' AND u.active)
        )`, tenant, supervisor, strings.Join(queues, ","), strings.Join(agents, ",")).Scan(&allowed)
		if err != nil {
			return err
		}
		if !allowed {
			return ErrNotFound
		}
		return nil
	}
	work, err := tenantTx(ctx, s.supervisorDB, tenant, true, func(tx *sql.Tx) (LiveWork, error) {
		out := LiveWork{Rows: []LiveWorkRow{}}
		if err := current(tx); err != nil {
			return out, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&out.AsOf); err != nil {
			return out, err
		}
		out.AsOf = out.AsOf.UTC()
		rows, err := tx.QueryContext(ctx, liveWorkQuery, tenant, queue, agent, out.AsOf, state, maxLiveRows)
		if err != nil {
			return out, err
		}
		defer rows.Close()
		for rows.Next() {
			var item LiveWorkRow
			var namedAgent string
			if err := rows.Scan(&item.TaskID, &item.QueueID, &item.Queue, &item.Kind, &item.State,
				&item.EnqueuedAt, &item.OfferExpiresAt, &namedAgent, &item.Agent, &out.Total); err != nil {
				return out, err
			}
			if namedAgent != "" && agent == "" {
				agents = append(agents, namedAgent)
			}
			if queue == "" {
				queues = append(queues, item.QueueID)
			}
			out.Rows = append(out.Rows, item)
		}
		out.Truncated = out.Total > int64(len(out.Rows))
		return out, rows.Err()
	})
	if err != nil {
		return LiveWork{}, err
	}
	// New snapshot after a slow read. Revocation of the selected target or
	// of any displayed member or queue invalidates the whole response.
	return tenantTx(ctx, s.supervisorDB, tenant, true, func(tx *sql.Tx) (LiveWork, error) {
		return work, current(tx)
	})
}

const liveWorkQuery = `WITH visible AS (
    SELECT i.id,i.queue_id,q.name,i.enqueued_at,
        CASE WHEN i.voice_deadline IS NOT NULL THEN 'voice' ELSE i.work_kind END AS kind,
        CASE WHEN i.state='offered' AND i.offer_expires_at<=$4 THEN 'pending' ELSE i.state END AS state,
        CASE WHEN i.offer_expires_at>$4 THEN i.offer_expires_at END AS expires,
        CASE WHEN i.offer_expires_at IS NULL OR i.offer_expires_at>$4 THEN i.assigned_agent_id END AS agent
    FROM v2_routing.interactions i JOIN v2_routing.queues q ON q.tenant_id=i.tenant_id AND q.id=i.queue_id
    WHERE i.tenant_id=$1 AND (
        (i.queue_id=nullif($2,'')::uuid AND i.state IN ('pending','offered')
            AND (i.voice_deadline IS NULL OR i.voice_deadline>$4))
        OR
        (i.assigned_agent_id=nullif($3,'')::uuid
            AND i.state IN ('offered','connecting','active','wrap_up','callback_offered','callback_reserved','callback_active','callback_wrap_up')
            AND (i.offer_expires_at IS NULL OR i.offer_expires_at>$4))
    )
), page AS (
    SELECT *, count(*) OVER () AS total FROM visible WHERE $5='' OR state=$5
    ORDER BY enqueued_at,id LIMIT $6
)
SELECT p.id,p.queue_id,p.name,p.kind,p.state,p.enqueued_at,p.expires,coalesce(u.id::text,''),coalesce(u.display_name,''),p.total
FROM page p LEFT JOIN v2_identity.users u ON u.tenant_id=$1 AND u.id=p.agent AND u.active AND u.role='agent'
ORDER BY p.enqueued_at,p.id`
