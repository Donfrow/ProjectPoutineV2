package routing

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxMembershipCandidates = 4096
	matcherTimeout          = 250 * time.Millisecond
	maxMatchCandidates      = maxLiveWork + maxDormantCallbacks
	matchableWork           = `((i.state='pending' AND ` + voiceRouteLive + `) OR (i.state='callback_waiting' AND ` + callbackOfferLive + `))`
	matchRank               = `i.enqueued_at,coalesce(i.callback_source_id,i.id),i.id`
	occupiedStates          = `('offered','connecting','active','wrap_up','callback_offered','callback_reserved','callback_active','callback_wrap_up')`
	digitalTask             = `(i.voice_deadline IS NULL AND i.work_kind='standard')`
	taskChannel             = `v2_routing.task_channel(i.work_kind,i.voice_deadline,i.external_id)`
	exclusiveLane           = ":exclusive"
	// One row per membership, with occupancy across all queues. Voice,
	// voicemail and callbacks each need exclusive ownership of the agent.
	occupancyJoin = ` CROSS JOIN LATERAL (
		SELECT count(*) AS occupied, coalesce(bool_or(voice_deadline IS NOT NULL OR work_kind<>'standard'),false) AS exclusive_work,
		       coalesce(bool_or(state IN ('wrap_up','callback_wrap_up')),false) AS wrapping,
		       coalesce(array_agg(v2_routing.task_channel(work_kind,voice_deadline,external_id)),'{}') AS channels
		FROM v2_routing.interactions current_work
		WHERE current_work.tenant_id=m.tenant_id AND current_work.assigned_agent_id=m.agent_id
		AND current_work.state IN ` + occupiedStates + `
	) AS capacity `
	digitalRoom = `(NOT capacity.exclusive_work AND capacity.occupied < a.digital_max)`
	roomForTask = digitalRoom + ` AND CASE WHEN ` + digitalTask + `
		THEN v2_routing.channel_open(a.channel_limits,` + taskChannel + `,capacity.channels)
		ELSE capacity.occupied=0 END`
)

func actualQueue(lane string) string {
	queue, _, _ := strings.Cut(lane, ":")
	return queue
}

type PendingCandidate struct {
	ID       string `json:"id"`
	QueueID  string `json:"queueId"`
	Revision string `json:"revision"`
}

type ReadyCandidate struct {
	ID       string   `json:"id"`
	QueueIDs []string `json:"queueIds"`
}

type CandidateSnapshot struct {
	Tasks  []PendingCandidate `json:"tasks"`
	Agents []ReadyCandidate   `json:"agents"`
}

type Candidate struct {
	ID       string `json:"id"`
	AgentID  string `json:"agentId"`
	Revision string `json:"revision"`
}

// CandidateMatcher prepares a proposal from ordered, bounded inputs. Only a
// successful PostgreSQL transaction can create an offer.
type CandidateMatcher interface {
	Prepare(ctx context.Context, tenant string, snapshot CandidateSnapshot, limit int) ([]Candidate, error)
}

type preparedOffer struct {
	interaction, queue, agent string
	revision                  int64
}

func pendingCandidates(ctx context.Context, tx *sql.Tx, tenant string) ([]PendingCandidate, error) {
	rows, err := tx.QueryContext(ctx, `SELECT i.id,i.queue_id,i.revision::text,`+overflowReady+`,
		CASE WHEN `+digitalTask+` THEN ':'||`+taskChannel+` ELSE '`+exclusiveLane+`' END FROM v2_routing.interactions AS i
		JOIN v2_routing.queues q ON q.tenant_id=i.tenant_id AND q.id=i.queue_id
		WHERE i.tenant_id = $1 AND `+matchableWork+`
		ORDER BY `+matchRank+` LIMIT $2`, tenant, maxMatchCandidates+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := make([]PendingCandidate, 0)
	for rows.Next() {
		if len(tasks) >= maxMatchCandidates {
			return nil, ErrMatcherUnavailable
		}
		var task PendingCandidate
		var overflow bool
		var suffix string
		if err := rows.Scan(&task.ID, &task.QueueID, &task.Revision, &overflow, &suffix); err != nil {
			return nil, err
		}
		task.QueueID += suffix
		if !overflow {
			task.QueueID += primaryOnly
		}
		tasks = append(tasks, task)
	}
	return tasks, rows.Err()
}

func (s *Store) readyCandidates(ctx context.Context, tx *sql.Tx, tenant string, tasks []PendingCandidate) ([]ReadyCandidate, error) {
	queues := make([]string, 0, len(tasks))
	requested := make(map[string]bool)
	for _, task := range tasks {
		if !requested[task.QueueID] {
			queues = append(queues, actualQueue(task.QueueID))
			requested[task.QueueID] = true
		}
	}
	session := ""
	if s.requireSession {
		session = " AND v2_identity.routing_session(a.agent_id,false)"
	}
	// CAP-1. Split the ephemeral snapshot by eligible channel so a blocked
	// head cannot hide other work in the same queue. The validation trigger
	// restricts keys to the six fixed channel names (no ',' or ':').
	rows, err := tx.QueryContext(ctx, `SELECT a.agent_id,m.queue_id,m.reserve_agent,capacity.occupied=0,
		ARRAY_TO_STRING(ARRAY(SELECT channel FROM jsonb_object_keys(a.channel_limits) AS k(channel)
			WHERE v2_routing.channel_open(a.channel_limits,channel,capacity.channels)),',')
		FROM v2_routing.agent_state AS a
		JOIN v2_identity.users AS u ON u.tenant_id = a.tenant_id AND u.id = a.agent_id
		JOIN v2_routing.queue_members AS m ON m.tenant_id = a.tenant_id AND m.agent_id = a.agent_id
		JOIN v2_routing.queues q ON q.tenant_id=m.tenant_id AND q.id=m.queue_id
		`+occupancyJoin+`
		WHERE a.tenant_id = $1 AND a.available AND u.active AND u.role = 'agent'`+session+`
		AND `+membershipReady+`
		AND m.queue_id IN (SELECT queue_id::uuid FROM unnest($2::text[]) AS queues(queue_id))
		AND `+digitalRoom+`
		ORDER BY m.reserve_agent,m.dispatch_priority,a.idle_since,a.agent_id,m.queue_id LIMIT $3`, tenant, queues, maxMembershipCandidates+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	agents := make([]ReadyCandidate, 0)
	rowsRead := 0
	for rows.Next() {
		if rowsRead >= maxMembershipCandidates {
			return nil, ErrMatcherUnavailable
		}
		rowsRead++
		var agent, queue, channels string
		var reserve, empty bool
		if err := rows.Scan(&agent, &queue, &reserve, &empty, &channels); err != nil {
			return nil, err
		}
		addLane := func(lane string) {
			primary := !reserve && requested[lane+primaryOnly]
			if !primary && !requested[lane] {
				return
			}
			if len(agents) == 0 || agents[len(agents)-1].ID != agent {
				agents = append(agents, ReadyCandidate{ID: agent})
			}
			current := &agents[len(agents)-1]
			if requested[lane] {
				current.QueueIDs = append(current.QueueIDs, lane)
			}
			if primary {
				current.QueueIDs = append(current.QueueIDs, lane+primaryOnly)
			}
		}
		if empty {
			addLane(queue + exclusiveLane)
		}
		if channels != "" {
			for channel := range strings.SplitSeq(channels, ",") {
				addLane(queue + ":" + channel)
			}
		}
	}
	return agents, rows.Err()
}

func (s *Store) prepareCandidates(ctx context.Context, tx *sql.Tx, tenant string) ([]preparedOffer, error) {
	tasks, err := pendingCandidates(ctx, tx, tenant)
	if err != nil || len(tasks) == 0 {
		return nil, err
	}
	agents, err := s.readyCandidates(ctx, tx, tenant, tasks)
	if err != nil || len(agents) == 0 {
		return nil, err
	}
	if s.matcher == nil {
		return nil, ErrMatcherUnavailable
	}
	snapshot := CandidateSnapshot{Tasks: tasks, Agents: agents}
	prepareCtx, cancel := context.WithTimeout(ctx, matcherTimeout)
	defer cancel()
	selected, err := s.matcher.Prepare(prepareCtx, tenant, snapshot, matchBatch)
	if err != nil || prepareCtx.Err() != nil {
		return nil, ErrMatcherUnavailable
	}
	return validateCandidates(snapshot, selected)
}

func validateCandidates(snapshot CandidateSnapshot, candidates []Candidate) ([]preparedOffer, error) {
	if len(candidates) == 0 || len(candidates) > matchBatch {
		return nil, ErrMatcherUnavailable
	}
	taskRanks := make(map[string]int, len(snapshot.Tasks))
	for i, task := range snapshot.Tasks {
		taskRanks[task.ID] = i
	}
	ready := make(map[string][]string, len(snapshot.Agents))
	for _, agent := range snapshot.Agents {
		// Per-membership priority may place the same agent at different
		// ranks in two queues. The global capacity key remains the agent ID.
		ready[agent.ID] = append(ready[agent.ID], agent.QueueIDs...)
	}
	previousRank := -1
	offers := make([]preparedOffer, 0, len(candidates))
	for _, candidate := range candidates {
		rank, exists := taskRanks[candidate.ID]
		if !exists || rank <= previousRank {
			return nil, ErrMatcherUnavailable
		}
		task := snapshot.Tasks[rank]
		if candidate.Revision != task.Revision || !slices.Contains(ready[candidate.AgentID], task.QueueID) {
			return nil, ErrMatcherUnavailable
		}
		revision, err := strconv.ParseInt(task.Revision, 10, 64)
		if err != nil || revision < 1 {
			return nil, ErrMatcherUnavailable
		}
		previousRank = rank
		delete(ready, candidate.AgentID)
		offers = append(offers, preparedOffer{interaction: task.ID, queue: actualQueue(task.QueueID), agent: candidate.AgentID, revision: revision})
	}
	return offers, nil
}

func commitCandidate(ctx context.Context, tx *sql.Tx, tenant string, offer preparedOffer) (bool, error) {
	item, err := scanInteraction(tx.QueryRowContext(ctx, `UPDATE v2_routing.interactions AS i
		SET state = CASE WHEN i.state='callback_waiting' THEN 'callback_offered' ELSE 'offered' END,
		assigned_agent_id = $3, offer_expires_at = least(voice_deadline, clock_timestamp() + interval '30 seconds'), revision = revision + 1
		WHERE i.tenant_id = $1 AND i.id = $2 AND i.revision = $4 AND i.queue_id = $5 AND `+matchableWork+`
		AND EXISTS (SELECT FROM v2_routing.queue_members AS m
			JOIN v2_routing.queues q ON q.tenant_id=m.tenant_id AND q.id=m.queue_id
			JOIN v2_routing.agent_state AS a ON a.tenant_id = m.tenant_id AND a.agent_id = m.agent_id
			JOIN v2_identity.users AS u ON u.tenant_id = a.tenant_id AND u.id = a.agent_id
			`+occupancyJoin+`
			WHERE m.tenant_id = i.tenant_id AND m.queue_id = i.queue_id AND m.agent_id = $3
			AND a.available AND u.active AND u.role = 'agent' AND `+eligibleMembership+` AND `+roomForTask+`)
		RETURNING `+interactionFields, tenant, offer.interaction, offer.agent, offer.revision, offer.queue))
	if errors.Is(err, sql.ErrNoRows) {
		// The wall clock can pass a voice deadline while Redis prepares the
		// batch. Skip that expired proposal and keep unrelated offers eligible.
		var withdrawn bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_routing.interactions i
			WHERE i.tenant_id=$1 AND i.id=$2 AND i.revision=$3 AND i.queue_id=$4
			AND (i.voice_deadline<=clock_timestamp() OR (i.state='callback_waiting' AND NOT `+callbackOfferLive+`)))`,
			tenant, offer.interaction, offer.revision, offer.queue).Scan(&withdrawn); err != nil {
			return false, err
		}
		if withdrawn {
			return false, nil
		}
		return false, ErrMatcherUnavailable
	}
	if err != nil {
		return false, err
	}
	if item.State == "callback_offered" {
		return true, nil
	}
	return true, appendEvent(ctx, tx, tenant, item, "offer.created", offer.agent)
}
