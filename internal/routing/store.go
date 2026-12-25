package routing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrConflict           = errors.New("routing action conflicts with current state")
	ErrNotFound           = errors.New("routing item not found")
	ErrMatcherUnavailable = errors.New("candidate matching is temporarily unavailable")
	uuidPattern           = regexp.MustCompile(`(?i)^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
)

const (
	interactionFields = `id, queue_id, subject, state, revision, offer_expires_at, voice_deadline, voice_can_answer, voice_end_pending, voice_browser_media, work_kind`
	maxLiveWork       = 1000
	matchBatch        = 16
)

type Queue struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Interaction struct {
	ID                   string       `json:"id"`
	QueueID              string       `json:"queueId"`
	Subject              string       `json:"subject"`
	State                string       `json:"state"`
	Revision             int64        `json:"revision"`
	OfferExpiresAt       *time.Time   `json:"offerExpiresAt"`
	Disposition          *Disposition `json:"disposition,omitempty"`
	Channel              string       `json:"channel,omitempty"`
	VoiceCanAnswer       bool         `json:"voiceCanAnswer,omitempty"`
	VoiceSurvey          bool         `json:"voiceSurvey,omitempty"`
	VoiceConnectDeadline *time.Time   `json:"voiceConnectDeadline,omitempty"`
	VoiceEndPending      bool         `json:"voiceEndPending,omitempty"`
	VoiceMediaMode       string       `json:"voiceMediaMode,omitempty"`
	voiceDeadline        *time.Time
}

type AdminSnapshot struct {
	Queues         []Queue       `json:"queues"`
	Interactions   []Interaction `json:"interactions"`
	WaitingIntake  int           `json:"waitingIntake"`
	OldestIntakeID string        `json:"oldestIntakeId,omitempty"`
}

type Assignment struct {
	Work         Interaction   `json:"work"`
	Dispositions []Disposition `json:"dispositions,omitempty"`
}

type AgentSnapshot struct {
	DigitalMax       int              `json:"digitalMax"`
	ChannelLimits    ChannelLimits    `json:"channelLimits"`
	ChannelOccupied  map[string]int   `json:"channelOccupied"`
	Assignments      []Assignment     `json:"assignments,omitempty"`
	PresenceInUse    bool             `json:"presenceInUse,omitempty"`
	Presence         *Presence        `json:"presence,omitempty"`
	Available        bool             `json:"available"`
	Work             *Interaction     `json:"work"`
	CallbackOffer    *Interaction     `json:"callbackOffer,omitempty"`
	CallbackReserved bool             `json:"callbackReserved,omitempty"`
	Dispositions     []Disposition    `json:"dispositions,omitempty"`
	VoiceWithdrawal  *VoiceWithdrawal `json:"voiceWithdrawal,omitempty"`
}

type VoiceWithdrawal struct {
	InteractionID string `json:"interactionId"`
	Revision      int64  `json:"revision"`
	Reason        string `json:"reason"`
}

type Store struct {
	db                     *sql.DB
	matcher                CandidateMatcher
	requiresMatcher        bool
	requireSession         bool
	promotedBrowserIntents bool
	privateBrowserIntents  bool
}

func New(db *sql.DB) *Store { return &Store{db: db} }

func NewWithMatcher(db *sql.DB, matcher CandidateMatcher) *Store {
	return &Store{db: db, matcher: matcher, requiresMatcher: true}
}

// InTenant runs a routing operation under the transaction-scoped tenant fence.
func InTenant[T any](ctx context.Context, db *sql.DB, tenant string, work func(*sql.Tx) (T, error)) (T, error) {
	return tenantTransaction(ctx, db, tenant, false, work)
}

func tenantTransaction[T any](ctx context.Context, db *sql.DB, tenant string, try bool, work func(*sql.Tx) (T, error)) (T, error) {
	var zero T
	if !uuidPattern.MatchString(tenant) {
		return zero, ErrNotFound
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant', $1, true)`, tenant); err != nil {
		return zero, err
	}
	// All local router writers take this lock before inspecting routing state.
	if try {
		var acquired bool
		if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended(($1::uuid)::text, 963634))`, tenant).Scan(&acquired); err != nil || !acquired {
			return zero, err
		}
	} else if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(($1::uuid)::text, 963634))`, tenant); err != nil {
		return zero, err
	}
	result, err := work(tx)
	if err != nil {
		return zero, err
	}
	if err := tx.Commit(); err != nil {
		return zero, err
	}
	return result, nil
}

type scanner interface{ Scan(...any) error }

func scanInteraction(row scanner, additional ...any) (Interaction, error) {
	var interaction Interaction
	var expires, voiceDeadline sql.NullTime
	var browserMedia bool
	var kind string
	fields := []any{&interaction.ID, &interaction.QueueID, &interaction.Subject, &interaction.State, &interaction.Revision,
		&expires, &voiceDeadline, &interaction.VoiceCanAnswer, &interaction.VoiceEndPending, &browserMedia, &kind}
	err := row.Scan(append(fields, additional...)...)
	if expires.Valid {
		instant := expires.Time.UTC()
		interaction.OfferExpiresAt = &instant
	}
	if voiceDeadline.Valid {
		instant := voiceDeadline.Time.UTC()
		interaction.voiceDeadline = &instant
		interaction.Channel = "voice"
		if interaction.State == "connecting" {
			interaction.VoiceConnectDeadline = &instant
		}
	}
	if browserMedia {
		interaction.VoiceMediaMode = "browser"
	}
	if kind == "voicemail" || kind == "callback" {
		interaction.Channel = kind
	}
	return interaction, err
}

func appendEvent(ctx context.Context, tx *sql.Tx, tenant string, item Interaction, kind string, agent any) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO v2_routing.outbox (tenant_id, interaction_id, revision, event_kind, agent_id)
		VALUES ($1, $2, $3, $4, $5)`, tenant, item.ID, item.Revision, kind, agent)
	return err
}

func (s *Store) CreateQueue(ctx context.Context, tenant, name string) (Queue, error) {
	name = strings.TrimSpace(name)
	if !validText(name, 100) {
		return Queue{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (Queue, error) {
		var queue Queue
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_routing.queues (tenant_id, name) VALUES ($1, $2)
			ON CONFLICT DO NOTHING RETURNING id, name`, tenant, name).Scan(&queue.ID, &queue.Name)
		if errors.Is(err, sql.ErrNoRows) {
			return Queue{}, ErrConflict
		}
		return queue, err
	})
}

func (s *Store) AddMember(ctx context.Context, tenant, queueID, agentID string) error {
	if !uuidPattern.MatchString(queueID) || !uuidPattern.MatchString(agentID) {
		return ErrNotFound
	}
	_, err := InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (struct{}, error) {
		var canAdd bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_routing.queues WHERE tenant_id = $1 AND id = $2)
			AND EXISTS (SELECT FROM v2_identity.users WHERE tenant_id = $1 AND id = $3 AND active AND role = 'agent')`,
			tenant, queueID, agentID).Scan(&canAdd)
		if err != nil {
			return struct{}{}, err
		}
		if !canAdd {
			return struct{}{}, ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_routing.queue_members (tenant_id, queue_id, agent_id)
			VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, tenant, queueID, agentID)
		return struct{}{}, err
	})
	return err
}

func validText(value string, limit int) bool {
	return strings.TrimSpace(value) != "" && !strings.ContainsRune(value, 0) &&
		utf8.ValidString(value) && utf8.RuneCountInString(value) <= limit
}

func (s *Store) Enqueue(ctx context.Context, tenant, queueID, externalID, subject string) (Interaction, error) {
	if !uuidPattern.MatchString(queueID) {
		return Interaction{}, ErrNotFound
	}
	if !validText(externalID, 128) || !validText(subject, 256) || strings.HasPrefix(strings.ToLower(externalID), "voicemail:") ||
		strings.HasPrefix(strings.ToLower(externalID), "callback:") || strings.HasPrefix(strings.ToLower(externalID), "mailbox:") ||
		strings.HasPrefix(strings.ToLower(externalID), "whatsapp:") || strings.HasPrefix(strings.ToLower(externalID), "customapi:") {
		return Interaction{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (Interaction, error) {
		return enqueue(ctx, tx, tenant, queueID, externalID, subject, nil, false, false, "standard")
	})
}

func enqueue(ctx context.Context, tx *sql.Tx, tenant, queueID, externalID, subject string, deadline *time.Time, voiceCanAnswer, browserMedia bool, kind string) (Interaction, error) {
	existing, err := scanInteraction(tx.QueryRowContext(ctx, `SELECT `+interactionFields+`
		FROM v2_routing.interactions WHERE tenant_id = $1 AND external_id = $2`, tenant, externalID))
	if err == nil {
		if !strings.EqualFold(existing.QueueID, queueID) || existing.Subject != subject ||
			(existing.Channel == "voicemail") != (kind == "voicemail") ||
			existing.VoiceCanAnswer != voiceCanAnswer || (existing.VoiceMediaMode == "browser") != browserMedia ||
			(existing.voiceDeadline == nil) != (deadline == nil) ||
			(deadline != nil && !existing.voiceDeadline.Equal(*deadline)) {
			return Interaction{}, ErrConflict
		}
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Interaction{}, err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.interactions
		WHERE tenant_id = $1 AND state IN ('pending', 'offered', 'connecting', 'active', 'wrap_up')`, tenant).Scan(&count); err != nil {
		return Interaction{}, err
	}
	if count >= maxLiveWork {
		return Interaction{}, ErrConflict
	}
	item, err := scanInteraction(tx.QueryRowContext(ctx, `INSERT INTO v2_routing.interactions (tenant_id, queue_id, external_id, subject,
		voice_deadline, voice_can_answer, voice_browser_media,work_kind)
	SELECT tenant_id, id, $3, $4, $5, $6, $7,$8 FROM v2_routing.queues WHERE tenant_id = $1 AND id = $2
	RETURNING `+interactionFields, tenant, queueID, externalID, subject, deadline, voiceCanAnswer, browserMedia, kind))
	if errors.Is(err, sql.ErrNoRows) {
		return Interaction{}, ErrNotFound
	}
	if err != nil {
		return Interaction{}, err
	}
	return item, appendEvent(ctx, tx, tenant, item, "interaction.enqueued", nil)
}

func (s *Store) Admin(ctx context.Context, tenant string) (AdminSnapshot, error) {
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (AdminSnapshot, error) {
		out := AdminSnapshot{Queues: []Queue{}, Interactions: []Interaction{}}
		if err := expireOffers(ctx, tx, tenant); err != nil {
			return out, err
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) OVER (),id FROM v2_routing.intake_outbox
			WHERE tenant_id=$1 AND delivered_at IS NULL ORDER BY received_at,id LIMIT 1`, tenant).
			Scan(&out.WaitingIntake, &out.OldestIntakeID); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return out, err
		}
		queues, err := tx.QueryContext(ctx, `SELECT id, name FROM v2_routing.queues WHERE tenant_id = $1 ORDER BY lower(name), id LIMIT 200`, tenant)
		if err != nil {
			return out, err
		}
		defer queues.Close()
		for queues.Next() {
			var queue Queue
			if err := queues.Scan(&queue.ID, &queue.Name); err != nil {
				return out, err
			}
			out.Queues = append(out.Queues, queue)
		}
		if err := queues.Err(); err != nil {
			return out, err
		}
		interactions, err := tx.QueryContext(ctx, `SELECT i.id,i.queue_id,i.subject,i.state,i.revision,i.offer_expires_at,
			i.voice_deadline,i.voice_can_answer,i.voice_end_pending,i.voice_browser_media,i.work_kind,c.disposition_id,c.disposition_label
			FROM v2_routing.interactions AS i LEFT JOIN v2_routing.completion_receipts AS c
			ON c.tenant_id=i.tenant_id AND c.interaction_id=i.id AND i.state='completed'
			WHERE i.tenant_id = $1 ORDER BY i.enqueued_at DESC, i.id DESC LIMIT 200`, tenant)
		if err != nil {
			return out, err
		}
		defer interactions.Close()
		for interactions.Next() {
			var id, label sql.NullString
			interaction, err := scanInteraction(interactions, &id, &label)
			if err != nil {
				return out, err
			}
			if id.Valid && label.Valid {
				interaction.Disposition = &Disposition{ID: id.String, Label: label.String}
			}
			out.Interactions = append(out.Interactions, interaction)
		}
		return out, interactions.Err()
	})
}

func expireOffers(ctx context.Context, tx *sql.Tx, tenant string) error {
	if _, err := AdmitDueBookings(ctx, tx, tenant); err != nil {
		return err
	}
	if err := ExpireVoicemail(ctx, tx, tenant); err != nil {
		return err
	}
	if err := expireCallbackOffers(ctx, tx, tenant); err != nil {
		return err
	}
	if err := expireCallbackReservations(ctx, tx, tenant); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `WITH due AS (
		SELECT id, assigned_agent_id FROM v2_routing.interactions
		WHERE tenant_id = $1 AND state = 'offered' AND voice_deadline IS NULL AND offer_expires_at <= clock_timestamp()
	), expired AS (
		UPDATE v2_routing.interactions AS i
		SET state = 'pending', revision = revision + 1, assigned_agent_id = NULL, offer_expires_at = NULL
		FROM due WHERE i.tenant_id = $1 AND i.id = due.id
		RETURNING i.id, i.revision, due.assigned_agent_id
	), unavailable AS (
		UPDATE v2_routing.agent_state AS a SET available = FALSE FROM expired
		WHERE a.tenant_id = $1 AND a.agent_id = expired.assigned_agent_id
	)
	INSERT INTO v2_routing.outbox (tenant_id, interaction_id, revision, event_kind, agent_id)
	SELECT $1, id, revision, 'offer.expired', assigned_agent_id FROM expired`, tenant)
	return err
}

func (s *Store) agentSnapshot(ctx context.Context, tx *sql.Tx, tenant, agentID string) (AgentSnapshot, error) {
	var out AgentSnapshot
	presence := ""
	if s.requireSession {
		presence = " AND v2_identity.routing_session(u.id,false)"
	}
	err := tx.QueryRowContext(ctx, `SELECT COALESCE(a.available, FALSE)`+presence+`, coalesce(a.digital_max,1),
		coalesce(a.channel_limits,v2_routing.default_channel_limits())
		FROM v2_identity.users AS u LEFT JOIN v2_routing.agent_state AS a ON a.tenant_id = u.tenant_id AND a.agent_id = u.id
		WHERE u.tenant_id = $1 AND u.id = $2 AND u.role = 'agent' AND u.active`, tenant, agentID).Scan(&out.Available, &out.DigitalMax, &out.ChannelLimits)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	if fingerprint, ok := ctx.Value(snapshotSessionKey{}).([32]byte); ok && s.requireSession && out.Available {
		p, err := lease(ctx, tx, agentID, fingerprint, "read", "")
		if err != nil {
			return out, err
		}
		out.Available = p.Generation != ""
		out.PresenceInUse = !out.Available
		if out.Available {
			out.Presence = &p
		}
	}
	out.ChannelOccupied = make(map[string]int, len(digitalChannels))
	for _, channel := range digitalChannels {
		out.ChannelOccupied[channel] = 0
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+interactionFields+`,`+taskChannel+` FROM v2_routing.interactions AS i
		WHERE tenant_id = $1 AND assigned_agent_id = $2 AND state IN `+occupiedStates+`
		AND (offer_expires_at IS NULL OR offer_expires_at > clock_timestamp())
		AND (i.state<>'offered' OR `+voicemailRouteLive+`)
		AND (i.state<>'callback_offered' OR (`+callbackOfferLive+` AND `+callbackOfferOwner+`))
		ORDER BY offer_expires_at NULLS LAST,slot_number,id LIMIT 5`, tenant, agentID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var channel string
		item, err := scanInteraction(rows, &channel)
		if err != nil {
			return out, err
		}
		if len(out.Assignments) >= 4 {
			return out, ErrConflict
		}
		if item.State == "callback_reserved" || item.State == "callback_active" || item.State == "callback_wrap_up" {
			out.CallbackReserved = true
			return out, nil
		}
		if item.State == "callback_offered" {
			out.CallbackOffer = &item
			return out, nil
		}
		if item.Channel == "" {
			out.ChannelOccupied[channel]++
		}
		out.Assignments = append(out.Assignments, Assignment{Work: item})
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	for i := range out.Assignments {
		item := &out.Assignments[i]
		if item.Work.State == "wrap_up" {
			item.Dispositions, err = dispositionOptions(ctx, tx, tenant, item.Work.QueueID)
			if err != nil {
				return out, err
			}
		}
	}
	if len(out.Assignments) > 0 {
		out.Work = &out.Assignments[0].Work
		out.Dispositions = out.Assignments[0].Dispositions
		if len(out.Assignments) == 1 && (out.DigitalMax == 1 || out.Work.Channel != "") {
			out.Assignments = nil
		}
	}
	return out, nil
}

func (s *Store) Agent(ctx context.Context, tenant, agentID string) (AgentSnapshot, error) {
	return s.AgentWithVoiceWithdrawal(ctx, tenant, agentID, "")
}

func (s *Store) AgentWithVoiceWithdrawal(ctx context.Context, tenant, agentID, voiceID string) (AgentSnapshot, error) {
	if !uuidPattern.MatchString(agentID) || (voiceID != "" && !uuidPattern.MatchString(voiceID)) {
		return AgentSnapshot{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (AgentSnapshot, error) {
		if err := expireOffers(ctx, tx, tenant); err != nil {
			return AgentSnapshot{}, err
		}
		snapshot, err := s.agentSnapshot(ctx, tx, tenant, agentID)
		if err != nil || voiceID == "" {
			return snapshot, err
		}
		var notice VoiceWithdrawal
		err = tx.QueryRowContext(ctx, `SELECT i.id,i.revision,
			CASE e.event_kind WHEN 'interaction.abandoned' THEN 'caller_ended'
			                  WHEN 'interaction.voice_timed_out' THEN 'timed_out' ELSE 'unavailable' END
			FROM v2_routing.interactions i JOIN v2_routing.outbox e
			  ON e.tenant_id=i.tenant_id AND e.interaction_id=i.id AND e.revision=i.revision
			WHERE i.tenant_id=$1 AND i.id=$2 AND e.agent_id=$3 AND i.voice_deadline IS NOT NULL
			  AND e.occurred_at > clock_timestamp()-interval '2 minutes'
			  AND ((i.state='abandoned' AND e.event_kind='interaction.abandoned')
			    OR (i.state='voice_timed_out' AND e.event_kind='interaction.voice_timed_out')
			    OR (i.state='interrupted' AND e.event_kind IN ('interaction.interrupted','interaction.voice_end_unknown','interaction.voice_connect_failed')))`,
			tenant, voiceID, agentID).Scan(&notice.InteractionID, &notice.Revision, &notice.Reason)
		if errors.Is(err, sql.ErrNoRows) {
			return snapshot, nil
		}
		if err == nil {
			snapshot.VoiceWithdrawal = &notice
		}
		return snapshot, err
	})
}

func (s *Store) SetAvailable(ctx context.Context, tenant, agentID string, available bool) (AgentSnapshot, error) {
	if s.requireSession {
		return AgentSnapshot{}, ErrConflict
	}
	if !uuidPattern.MatchString(agentID) {
		return AgentSnapshot{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (AgentSnapshot, error) {
		if err := expireOffers(ctx, tx, tenant); err != nil {
			return AgentSnapshot{}, err
		}
		return s.setAvailable(ctx, tx, tenant, agentID, available, false)
	})
}

func (s *Store) setAvailable(ctx context.Context, tx *sql.Tx, tenant, agentID string, available, resetIdle bool) (AgentSnapshot, error) {
	if _, err := tx.ExecContext(ctx, `INSERT INTO v2_routing.agent_state (tenant_id, agent_id, available)
			SELECT tenant_id, id, $3 FROM v2_identity.users WHERE tenant_id = $1 AND id = $2 AND active AND role = 'agent'
			ON CONFLICT (tenant_id, agent_id) DO UPDATE SET available = EXCLUDED.available,
			idle_since = CASE WHEN EXCLUDED.available AND ($4 OR NOT v2_routing.agent_state.available)
			THEN clock_timestamp() ELSE v2_routing.agent_state.idle_since END`, tenant, agentID, available, resetIdle); err != nil {
		return AgentSnapshot{}, err
	}
	if !available {
		if err := expireCallbackOffers(ctx, tx, tenant); err != nil {
			return AgentSnapshot{}, err
		}
		if err := expireCallbackReservations(ctx, tx, tenant); err != nil {
			return AgentSnapshot{}, err
		}
	}
	return s.agentSnapshot(ctx, tx, tenant, agentID)
}

func matchOne(ctx context.Context, tx *sql.Tx, tenant string) (bool, error) {
	var offer preparedOffer
	err := tx.QueryRowContext(ctx, `SELECT i.id,i.queue_id,i.revision,candidate.agent_id FROM v2_routing.interactions AS i
		JOIN LATERAL (
			SELECT a.agent_id FROM v2_routing.queue_members AS m
			JOIN v2_routing.queues q ON q.tenant_id=m.tenant_id AND q.id=m.queue_id
			JOIN v2_routing.agent_state AS a ON a.tenant_id = m.tenant_id AND a.agent_id = m.agent_id
			JOIN v2_identity.users AS u ON u.tenant_id = a.tenant_id AND u.id = a.agent_id
			`+occupancyJoin+`
			WHERE m.tenant_id = i.tenant_id AND m.queue_id = i.queue_id AND a.available AND u.active AND u.role = 'agent'
			AND `+eligibleMembership+`
			AND `+roomForTask+`
			ORDER BY m.reserve_agent,m.dispatch_priority,a.idle_since,a.agent_id LIMIT 1
		) AS candidate ON TRUE
		WHERE i.tenant_id = $1 AND `+matchableWork+`
		ORDER BY `+matchRank+` LIMIT 1`, tenant).Scan(&offer.interaction, &offer.queue, &offer.revision, &offer.agent)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return commitCandidate(ctx, tx, tenant, offer)
}

func (s *Store) Next(ctx context.Context, tenant, agentID string) (AgentSnapshot, error) {
	if !uuidPattern.MatchString(agentID) {
		return AgentSnapshot{}, ErrNotFound
	}
	var unavailable bool
	snapshot, err := InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (AgentSnapshot, error) {
		if s.requireSession {
			if err := checkRoutingTenant(ctx, tx); err != nil {
				return AgentSnapshot{}, err
			}
		}
		if err := expireOffers(ctx, tx, tenant); err != nil {
			return AgentSnapshot{}, err
		}
		if _, err := s.agentSnapshot(ctx, tx, tenant, agentID); err != nil {
			return AgentSnapshot{}, err
		}
		if s.requiresMatcher {
			_, blocked, err := s.matchOffers(ctx, tx, tenant)
			unavailable = blocked
			if err != nil || unavailable {
				return AgentSnapshot{}, err
			}
			return s.agentSnapshot(ctx, tx, tenant, agentID)
		}
		for range matchBatch {
			matched, err := matchOne(ctx, tx, tenant)
			if err != nil {
				return AgentSnapshot{}, err
			}
			if !matched {
				break
			}
		}
		return s.agentSnapshot(ctx, tx, tenant, agentID)
	})
	if err == nil && unavailable {
		return AgentSnapshot{}, ErrMatcherUnavailable
	}
	return snapshot, err
}

type transition struct{ from, to, event string }

var transitions = map[string]transition{
	"accept":   {from: "offered", to: "active", event: "offer.accepted"},
	"decline":  {from: "offered", to: "pending", event: "offer.declined"},
	"wrap":     {from: "active", to: "wrap_up", event: "interaction.wrap_up"},
	"complete": {from: "wrap_up", to: "completed", event: "interaction.completed"},
}

func (s *Store) Transition(ctx context.Context, tenant, agentID, id, action string, revision int64) (AgentSnapshot, error) {
	return s.transition(ctx, tenant, agentID, id, action, revision, keyedCompletion{})
}

func (s *Store) transition(ctx context.Context, tenant, agentID, id, action string, revision int64, completion keyedCompletion) (AgentSnapshot, error) {
	if !uuidPattern.MatchString(id) || !uuidPattern.MatchString(agentID) {
		return AgentSnapshot{}, ErrNotFound
	}
	change, ok := transitions[action]
	if !ok || revision < 1 {
		return AgentSnapshot{}, ErrConflict
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (AgentSnapshot, error) {
		snapshot, err := s.agentSnapshot(ctx, tx, tenant, agentID)
		if err != nil {
			return AgentSnapshot{}, err
		}
		var kind string
		if err := tx.QueryRowContext(ctx, `SELECT work_kind FROM v2_routing.interactions
			WHERE tenant_id = $1 AND id = $2 AND assigned_agent_id = $3`, tenant, id, agentID).Scan(&kind); errors.Is(err, sql.ErrNoRows) {
			return AgentSnapshot{}, ErrNotFound
		} else if err != nil {
			return AgentSnapshot{}, err
		}
		if kind == "callback" {
			return AgentSnapshot{}, ErrConflict
		}
		if completion.requestID != "" {
			replayed, err := completionReplayed(ctx, tx, tenant, agentID, id, revision, completion)
			if err != nil {
				return AgentSnapshot{}, err
			}
			if replayed {
				return snapshot, nil
			}
		}
		item, err := scanInteraction(tx.QueryRowContext(ctx, `UPDATE v2_routing.interactions AS i
			SET state = $6, assigned_agent_id = CASE WHEN $6 = 'pending' THEN NULL ELSE assigned_agent_id END,
			    offer_expires_at = NULL, revision = revision + 1
			WHERE tenant_id = $1 AND id = $2 AND assigned_agent_id = $3 AND revision = $4 AND state = $5
			  AND (voice_deadline IS NULL OR $6 = 'completed')
			  AND (offer_expires_at IS NULL OR offer_expires_at > clock_timestamp())
			  AND (i.state<>'offered' OR `+voicemailRouteLive+`) RETURNING `+interactionFields,
			tenant, id, agentID, revision, change.from, change.to))
		if errors.Is(err, sql.ErrNoRows) {
			return AgentSnapshot{}, ErrConflict
		}
		if err != nil {
			return AgentSnapshot{}, err
		}
		if completion.requestID != "" {
			if err := recordCompletion(ctx, tx, tenant, agentID, item, revision, completion); err != nil {
				return AgentSnapshot{}, err
			}
		}
		if change.to == "pending" || change.to == "completed" {
			if _, err := tx.ExecContext(ctx, `UPDATE v2_routing.agent_state SET idle_since = clock_timestamp(),
				available = available AND $3 WHERE tenant_id = $1 AND agent_id = $2`, tenant, agentID, change.to == "completed"); err != nil {
				return AgentSnapshot{}, err
			}
		}
		if err := appendEvent(ctx, tx, tenant, item, change.event, agentID); err != nil {
			return AgentSnapshot{}, fmt.Errorf("record routing transition: %w", err)
		}
		return s.agentSnapshot(ctx, tx, tenant, agentID)
	})
}
