package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"
)

var (
	ErrNotFound = errors.New("supervisor or queue is unavailable")
	ErrInput    = errors.New("check the operations request")
	uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

const maxQueueGrants = 200

type Scope struct {
	SupervisorID string   `json:"supervisorId"`
	DisplayName  string   `json:"displayName"`
	QueueIDs     []string `json:"queueIds"`
}

type QueueSnapshot struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Pending           int64    `json:"pending"`
	Offered           int64    `json:"offered"`
	Connecting        int64    `json:"connecting"`
	Active            int64    `json:"active"`
	WrapUp            int64    `json:"wrapUp"`
	OldestWaitSeconds *float64 `json:"oldestWaitSeconds"`
	TransferArrivals  int64    `json:"transferArrivals24h"`
	TransferOuts      int64    `json:"transferOuts24h"`
	VoicemailWaiting  int64    `json:"voicemailWaiting"`
	VoicemailHandling int64    `json:"voicemailHandling"`
}

type AgentSnapshot struct {
	DigitalMax  int      `json:"digitalMax"`
	Occupied    int      `json:"occupied"`
	ID          string   `json:"id"`
	DisplayName string   `json:"displayName"`
	Available   bool     `json:"available"`
	QueueIDs    []string `json:"queueIds"`
}

type SupervisorSnapshot struct {
	AsOf   time.Time       `json:"asOf"`
	Queues []QueueSnapshot `json:"queues"`
	Agents []AgentSnapshot `json:"agents"`
}

type Store struct {
	scopeDB, supervisorDB, reportingDB *sql.DB
}

func New(scopeDB, supervisorDB, reportingDB *sql.DB) *Store {
	return &Store{scopeDB: scopeDB, supervisorDB: supervisorDB, reportingDB: reportingDB}
}

func tenantTx[T any](ctx context.Context, db *sql.DB, tenant string, readOnly bool, run func(*sql.Tx) (T, error)) (T, error) {
	var empty T
	if !uuidPattern.MatchString(tenant) {
		return empty, ErrNotFound
	}
	options := &sql.TxOptions{ReadOnly: readOnly}
	if readOnly {
		options.Isolation = sql.LevelRepeatableRead
	}
	tx, err := db.BeginTx(ctx, options)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant', $1, true)`, tenant); err != nil {
		return empty, err
	}
	result, err := run(tx)
	if err != nil {
		return empty, err
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	return result, nil
}

func (s *Store) Scopes(ctx context.Context, tenant string) ([]Scope, error) {
	return tenantTx(ctx, s.scopeDB, tenant, true, func(tx *sql.Tx) ([]Scope, error) {
		rows, err := tx.QueryContext(ctx, `SELECT u.id,u.display_name,
			COALESCE(jsonb_agg(g.queue_id ORDER BY g.queue_id) FILTER (WHERE g.queue_id IS NOT NULL), '[]'::jsonb)
			FROM v2_identity.users AS u LEFT JOIN v2_operations.supervisor_queues AS g
			ON g.tenant_id = u.tenant_id AND g.supervisor_id = u.id
			WHERE u.tenant_id = $1 AND u.role = 'supervisor' AND u.active
			GROUP BY u.tenant_id,u.id,u.display_name ORDER BY lower(u.display_name),u.id LIMIT 200`, tenant)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		scopes := make([]Scope, 0)
		for rows.Next() {
			var scope Scope
			var queues []byte
			if err := rows.Scan(&scope.SupervisorID, &scope.DisplayName, &queues); err != nil {
				return nil, err
			}
			if err := json.Unmarshal(queues, &scope.QueueIDs); err != nil {
				return nil, err
			}
			scopes = append(scopes, scope)
		}
		return scopes, rows.Err()
	})
}

func (s *Store) ReplaceScopes(ctx context.Context, tenant, supervisorID string, queueIDs []string) (Scope, error) {
	if !uuidPattern.MatchString(supervisorID) {
		return Scope{}, ErrNotFound
	}
	if len(queueIDs) > maxQueueGrants {
		return Scope{}, ErrInput
	}
	queues := append([]string{}, queueIDs...)
	slices.Sort(queues)
	for i, id := range queues {
		if !uuidPattern.MatchString(id) || (i > 0 && queues[i-1] == id) {
			return Scope{}, ErrInput
		}
	}
	ids, err := json.Marshal(queues)
	if err != nil {
		return Scope{}, err
	}
	return tenantTx(ctx, s.scopeDB, tenant, false, func(tx *sql.Tx) (Scope, error) {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(($1::uuid)::text, 963634))`, tenant); err != nil {
			return Scope{}, err
		}
		result := Scope{SupervisorID: supervisorID, QueueIDs: queues}
		err := tx.QueryRowContext(ctx, `SELECT display_name FROM v2_identity.users
			WHERE tenant_id = $1 AND id = $2 AND role = 'supervisor' AND active`, tenant, supervisorID).Scan(&result.DisplayName)
		if errors.Is(err, sql.ErrNoRows) {
			return Scope{}, ErrNotFound
		}
		if err != nil {
			return Scope{}, err
		}
		var matching int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.queues AS q WHERE q.tenant_id = $1
			AND q.id IN (SELECT value::uuid FROM jsonb_array_elements_text($2::jsonb))`, tenant, string(ids)).Scan(&matching); err != nil {
			return Scope{}, err
		}
		if matching != len(queues) {
			return Scope{}, ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM v2_operations.supervisor_queues WHERE tenant_id=$1 AND supervisor_id=$2`, tenant, supervisorID); err != nil {
			return Scope{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO v2_operations.supervisor_queues (tenant_id,supervisor_id,queue_id)
			SELECT $1,$2,value::uuid FROM jsonb_array_elements_text($3::jsonb)`, tenant, supervisorID, string(ids)); err != nil {
			return Scope{}, err
		}
		return result, nil
	})
}

func (s *Store) Supervisor(ctx context.Context, tenant, userID string) (SupervisorSnapshot, error) {
	if !uuidPattern.MatchString(userID) {
		return SupervisorSnapshot{}, ErrNotFound
	}
	return tenantTx(ctx, s.supervisorDB, tenant, true, func(tx *sql.Tx) (SupervisorSnapshot, error) {
		out := SupervisorSnapshot{Queues: []QueueSnapshot{}, Agents: []AgentSnapshot{}}
		if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_supervisor', $1, true)`, userID); err != nil {
			return out, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&out.AsOf); err != nil {
			return out, err
		}
		out.AsOf = out.AsOf.UTC()
		var err error
		out.Queues, err = queueSnapshots(ctx, tx, tenant, userID, out.AsOf)
		if err != nil {
			return out, err
		}
		out.Agents, err = agentSnapshots(ctx, tx, tenant, userID)
		return out, err
	})
}

func queueSnapshots(ctx context.Context, tx *sql.Tx, tenant, userID string, asOf time.Time) ([]QueueSnapshot, error) {
	rows, err := tx.QueryContext(ctx, `WITH visible_work AS (
		SELECT i.queue_id,i.enqueued_at,i.work_kind,CASE WHEN i.state = 'offered' AND i.offer_expires_at <= $3 THEN 'pending' ELSE i.state END AS state
		FROM v2_routing.interactions AS i WHERE i.tenant_id = $1 AND i.state IN ('pending','offered','connecting','active','wrap_up')
		AND (i.state NOT IN ('pending','offered') OR i.voice_deadline IS NULL OR i.voice_deadline > $3::timestamptz)
	), queue_counts AS (
		SELECT queue_id,count(*) FILTER (WHERE state = 'pending') AS pending,count(*) FILTER (WHERE state = 'offered') AS offered,
		       count(*) FILTER (WHERE state = 'connecting') AS connecting,count(*) FILTER (WHERE state = 'active') AS active,
		       count(*) FILTER (WHERE state = 'wrap_up') AS wrap_up,
		       count(*) FILTER (WHERE work_kind='voicemail' AND state IN ('pending','offered')) AS voicemail_waiting,
		       count(*) FILTER (WHERE work_kind='voicemail' AND state IN ('active','wrap_up')) AS voicemail_handling,
		       min(enqueued_at) FILTER (WHERE state = 'pending') AS oldest
		FROM visible_work GROUP BY queue_id
	), transfer_counts AS (
		SELECT i.queue_id,count(*) FILTER (WHERE e.event_kind='interaction.voice_transfer_arrived') AS arrivals,
		       count(*) FILTER (WHERE e.event_kind='interaction.voice_transferred') AS outs
		FROM v2_routing.outbox AS e
		JOIN v2_routing.interactions AS i ON i.tenant_id=e.tenant_id AND i.id=e.interaction_id
		WHERE e.tenant_id=$1 AND e.occurred_at >= $3::timestamptz-interval '24 hours' AND e.occurred_at <= $3
		  AND e.event_kind IN ('interaction.voice_transfer_arrived','interaction.voice_transferred')
		GROUP BY i.queue_id
	)
	SELECT q.id,q.name,COALESCE(c.pending,0),COALESCE(c.offered,0),COALESCE(c.connecting,0),COALESCE(c.active,0),COALESCE(c.wrap_up,0),
	       CASE WHEN c.oldest IS NOT NULL THEN greatest(0,extract(epoch FROM ($3::timestamptz - c.oldest)))::double precision END,
	       COALESCE(t.arrivals,0),COALESCE(t.outs,0),COALESCE(c.voicemail_waiting,0),COALESCE(c.voicemail_handling,0)
	FROM v2_operations.supervisor_queues AS g JOIN v2_routing.queues AS q ON q.tenant_id=g.tenant_id AND q.id=g.queue_id
	LEFT JOIN queue_counts AS c ON c.queue_id=q.id
	LEFT JOIN transfer_counts AS t ON t.queue_id=q.id
	WHERE g.tenant_id=$1 AND g.supervisor_id=$2 ORDER BY lower(q.name),q.id`, tenant, userID, asOf)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	queues := make([]QueueSnapshot, 0)
	for rows.Next() {
		var queue QueueSnapshot
		var oldest sql.NullFloat64
		if err := rows.Scan(&queue.ID, &queue.Name, &queue.Pending, &queue.Offered, &queue.Connecting, &queue.Active, &queue.WrapUp,
			&oldest, &queue.TransferArrivals, &queue.TransferOuts, &queue.VoicemailWaiting, &queue.VoicemailHandling); err != nil {
			return nil, err
		}
		if oldest.Valid {
			queue.OldestWaitSeconds = &oldest.Float64
		}
		queues = append(queues, queue)
	}
	return queues, rows.Err()
}

func agentSnapshots(ctx context.Context, tx *sql.Tx, tenant, userID string) ([]AgentSnapshot, error) {
	// Occupancy is counted independently of the membership joins. The
	// supervisor's restrictive interaction policy excludes out-of-scope work.
	rows, err := tx.QueryContext(ctx, `SELECT u.id,u.display_name,COALESCE(a.available,false) AND v2_operations.agent_online(u.id),jsonb_agg(g.queue_id ORDER BY g.queue_id),
		coalesce(a.digital_max,1),(SELECT count(*) FROM v2_routing.interactions i
		 WHERE i.tenant_id=$1 AND i.assigned_agent_id=u.id
		 AND i.state IN ('offered','connecting','active','wrap_up','callback_offered','callback_reserved','callback_active','callback_wrap_up')
		 AND (i.offer_expires_at IS NULL OR i.offer_expires_at>transaction_timestamp()))
		FROM v2_operations.supervisor_queues AS g JOIN v2_routing.queue_members AS m ON m.tenant_id=g.tenant_id AND m.queue_id=g.queue_id
		JOIN v2_identity.users AS u ON u.tenant_id=m.tenant_id AND u.id=m.agent_id
		LEFT JOIN v2_routing.agent_state AS a ON a.tenant_id=u.tenant_id AND a.agent_id=u.id
		WHERE g.tenant_id=$1 AND g.supervisor_id=$2 AND u.role='agent' AND u.active
		GROUP BY u.id,u.display_name,a.available,a.digital_max ORDER BY lower(u.display_name),u.id`, tenant, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	agents := make([]AgentSnapshot, 0)
	for rows.Next() {
		var agent AgentSnapshot
		var queues []byte
		if err := rows.Scan(&agent.ID, &agent.DisplayName, &agent.Available, &queues, &agent.DigitalMax, &agent.Occupied); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(queues, &agent.QueueIDs); err != nil {
			return nil, err
		}
		agents = append(agents, agent)
	}
	return agents, rows.Err()
}
