package operations

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"strings"
	"time"
)

// HRP-3. Each search has one unambiguous time axis and a unique task at
// that grain. The extra row is only a lookahead, never part of the cursor.
const recordPageSize = 200

type RecordFilter struct {
	View, From, To, Zone                        string
	TaskID, QueueID, Admission, Outcome, Cursor string
	Where, Search                               string
}

type RecordPage struct {
	View             string     `json:"view"`
	From             time.Time  `json:"from"`
	To               time.Time  `json:"to"`
	Zone             string     `json:"zone"`
	AsOf             time.Time  `json:"asOf"`
	LatestReceivedAt *time.Time `json:"latestReceivedAt"`
	Rows             []Record   `json:"rows"`
	NextCursor       string     `json:"nextCursor"`
}

type Record struct {
	TaskID        string     `json:"taskId"`
	At            time.Time  `json:"at"`
	QueueID       string     `json:"queueId"`
	Queue         string     `json:"queue"`
	Channel       string     `json:"channel"`
	AdmittedAt    *time.Time `json:"admittedAt"`
	IntakeSeconds *float64   `json:"intakeSeconds"`
	WaitSeconds   *float64   `json:"waitSeconds"`
	Transfer      bool       `json:"transfer"`
	Offers        int64      `json:"offers"`
	Agent         string     `json:"agent"`
	AgentID       string     `json:"agentId"`
	Login         string     `json:"login"`
	PickedUpAt    *time.Time `json:"pickedUpAt"`
	WrapUpAt      *time.Time `json:"wrapUpAt"`
	CompletedAt   *time.Time `json:"completedAt"`
	Receipt       bool       `json:"receipt"`
	Disposition   string     `json:"disposition"`
	LatestKind    string     `json:"latestKind"`
	LatestAt      time.Time  `json:"latestAt"`
}

// HRP-2. Admission delay and wait in the queue use different clocks.
func recordSeconds(start, end *time.Time) *float64 {
	if start == nil || end == nil || end.Before(*start) {
		return nil
	}
	seconds := end.Sub(*start).Seconds()
	return &seconds
}

var recordOutcomes = map[string]string{
	"abandoned":   "interaction.abandoned",
	"completed":   "interaction.completed",
	"transferred": "interaction.voice_transferred",
	"timeout":     "interaction.voice_timed_out",
}

// This checksum prevents accidental reuse across searches. The cursor does
// not authorize a read. Every page re-applies the full tenant and filter scope.
func (f RecordFilter) cursor(tenant string, at time.Time, id string) string {
	key := at.UTC().Format(time.RFC3339Nano) + "|" + id
	scope := sha256.Sum256([]byte(strings.Join([]string{tenant, f.View, f.From, f.To, f.Zone, f.TaskID, f.QueueID, f.Admission, f.Outcome, f.Where, key}, "\x00")))
	return base64.RawURLEncoding.EncodeToString(append(scope[:], key...))
}

func (f RecordFilter) bounds(tenant string) (from, to, at time.Time, id string, err error) {
	err = ErrInput
	if f.TaskID != "" && !uuidPattern.MatchString(f.TaskID) || f.QueueID != "" && !uuidPattern.MatchString(f.QueueID) {
		return
	}
	switch f.View {
	case "visits", "pickups":
		if f.Admission != "" || f.Outcome != "" && recordOutcomes[f.Outcome] == "" {
			return
		}
	case "receipts":
		if f.Outcome != "" || f.Admission != "" && f.Admission != "admitted" && f.Admission != "unconfirmed" {
			return
		}
		if f.Admission == "unconfirmed" && f.QueueID != "" {
			return
		}
	default:
		return
	}
	from, to, err = CivilRange(f.From, f.To, f.Zone)
	if err != nil {
		return from, to, at, id, ErrInput
	}
	if f.Cursor == "" {
		return from, to, to, "00000000-0000-0000-0000-000000000000", nil
	}
	err = ErrInput
	if len(f.Cursor) > 160 {
		return
	}
	raw, e := base64.RawURLEncoding.DecodeString(f.Cursor)
	if e != nil || len(raw) <= sha256.Size {
		return
	}
	stamp, id, ok := strings.Cut(string(raw[sha256.Size:]), "|")
	if !ok || !uuidPattern.MatchString(id) {
		return
	}
	at, e = time.Parse(time.RFC3339Nano, stamp)
	if e != nil || at.Before(from) || !at.Before(to) || at.Nanosecond()%1000 != 0 || f.cursor(tenant, at, id) != f.Cursor {
		return
	}
	return from, to, at, id, nil
}

func (s *Store) Records(ctx context.Context, tenant string, f RecordFilter) (RecordPage, error) {
	from, to, at, id, err := f.bounds(tenant)
	if err != nil {
		return RecordPage{}, err
	}
	criteria, extra, err := f.searchSQL()
	if err != nil {
		return RecordPage{}, err
	}
	query := recordQuery
	if criteria != "" {
		// Apply all conditions before looking ahead. Keep the cheap
		// materialized page for requests that do not need stage filters.
		query = "WITH page AS (" + recordWindow + ")" + recordStages + criteria + recordOrder + " LIMIT $11"
	}
	return tenantTx(ctx, s.reportingDB, tenant, true, func(tx *sql.Tx) (RecordPage, error) {
		page := RecordPage{View: f.View, From: from, To: to, Zone: f.Zone, Rows: []Record{}}
		if err := tx.QueryRowContext(ctx, `SELECT transaction_timestamp(),
   (SELECT received_at FROM v2_history.events WHERE tenant_id=$1 ORDER BY received_at DESC LIMIT 1)`, tenant).
			Scan(&page.AsOf, &page.LatestReceivedAt); err != nil {
			return RecordPage{}, err
		}
		args := []any{tenant, from, to, at, id, f.View, f.TaskID, f.QueueID, f.Admission, recordOutcomes[f.Outcome], recordPageSize + 1}
		rows, err := tx.QueryContext(ctx, query, append(args, extra...)...)
		if err != nil {
			return RecordPage{}, err
		}
		defer rows.Close()
		for rows.Next() {
			if len(page.Rows) == recordPageSize {
				last := page.Rows[len(page.Rows)-1]
				page.NextCursor = f.cursor(tenant, last.At, last.TaskID)
				break
			}
			var r Record
			if err = rows.Scan(&r.TaskID, &r.At, &r.QueueID, &r.Queue, &r.Channel, &r.AdmittedAt, &r.Transfer, &r.Offers, &r.Agent,
				&r.PickedUpAt, &r.WrapUpAt, &r.CompletedAt, &r.Receipt, &r.Disposition, &r.LatestKind, &r.LatestAt, &r.AgentID, &r.Login); err != nil {
				return RecordPage{}, err
			}
			if f.View == "receipts" {
				r.IntakeSeconds = recordSeconds(&r.At, r.AdmittedAt)
			}
			r.WaitSeconds = recordSeconds(r.AdmittedAt, r.PickedUpAt)
			page.Rows = append(page.Rows, r)
		}
		return page, rows.Err()
	})
}

// INT-5, HRP-3. A receipt can precede its task. Only a projected queue
// entry exposes queue metadata. Later stages may fall outside the search
// window. Resolve them together for the bounded page by revision, even if
// the clocks went backwards. Never infer a failure from absent events.
const recordQuery = "WITH page AS MATERIALIZED (" + recordWindow +
	" ORDER BY h.occurred_at DESC,h.interaction_id DESC LIMIT $11)" + recordStages + recordOrder

const recordWindow = `
 SELECT h.interaction_id,h.occurred_at,a.kind AS admission,a.occurred_at AS admitted_at,i.queue_id
 FROM v2_history.events h
 LEFT JOIN v2_history.events a ON a.tenant_id=h.tenant_id AND a.interaction_id=h.interaction_id
  AND a.revision=1 AND a.kind IN ('interaction.enqueued','interaction.voice_transfer_arrived')
 LEFT JOIN v2_routing.interactions i ON i.tenant_id=a.tenant_id AND i.id=a.interaction_id
 WHERE h.tenant_id=$1 AND h.occurred_at >= $2 AND h.occurred_at < $3
  AND (h.occurred_at,h.interaction_id)<($4::timestamptz,$5::uuid)
  AND (($6='receipts' AND h.kind='task.received' AND h.revision=0)
   OR ($6='pickups' AND h.kind IN ('offer.accepted','interaction.voice_bridged'))
   OR ($6='visits' AND h.kind IN ('interaction.enqueued','interaction.voice_transfer_arrived') AND h.revision=1))
  AND ($7='' OR h.interaction_id=NULLIF($7,'')::uuid)
  AND ($8='' OR i.queue_id=NULLIF($8,'')::uuid)
  AND ($9='' OR ($9='admitted')=(a.revision IS NOT NULL))
  AND ($10='' OR EXISTS (SELECT FROM v2_history.events o WHERE o.tenant_id=h.tenant_id
       AND o.interaction_id=h.interaction_id AND o.kind=$10))`

const recordStages = `
SELECT p.interaction_id,p.occurred_at,coalesce(p.queue_id::text,''),coalesce(q.name,''),coalesce(entry.channel,''),
 p.admitted_at,coalesce(p.admission='interaction.voice_transfer_arrived',false),s.offers,coalesce(agent.agent_name,''),
 pickup.occurred_at,s.wrap_at,done.occurred_at,coalesce(result.receipt,false),coalesce(result.disposition_label,''),
 latest.kind,latest.occurred_at,coalesce(agent.agent_id::text,''),
 coalesce((SELECT login FROM v2_routing.report_people_v1(NULL,agent.agent_id) WHERE agent.agent_id IS NOT NULL),'')
FROM page p
LEFT JOIN v2_routing.queues q ON q.tenant_id=$1 AND q.id=p.queue_id
CROSS JOIN LATERAL (
 SELECT count(*) FILTER (WHERE kind='offer.created') AS offers,
  max(revision) FILTER (WHERE kind IN ('offer.accepted','interaction.voice_bridged')) AS pickup,
  max(occurred_at) FILTER (WHERE kind='interaction.wrap_up') AS wrap_at,
  max(revision) FILTER (WHERE kind='interaction.completed') AS completed,
  max(revision) AS latest
 FROM v2_history.events e WHERE e.tenant_id=$1 AND e.interaction_id=p.interaction_id
) s
JOIN v2_history.events latest ON latest.tenant_id=$1 AND latest.interaction_id=p.interaction_id AND latest.revision=s.latest
LEFT JOIN v2_history.events pickup ON pickup.tenant_id=$1 AND pickup.interaction_id=p.interaction_id AND pickup.revision=s.pickup
LEFT JOIN v2_history.events done ON done.tenant_id=$1 AND done.interaction_id=p.interaction_id AND done.revision=s.completed
LEFT JOIN LATERAL v2_routing.report_task_v1(p.interaction_id,1,p.admission) entry ON true
LEFT JOIN LATERAL v2_routing.report_task_v1(p.interaction_id,pickup.revision,pickup.kind) agent ON true
LEFT JOIN LATERAL v2_routing.report_task_v1(p.interaction_id,done.revision,done.kind) result ON true`

const recordOrder = ` ORDER BY p.occurred_at DESC,p.interaction_id DESC`
