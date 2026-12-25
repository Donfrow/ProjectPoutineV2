package routing

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
)

// ACD-1/2/3/6. Preserve original FIFO task rank. Within one queue, choose
// primary members before reserves, then lower priority number and longest
// idle. Aging opens a second pool. Digital capacity spans all memberships.
// A virtual primary-only lane is internal to the disposable Redis snapshot.
const (
	primaryOnly         = ":primary"
	membershipReady     = `(m.slot_enabled AND (q.required_skill='' OR q.required_skill=ANY(m.routing_skills)))`
	overflowReady       = `(q.overflow_seconds=0 OR i.enqueued_at+q.overflow_seconds*interval '1 second'<=transaction_timestamp())`
	eligibleMembership  = membershipReady + ` AND (NOT m.reserve_agent OR ` + overflowReady + `)`
	maxRoutingSkills    = 8
	maxOverflowSeconds  = 86400
	maxDispatchPriority = 9
)

var routingSkill = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// ChannelCapacityCheck is shared by the private profiles and the autonomous
// dispatcher's readiness probe. A partially applied upgrade must not serve.
const ChannelCapacityCheck = `has_column_privilege('v2_routing.agent_state','channel_limits','SELECT')
 AND has_function_privilege('v2_routing.task_channel(text,timestamptz,text)','EXECUTE')
 AND has_function_privilege('v2_routing.default_channel_limits()','EXECUTE')
 AND has_function_privilege('v2_routing.channel_open(jsonb,text,text[])','EXECUTE')
 AND EXISTS (SELECT FROM pg_trigger WHERE tgrelid='v2_routing.agent_state'::regclass
     AND tgname='validate_channel_limits' AND tgenabled IN ('O','A') AND tgfoid='v2_routing.validate_channel_limits()'::regprocedure)
 AND EXISTS (SELECT FROM pg_trigger WHERE tgrelid='v2_routing.interactions'::regclass
     AND tgname='allocate_slot' AND tgenabled IN ('O','A') AND tgfoid='v2_routing.allocate_channel_slot()'::regprocedure)
 AND EXISTS (SELECT FROM pg_index WHERE indexrelid='v2_routing.agent_one_open_with_callback_delivery'::regclass
     AND indisvalid AND indisunique AND indnkeyatts=3 AND pg_get_indexdef(indexrelid,3,false)='slot_number')`

type MemberPriority struct {
	AgentID          string        `json:"agentId"`
	Skills           []string      `json:"skills"`
	Reserve          *bool         `json:"reserveAgent"`
	Slot             *bool         `json:"slotEnabled"`
	Priority         *int          `json:"dispatchPriority"`
	DigitalMax       *int          `json:"digitalMax,omitempty"`
	CapacityRevision *int64        `json:"capacityRevision,omitempty"`
	ChannelLimits    ChannelLimits `json:"channelLimits,omitempty"`
}

// CAP-1/2. An omitted channel map preserves the policy for existing clients.
// Explicit null, partial replacements and caller-supplied occupancy are invalid.
type ChannelLimits map[string]ChannelLimit

type ChannelLimit struct {
	Ready *bool `json:"ready"`
	Max   int   `json:"max"`
}

var digitalChannels = [...]string{"chat", "sms", "email", "whatsapp", "customapi", "synthetic"}

func (limits *ChannelLimits) UnmarshalJSON(data []byte) error {
	type plain ChannelLimits
	var parsed plain
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&parsed); err != nil || parsed == nil {
		return ErrInvalidPolicy
	}
	*limits = ChannelLimits(parsed)
	return nil
}

func (limits ChannelLimits) valid() bool {
	if len(limits) != len(digitalChannels) {
		return false
	}
	for _, channel := range digitalChannels {
		rule := limits[channel]
		if rule.Ready == nil || rule.Max < 1 || rule.Max > 4 {
			return false
		}
	}
	return true
}

// Read only a complete, validated policy. Database errors never mean that
// all channels are enabled.
func (limits *ChannelLimits) Scan(src any) error {
	raw, ok := src.([]byte)
	if !ok || json.Unmarshal(raw, limits) != nil || !limits.valid() {
		return errors.New("invalid stored channel limits")
	}
	return nil
}

type QueuePriority struct {
	Revision        int64            `json:"revision"`
	RequiredSkill   string           `json:"requiredSkill"`
	OverflowSeconds int              `json:"overflowSeconds"`
	Members         []MemberPriority `json:"members"`
	OfferedSeconds  map[string]int   `json:"offeredSeconds"`
}

type PriorityChange struct {
	Revision        int64           `json:"revision"`
	RequiredSkill   *string         `json:"requiredSkill"`
	OverflowSeconds *int            `json:"overflowSeconds"`
	Member          *MemberPriority `json:"member,omitempty"`
}

func validRoutingSkills(skills []string) bool {
	if skills == nil || len(skills) > maxRoutingSkills {
		return false
	}
	for i, skill := range skills {
		if !routingSkill.MatchString(skill) || slices.Contains(skills[:i], skill) {
			return false
		}
	}
	return true
}

var (
	ErrInvalidPolicy = errors.New("check the queue policy, member, skills, priority and overflow delay. Set readiness and a limit of 1 to 4 for every digital channel")
	ErrPendingOffer  = errors.New("the change would invalidate a pending offer. Wait until the offer is resolved, then reload")
)

func checkPolicyActor(ctx context.Context, tx *sql.Tx, actor CampaignActor) error {
	var allowed bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM v2_identity.campaign_access($1,$2))", actor.User, actor.Session[:]).Scan(&allowed)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrCampaignAccess
	}
	return nil
}

func (s *Store) QueuePriority(ctx context.Context, actor CampaignActor, queue string) (QueuePriority, error) {
	tenant := actor.Tenant
	if !uuidPattern.MatchString(queue) {
		return QueuePriority{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (QueuePriority, error) {
		if err := checkPolicyActor(ctx, tx, actor); err != nil {
			return QueuePriority{}, err
		}
		return readPriority(ctx, tx, tenant, queue)
	})
}

func readPriority(ctx context.Context, tx *sql.Tx, tenant, queue string) (QueuePriority, error) {
	var out QueuePriority
	err := tx.QueryRowContext(ctx, `SELECT policy_revision,required_skill,overflow_seconds
 FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2`, tenant, queue).Scan(&out.Revision, &out.RequiredSkill, &out.OverflowSeconds)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT m.agent_id,array_to_json(m.routing_skills),m.reserve_agent,m.slot_enabled,m.dispatch_priority,
 coalesce(a.digital_max,1),coalesce(a.capacity_revision,1),coalesce(a.channel_limits,v2_routing.default_channel_limits())
 FROM v2_routing.queue_members m JOIN v2_identity.users u ON u.tenant_id=m.tenant_id AND u.id=m.agent_id
 LEFT JOIN v2_routing.agent_state a ON a.tenant_id=m.tenant_id AND a.agent_id=m.agent_id
 WHERE m.tenant_id=$1 AND m.queue_id=$2 AND u.active AND u.role='agent'
 ORDER BY m.agent_id LIMIT $3`, tenant, queue, maxMembershipCandidates+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Members = []MemberPriority{}
	for rows.Next() {
		if len(out.Members) >= maxMembershipCandidates {
			return out, ErrMatcherUnavailable
		}
		var m MemberPriority
		var raw []byte
		if err = rows.Scan(&m.AgentID, &raw, &m.Reserve, &m.Slot, &m.Priority, &m.DigitalMax, &m.CapacityRevision, &m.ChannelLimits); err != nil {
			return out, err
		}
		if err = json.Unmarshal(raw, &m.Skills); err != nil {
			return out, err
		}
		out.Members = append(out.Members, m)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	// The youngest open offer is the binding reserve-delay constraint.
	pending, err := tx.QueryContext(ctx, `SELECT assigned_agent_id,greatest(0,floor(extract(epoch FROM transaction_timestamp()-max(enqueued_at))))::bigint
 FROM v2_routing.interactions WHERE tenant_id=$1 AND queue_id=$2 AND state IN ('offered','callback_offered','callback_reserved')
 GROUP BY assigned_agent_id LIMIT $3`, tenant, queue, maxMembershipCandidates+1)
	if err != nil {
		return out, err
	}
	defer pending.Close()
	out.OfferedSeconds = make(map[string]int)
	for pending.Next() {
		var agent string
		var age int
		if err = pending.Scan(&agent, &age); err != nil {
			return out, err
		}
		out.OfferedSeconds[agent] = age
	}
	return out, pending.Err()
}

func (s *Store) ChangePriority(ctx context.Context, actor CampaignActor, queue string, in PriorityChange) (QueuePriority, error) {
	tenant := actor.Tenant
	if !uuidPattern.MatchString(queue) {
		return QueuePriority{}, ErrNotFound
	}
	if in.Revision < 1 || in.RequiredSkill == nil || *in.RequiredSkill != "" && !routingSkill.MatchString(*in.RequiredSkill) ||
		in.OverflowSeconds == nil || *in.OverflowSeconds < 0 || *in.OverflowSeconds > maxOverflowSeconds {
		return QueuePriority{}, ErrInvalidPolicy
	}
	if m := in.Member; m != nil && (!uuidPattern.MatchString(m.AgentID) || !validRoutingSkills(m.Skills) ||
		m.Slot == nil || m.Reserve == nil || m.Priority == nil || *m.Priority < 0 || *m.Priority > maxDispatchPriority ||
		(m.DigitalMax == nil) != (m.CapacityRevision == nil) ||
		m.ChannelLimits != nil && (m.DigitalMax == nil || !m.ChannelLimits.valid()) ||
		m.DigitalMax != nil && (*m.DigitalMax < 1 || *m.DigitalMax > 4 || *m.CapacityRevision < 1)) {
		return QueuePriority{}, ErrInvalidPolicy
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (QueuePriority, error) {
		var empty QueuePriority
		if err := checkPolicyActor(ctx, tx, actor); err != nil {
			return empty, err
		}
		var rev int64
		err := tx.QueryRowContext(ctx, `SELECT policy_revision FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2 FOR UPDATE`, tenant, queue).Scan(&rev)
		if errors.Is(err, sql.ErrNoRows) {
			return empty, ErrNotFound
		}
		if err != nil {
			return empty, err
		}
		if rev != in.Revision {
			return empty, ErrConflict
		}
		if m := in.Member; m != nil {
			result, err := tx.ExecContext(ctx, `UPDATE v2_routing.queue_members m
 SET routing_skills=$4::text[],reserve_agent=$5,slot_enabled=$6,dispatch_priority=$7
 WHERE m.tenant_id=$1 AND m.queue_id=$2 AND m.agent_id=$3
 AND EXISTS(SELECT FROM v2_identity.users u WHERE u.tenant_id=m.tenant_id AND u.id=m.agent_id AND u.active AND u.role='agent')`,
				tenant, queue, m.AgentID, m.Skills, *m.Reserve, *m.Slot, *m.Priority)
			if err != nil {
				return empty, err
			}
			if n, err := result.RowsAffected(); err != nil {
				return empty, err
			} else if n != 1 {
				return empty, ErrNotFound
			}
			// A capacity edit in any other queue invalidates this member's
			// stale revision. Legacy requests never overwrite that setting.
			if m.DigitalMax != nil {
				if _, err := tx.ExecContext(ctx, `INSERT INTO v2_routing.agent_state (tenant_id,agent_id,available)
 VALUES ($1,$2,false) ON CONFLICT DO NOTHING`, tenant, m.AgentID); err != nil {
					return empty, err
				}
				var current int64
				if err := tx.QueryRowContext(ctx, `SELECT capacity_revision FROM v2_routing.agent_state
 WHERE tenant_id=$1 AND agent_id=$2 FOR UPDATE`, tenant, m.AgentID).Scan(&current); err != nil {
					return empty, err
				}
				if current != *m.CapacityRevision {
					return empty, ErrConflict
				}
				var limits []byte
				if m.ChannelLimits != nil {
					limits, err = json.Marshal(m.ChannelLimits)
					if err != nil {
						return empty, err
					}
				}
				if _, err := tx.ExecContext(ctx, `UPDATE v2_routing.agent_state
 SET digital_max=$3,channel_limits=coalesce($4::jsonb,channel_limits),capacity_revision=capacity_revision+1
 WHERE tenant_id=$1 AND agent_id=$2 AND (digital_max<>$3 OR channel_limits<>$4::jsonb)`,
					tenant, m.AgentID, *m.DigitalMax, limits); err != nil {
					return empty, err
				}
			}
		}
		if _, err = tx.ExecContext(ctx, `UPDATE v2_routing.queues SET policy_revision=policy_revision+1,required_skill=$3,overflow_seconds=$4
 WHERE tenant_id=$1 AND id=$2`, tenant, queue, *in.RequiredSkill, *in.OverflowSeconds); err != nil {
			return empty, err
		}

		// Evaluate the resulting policy while the tenant fence still excludes
		// offer creation or acceptance. Never take an active call away.
		var blocked bool
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_routing.interactions i
 JOIN v2_routing.queues q ON q.tenant_id=i.tenant_id AND q.id=i.queue_id
 WHERE i.tenant_id=$1 AND i.queue_id=$2 AND i.state IN ('offered','callback_offered','callback_reserved')
 AND NOT EXISTS (SELECT FROM v2_routing.queue_members m
 WHERE m.tenant_id=i.tenant_id AND m.queue_id=i.queue_id AND m.agent_id=i.assigned_agent_id AND `+eligibleMembership+`))`, tenant, queue).Scan(&blocked)
		if err != nil {
			return empty, err
		}
		if blocked {
			return empty, ErrPendingOffer
		}
		return readPriority(ctx, tx, tenant, queue)
	})
}
