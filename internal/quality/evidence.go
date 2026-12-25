package quality

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"time"
)

type Item struct {
	InteractionID string    `json:"interactionId"`
	QueueID       string    `json:"queueId"`
	CompletedAt   time.Time `json:"completedAt"`
	Graded        bool      `json:"graded"`
	OpenDispute   bool      `json:"openDispute,omitempty"`
}

type Message struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"createdAt"`
}

type Evidence struct {
	ReviewUnavailable   bool        `json:"reviewUnavailable,omitempty"`
	CalibrationRequired bool        `json:"calibrationRequired,omitempty"`
	InteractionID       string      `json:"interactionId"`
	Messages            []Message   `json:"messages"`
	Evaluation          *Evaluation `json:"evaluation,omitempty"`
}

type Evaluation struct {
	InteractionID string          `json:"interactionId"`
	ScorecardID   string          `json:"scorecardId"`
	Version       int64           `json:"version"`
	Answers       map[string]bool `json:"answers"`
	Earned        int             `json:"earned"`
	Possible      int             `json:"possible"`
	Score         float64         `json:"score"`
	CreatedAt     time.Time       `json:"createdAt"`
}

const completedSource = ` FROM v2_routing.interactions AS work
	JOIN v2_routing.outbox AS done ON done.tenant_id = work.tenant_id AND done.interaction_id = work.id
		AND done.revision = work.revision AND done.event_kind = 'interaction.completed' AND done.agent_id=work.assigned_agent_id
	JOIN v2_chat.threads AS thread ON thread.tenant_id = work.tenant_id AND thread.interaction_id = work.id
		AND work.external_id='chat:'||thread.id::text`

func activeParticipant(ctx context.Context, tx *sql.Tx, tenant, user, role string) (bool, error) {
	var active bool
	err := tx.QueryRowContext(ctx, "SELECT v2_quality.lock_participant($1,$2,$3)", tenant, user, role).Scan(&active)
	return active, err
}

func (s *Store) Queue(ctx context.Context, a Actor) ([]Item, error) {
	tenant := a.TenantID
	return tenantTx(ctx, s.db, a, func(tx *sql.Tx) ([]Item, error) {
		// Keep an older dispute reachable even after another hundred chats.
		// Only its primary reviewer needs to know it is waiting for a ruling.
		rows, err := tx.QueryContext(ctx, `SELECT work.id,work.queue_id,done.occurred_at,graded.interaction_id IS NOT NULL,
			coalesce(graded.reviewer_id=$2 AND EXISTS (SELECT FROM v2_quality.feedback f
				WHERE f.tenant_id=work.tenant_id AND f.interaction_id=work.id AND f.action='dispute')
				AND NOT EXISTS (SELECT FROM v2_quality.feedback f WHERE f.tenant_id=work.tenant_id
					AND f.interaction_id=work.id AND f.action IN ('accept','uphold','withdraw')),false) AS open_dispute`+completedSource+
			` LEFT JOIN v2_quality.evaluations AS graded ON graded.tenant_id = work.tenant_id AND graded.interaction_id = work.id
			WHERE work.tenant_id = $1 ORDER BY open_dispute DESC,done.occurred_at DESC,work.id DESC LIMIT 100`, tenant, a.UserID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := make([]Item, 0)
		for rows.Next() {
			var item Item
			if err := rows.Scan(&item.InteractionID, &item.QueueID, &item.CompletedAt, &item.Graded, &item.OpenDispute); err != nil {
				return nil, err
			}
			item.CompletedAt = item.CompletedAt.UTC()
			items = append(items, item)
		}
		return items, rows.Err()
	})
}

func completedChat(ctx context.Context, tx *sql.Tx, tenant, interaction string) (thread, handler string, err error) {
	var locked bool
	if err = tx.QueryRowContext(ctx, "SELECT v2_quality.lock_chat($1,$2)", tenant, interaction).Scan(&locked); err != nil {
		return
	}
	if !locked {
		return "", "", ErrNotFound
	}
	err = tx.QueryRowContext(ctx, `SELECT thread.id,work.assigned_agent_id`+completedSource+
		` WHERE work.tenant_id = $1 AND work.id = $2`, tenant, interaction).Scan(&thread, &handler)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

func readTranscript(ctx context.Context, tx *sql.Tx, tenant, thread string) ([]Message, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,author,body,created_at FROM v2_chat.messages
		WHERE tenant_id = $1 AND thread_id = $2 ORDER BY ordinal LIMIT 200`, tenant, thread)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := make([]Message, 0)
	for rows.Next() {
		var message Message
		if err := rows.Scan(&message.ID, &message.Author, &message.Text, &message.CreatedAt); err != nil {
			return nil, err
		}
		message.CreatedAt = message.CreatedAt.UTC()
		messages = append(messages, message)
	}
	return messages, rows.Err()
}

func (s *Store) Evidence(ctx context.Context, a Actor, interaction string) (Evidence, error) {
	tenant, actor := a.TenantID, a.UserID
	if !uuidPattern.MatchString(interaction) || !uuidPattern.MatchString(actor) {
		return Evidence{}, ErrNotFound
	}
	return tenantTx(ctx, s.db, a, func(tx *sql.Tx) (Evidence, error) {
		thread, handler, err := completedChat(ctx, tx, tenant, interaction)
		if err != nil {
			return Evidence{}, err
		}
		if handler == actor {
			return Evidence{}, ErrNotFound
		}
		messages, err := readTranscript(ctx, tx, tenant, thread)
		if err != nil {
			return Evidence{}, err
		}
		evaluation, reviewer, err := findEvaluation(ctx, tx, tenant, interaction)
		if err != nil {
			return Evidence{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO v2_quality.evidence_audit (tenant_id,reviewer_id,interaction_id)
			VALUES ($1,$2,$3)`, tenant, actor, interaction); err != nil {
			return Evidence{}, err
		}
		// tenantTx commits the append-only audit before handing messages back to HTTP.
		// A second reviewer can inspect the transcript without seeing the primary
		// submission, even through this older route.
		blind := evaluation != nil && reviewer != actor
		active, err := activeParticipant(ctx, tx, tenant, handler, "agent")
		if err != nil {
			return Evidence{}, err
		}
		unavailable := evaluation == nil && !active
		if blind {
			evaluation = nil
		}
		return Evidence{InteractionID: interaction, Messages: messages, Evaluation: evaluation, CalibrationRequired: blind, ReviewUnavailable: unavailable}, nil
	})
}

func displayScore(earned, possible int) float64 {
	hundredths := (10000*earned + possible/2) / possible
	return float64(hundredths) / 100
}

func findEvaluation(ctx context.Context, tx *sql.Tx, tenant, interaction string) (*Evaluation, string, error) {
	var item Evaluation
	var reviewer string
	var encoded []byte
	err := tx.QueryRowContext(ctx, `SELECT interaction_id,scorecard_id,version,reviewer_id,answers,earned,possible,created_at
		FROM v2_quality.evaluations WHERE tenant_id = $1 AND interaction_id = $2`, tenant, interaction).
		Scan(&item.InteractionID, &item.ScorecardID, &item.Version, &reviewer, &encoded, &item.Earned, &item.Possible, &item.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	if err := json.Unmarshal(encoded, &item.Answers); err != nil {
		return nil, "", err
	}
	item.Score = displayScore(item.Earned, item.Possible)
	item.CreatedAt = item.CreatedAt.UTC()
	return &item, reviewer, nil
}

func normalizeAnswers(input map[string]*bool) (map[string]bool, error) {
	if len(input) < 1 || len(input) > maxQuestions {
		return nil, ErrInput
	}
	answers := make(map[string]bool, len(input))
	for id, value := range input {
		if !questionID.MatchString(id) || value == nil {
			return nil, ErrInput
		}
		answers[id] = *value
	}
	return answers, nil
}

func totalPoints(revision Revision, answers map[string]bool) (earned, possible int, err error) {
	if len(revision.Questions) != len(answers) {
		return 0, 0, ErrInput
	}
	for _, question := range revision.Questions {
		value, exists := answers[question.ID]
		if !exists || question.Weight < 1 || question.Weight > 100 {
			return 0, 0, ErrInput
		}
		possible += question.Weight
		if value {
			earned += question.Weight
		}
	}
	return earned, possible, nil
}

func replayEvaluation(existing *Evaluation, reviewer, actor, scorecardID string, version int64, answers map[string]bool) (Evaluation, error) {
	if existing == nil || reviewer != actor || existing.ScorecardID != scorecardID || existing.Version != version || !maps.Equal(existing.Answers, answers) {
		return Evaluation{}, ErrConflict
	}
	return *existing, nil
}

func (s *Store) Evaluate(ctx context.Context, a Actor, interaction, scorecardID string, version int64, input map[string]*bool) (Evaluation, error) {
	tenant, actor := a.TenantID, a.UserID
	if !uuidPattern.MatchString(interaction) || !uuidPattern.MatchString(scorecardID) || !uuidPattern.MatchString(actor) || version < 1 {
		return Evaluation{}, ErrNotFound
	}
	answers, err := normalizeAnswers(input)
	if err != nil {
		return Evaluation{}, err
	}
	return tenantTx(ctx, s.db, a, func(tx *sql.Tx) (Evaluation, error) {
		_, handler, err := completedChat(ctx, tx, tenant, interaction)
		if err != nil {
			return Evaluation{}, err
		}
		if handler == actor {
			return Evaluation{}, ErrConflict
		}
		existing, reviewer, err := findEvaluation(ctx, tx, tenant, interaction)
		if err != nil {
			return Evaluation{}, err
		}
		if existing != nil {
			return replayEvaluation(existing, reviewer, actor, scorecardID, version, answers)
		}
		active, err := activeParticipant(ctx, tx, tenant, handler, "agent")
		if err != nil {
			return Evaluation{}, err
		}
		if !active {
			return Evaluation{}, ErrConflict
		}
		revision, err := findRevision(ctx, tx, tenant, scorecardID, version)
		if err != nil {
			return Evaluation{}, err
		}
		earned, possible, err := totalPoints(revision, answers)
		if err != nil {
			return Evaluation{}, err
		}
		encoded, err := json.Marshal(answers)
		if err != nil {
			return Evaluation{}, err
		}
		result := Evaluation{InteractionID: interaction, ScorecardID: scorecardID, Version: version,
			Answers: answers, Earned: earned, Possible: possible, Score: displayScore(earned, possible)}
		err = tx.QueryRowContext(ctx, `INSERT INTO v2_quality.evaluations
			(tenant_id,interaction_id,scorecard_id,version,reviewer_id,answers,earned,possible)
			VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7,$8) ON CONFLICT DO NOTHING RETURNING created_at`,
			tenant, interaction, scorecardID, version, actor, string(encoded), earned, possible).Scan(&result.CreatedAt)
		if errors.Is(err, sql.ErrNoRows) {
			existing, reviewer, err := findEvaluation(ctx, tx, tenant, interaction)
			if err != nil {
				return Evaluation{}, err
			}
			return replayEvaluation(existing, reviewer, actor, scorecardID, version, answers)
		}
		if err != nil {
			return Evaluation{}, err
		}
		result.CreatedAt = result.CreatedAt.UTC()
		return result, nil
	})
}
