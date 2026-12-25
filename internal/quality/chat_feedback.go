package quality

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"
)

// Revision 1 represents the immutable primary submission. Each transition
// consumes exactly one version. No request can name an agent or an evaluator.
type FeedbackCommand struct {
	Action           string           `json:"action"`
	ExpectedRevision int              `json:"expectedRevision"`
	Answers          map[string]*bool `json:"answers,omitempty"`
	Note             string           `json:"note,omitempty"`
}

type FeedbackStep struct {
	Action string    `json:"action"`
	Note   string    `json:"note,omitempty"`
	At     time.Time `json:"at"`
}

type CalibrationSummary struct {
	Primary     float64  `json:"primary"`
	Independent float64  `json:"independent"`
	Differences []string `json:"differences"`
}

type ChatFeedback struct {
	Blocked       string              `json:"blocked,omitempty"`
	InteractionID string              `json:"interactionId"`
	Revision      int                 `json:"revision"`
	Actions       []string            `json:"actions"`
	NoteLimit     int                 `json:"noteLimit"`
	Form          Revision            `json:"form"`
	Calibration   *CalibrationSummary `json:"calibration,omitempty"`
	Evaluation    *Evaluation         `json:"evaluation,omitempty"`
	History       []FeedbackStep      `json:"history,omitempty"`
}

type SharedChat struct {
	InteractionID string    `json:"interactionId"`
	SharedAt      time.Time `json:"sharedAt"`
	Status        string    `json:"status"`
}

func (s *Store) Shared(ctx context.Context, a Actor) ([]SharedChat, error) {
	return scopedTx(ctx, s.db, a, "agent", func(tx *sql.Tx, _ limits) ([]SharedChat, error) {
		rows, err := tx.QueryContext(ctx, `SELECT work.id,shared.created_at,latest.action`+completedSource+`
    JOIN v2_quality.feedback shared ON shared.tenant_id=work.tenant_id AND shared.interaction_id=work.id AND shared.action='share'
    JOIN LATERAL (SELECT action FROM v2_quality.feedback f WHERE f.tenant_id=work.tenant_id AND f.interaction_id=work.id
       ORDER BY revision DESC LIMIT 1) latest ON true
    WHERE shared.tenant_id=$1 AND shared.agent_id=$2 AND work.assigned_agent_id=$2
    ORDER BY (EXISTS (SELECT FROM v2_quality.feedback plan WHERE plan.tenant_id=work.tenant_id
       AND plan.interaction_id=work.id AND plan.action='coach')
       AND NOT EXISTS (SELECT FROM v2_quality.feedback closed WHERE closed.tenant_id=work.tenant_id
       AND closed.interaction_id=work.id AND closed.action IN ('finish','accept'))) DESC,
       (latest.action='dispute') DESC,shared.created_at DESC,work.id DESC LIMIT 100`, a.TenantID, a.UserID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []SharedChat{}
		for rows.Next() {
			var item SharedChat
			if err := rows.Scan(&item.InteractionID, &item.SharedAt, &item.Status); err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		return out, rows.Err()
	})
}

type event struct {
	FeedbackStep
	actor   string
	answers map[string]bool
}
type chatCase struct {
	blocked          string
	handler, primary string
	card             Revision
	grade            *Evaluation
	events           []event
}

func loadChatCase(ctx context.Context, tx *sql.Tx, a Actor, id string, l limits) (chatCase, error) {
	var c chatCase
	// Serialize reviewers across processes, including when no feedback row exists.
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,7146))`, a.TenantID+":"+id); err != nil {
		return c, err
	}
	_, agent, err := completedChat(ctx, tx, a.TenantID, id)
	if err != nil {
		return c, err
	}
	if (agent == a.UserID) != (a.Role == "agent") {
		return c, ErrNotFound
	}
	c.handler = agent
	c.grade, c.primary, err = findEvaluation(ctx, tx, a.TenantID, id)
	if err != nil {
		return c, err
	}
	if c.grade == nil || agent == c.primary {
		return c, ErrNotFound
	}
	c.card, err = findRevision(ctx, tx, a.TenantID, c.grade.ScorecardID, c.grade.Version)
	if err != nil {
		return c, err
	}
	if earned, possible, e := totalPoints(c.card, c.grade.Answers); e != nil || earned != c.grade.Earned || possible != c.grade.Possible {
		return c, ErrNotFound
	}
	rows, err := tx.QueryContext(ctx, `SELECT revision,agent_id,actor_id,action,note,answers,created_at FROM v2_quality.feedback
  WHERE tenant_id=$1 AND interaction_id=$2 ORDER BY revision`, a.TenantID, id)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var e event
		var revision int
		var savedAgent string
		var raw []byte
		if err := rows.Scan(&revision, &savedAgent, &e.actor, &e.Action, &e.Note, &raw, &e.At); err != nil {
			return c, err
		}
		if revision != len(c.events)+1 || savedAgent != agent {
			return c, ErrNotFound
		}
		if e.Action == "calibrate" {
			if err := json.Unmarshal(raw, &e.answers); err != nil {
				return c, err
			}
			if _, _, err := totalPoints(c.card, e.answers); err != nil {
				return c, ErrNotFound
			}
		}
		role := "quality"
		if e.actor == agent {
			role = "agent"
		}
		if !slices.Contains(c.actions(Actor{Role: role, UserID: e.actor}), e.Action) {
			return c, ErrNotFound
		}
		c.events = append(c.events, e)
	}
	if err := rows.Err(); err != nil {
		return c, err
	}
	if a.Role == "agent" && !c.has("share") {
		return c, ErrNotFound
	}
	for role, user := range map[string]string{"quality": c.primary, "agent": c.handler} {
		active, err := activeParticipant(ctx, tx, a.TenantID, user, role)
		if err != nil {
			return c, err
		}
		if !active {
			c.blocked = "participant"
			return c, nil
		}
	}
	if slices.Contains(c.actions(a), "coach") {
		// The same limit guards both the UI action and the write, including
		// concurrent assignments on other evaluations of this agent.
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,7147))", a.TenantID+":"+c.handler); err != nil {
			return c, err
		}
		var open int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_quality.feedback f WHERE f.tenant_id=$1 AND f.agent_id=$2 AND f.action='coach'
			AND NOT EXISTS(SELECT FROM v2_quality.feedback closed WHERE closed.tenant_id=f.tenant_id AND closed.interaction_id=f.interaction_id
			AND closed.action IN ('finish','accept'))`, a.TenantID, c.handler).Scan(&open); err != nil {
			return c, err
		}
		if open >= l.coaching {
			c.blocked = "capacity"
		}
	}
	return c, nil
}

func (c chatCase) has(action string) bool {
	return slices.ContainsFunc(c.events, func(e event) bool { return e.Action == action })
}

func (c chatCase) actions(a Actor) []string {
	out := []string{}
	if c.blocked != "" {
		return out
	}
	primary := a.UserID == c.primary && a.Role == "quality"
	agent := a.UserID == c.handler && a.Role == "agent"
	switch {
	case !c.has("calibrate"):
		if a.Role == "quality" && !primary && a.UserID != c.handler {
			return []string{"calibrate"}
		}
	case !c.has("share"):
		if primary {
			return []string{"share"}
		}
	case c.has("accept"):
		return out
	case c.has("dispute") && !c.has("uphold") && !c.has("withdraw"):
		if primary {
			return []string{"uphold", "accept"}
		}
		if agent {
			return []string{"withdraw"}
		}
	default:
		if agent && !c.has("dispute") {
			out = append(out, "dispute")
		}
		if primary && !c.has("coach") {
			out = append(out, "coach")
		}
		if agent && c.has("coach") && !c.has("finish") {
			if c.has("acknowledge") {
				out = append(out, "finish")
			} else {
				out = append(out, "acknowledge")
			}
		}
	}
	return out
}

func (c chatCase) view(a Actor, limit int) ChatFeedback {
	out := ChatFeedback{InteractionID: c.grade.InteractionID, Revision: len(c.events) + 1, Form: c.card, NoteLimit: limit, Actions: c.actions(a)}
	out.Blocked = c.blocked
	if a.Role == "agent" {
		out.Evaluation = c.grade
	}
	for _, e := range c.events {
		if e.Action == "calibrate" {
			if a.Role == "quality" && (a.UserID == c.primary || a.UserID == e.actor) {
				earned, possible, _ := totalPoints(c.card, e.answers)
				summary := &CalibrationSummary{Primary: c.grade.Score, Independent: displayScore(earned, possible), Differences: []string{}}
				for _, q := range c.card.Questions {
					if e.answers[q.ID] != c.grade.Answers[q.ID] {
						summary.Differences = append(summary.Differences, q.ID)
					}
				}
				out.Calibration = summary
			}
		} else if a.UserID == c.primary || a.Role == "agent" {
			out.History = append(out.History, e.FeedbackStep)
		}
	}
	return out
}

func (c chatCase) transition(ctx context.Context, tx *sql.Tx, a Actor, l limits, cmd FeedbackCommand) error {
	var answers map[string]bool
	var encoded any
	if cmd.Action == "calibrate" {
		var err error
		answers, err = normalizeAnswers(cmd.Answers)
		if err != nil {
			return err
		}
		if _, _, err = totalPoints(c.card, answers); err != nil {
			return err
		}
		raw, err := json.Marshal(answers)
		if err != nil {
			return err
		}
		encoded = string(raw)
	} else if cmd.Answers != nil {
		return ErrInput
	}
	switch cmd.Action {
	case "dispute", "accept", "uphold", "coach", "finish":
		if !validText(cmd.Note, 1000) {
			return ErrInput
		}
	case "calibrate", "share", "acknowledge", "withdraw":
		if cmd.Note != "" {
			return ErrInput
		}
	default:
		return ErrInput
	}
	if cmd.ExpectedRevision < 1 {
		return ErrInput
	}
	if cmd.ExpectedRevision <= len(c.events) {
		prev := c.events[cmd.ExpectedRevision-1]
		if a.UserID == prev.actor && cmd.Action == prev.Action && cmd.Note == prev.Note && maps.Equal(answers, prev.answers) {
			return nil
		}
		return ErrConflict
	}
	if cmd.ExpectedRevision != len(c.events)+1 || !slices.Contains(c.actions(a), cmd.Action) {
		return ErrConflict
	}
	if cmd.Note != "" && !validText(cmd.Note, l.note) {
		return ErrInput
	}
	var at time.Time
	err := tx.QueryRowContext(ctx, `INSERT INTO v2_quality.feedback(tenant_id,interaction_id,revision,actor_id,agent_id,action,note,answers)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8::jsonb) ON CONFLICT DO NOTHING RETURNING created_at`, a.TenantID, c.grade.InteractionID, cmd.ExpectedRevision, a.UserID, c.handler, cmd.Action, cmd.Note, encoded).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	return err
}

func (s *Store) Feedback(ctx context.Context, a Actor, id string, command *FeedbackCommand) (ChatFeedback, error) {
	if !uuidPattern.MatchString(id) || (a.Role != "quality" && a.Role != "agent") {
		return ChatFeedback{}, ErrNotFound
	}
	return scopedTx(ctx, s.db, a, a.Role, func(tx *sql.Tx, l limits) (ChatFeedback, error) {
		c, err := loadChatCase(ctx, tx, a, id, l)
		if err != nil {
			return ChatFeedback{}, err
		}
		if command != nil {
			if err := c.transition(ctx, tx, a, l, *command); err != nil {
				return ChatFeedback{}, err
			}
			c, err = loadChatCase(ctx, tx, a, id, l)
			if err != nil {
				return ChatFeedback{}, err
			}
		}
		return c.view(a, min(l.note, 1000)), nil
	})
}
