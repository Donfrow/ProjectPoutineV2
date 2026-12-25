package quality

import (
	"errors"
	"slices"
	"time"

	rec "projectpoutinev2/internal/recordingevidence"
)

type Coaching struct {
	State, Plan, FollowUp                   string
	AssignedAt, AcknowledgedAt, CompletedAt time.Time
}

func (v *RecordingReview) coach(actor rec.Session, p ReviewRights, c ReviewCommand, now time.Time) error {
	if c.Action == "acknowledge" {
		if actor.Role != rec.Agent || actor.UserID != v.AgentID || !p.ViewOwn {
			return ErrNotFound
		}
	} else if actor.Role != rec.Quality || actor.UserID != v.EvaluatorID || !p.Coach {
		return ErrNotFound
	}
	if !v.Submitted || !v.Shared || v.Dispute == "open" || v.Dispute == "accepted" {
		return ErrConflict
	}
	step := &v.Coaching
	switch c.Action {
	case "coach":
		if step.State != "" {
			return ErrConflict
		}
		if !validText(c.Note, 1000) {
			return ErrInput
		}
		step.Plan, step.State, step.AssignedAt = c.Note, "assigned", now.UTC()
	case "acknowledge":
		if step.State != "assigned" || now.Before(step.AssignedAt) {
			return ErrConflict
		}
		step.State, step.AcknowledgedAt = "acknowledged", now.UTC()
	case "follow-up":
		if step.State != "acknowledged" || now.Before(step.AcknowledgedAt) {
			return ErrConflict
		}
		if !validText(c.Note, 1000) {
			return ErrInput
		}
		step.FollowUp, step.State, step.CompletedAt = c.Note, "completed", now.UTC()
	default:
		return ErrInput
	}
	return nil
}

type Calibration struct {
	Version          int64
	Submissions      int
	Minimum, Maximum float64
	Disagreements    []string
}

// Calibrate compares independent submissions on one segment and form version.
// Neither identities, raw answers nor appeal notes leave this projection.
// A fresh recording grant is required even if a shared review remains readable.
func (r *RecordingReviews) Calibrate(req rec.Request, card string, version int64) (Calibration, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out Calibration
	if !uuidPattern.MatchString(card) || version <= 0 {
		return out, ErrInput
	}
	err := r.owner.WithReview(req, func(actor rec.Session, seg rec.Segment, now time.Time) error {
		if actor.Role != rec.Quality || !r.permissions[req].Calibrate {
			return ErrNotFound
		}
		s, err := r.load(actor.TenantID)
		if err != nil {
			return err
		}
		if version > int64(len(s.Cards[card])) {
			return ErrNotFound
		}
		form := s.Cards[card][version-1]
		if _, err = encodeQuestions(form.Questions); err != nil || form.Number != version {
			return ErrNotFound
		}
		seen := map[string]bool{}
		yes := map[string]int{}
		out = Calibration{Version: version, Minimum: 100, Disagreements: []string{}}
		for _, v := range s.Reviews {
			if v.Scope != seg.Scope || v.CardID != card || v.Form.Number != version || !v.Submitted || v.Dispute == "open" || v.Dispute == "accepted" {
				continue
			}
			earned, total, err := totalPoints(form, v.Answers)
			if err != nil || !slices.Equal(v.Form.Questions, form.Questions) || v.QueueID != seg.OriginalQueueID || v.AgentID != seg.AgentID || v.SubmittedAt.Before(seg.EndedAt) || v.SubmittedAt.After(now) || seen[v.EvaluatorID] || !uuidPattern.MatchString(v.EvaluatorID) || v.Score != displayScore(earned, total) {
				return ErrNotFound
			}
			seen[v.EvaluatorID] = true
			out.Minimum = min(out.Minimum, v.Score)
			out.Maximum = max(out.Maximum, v.Score)
			for id, answer := range v.Answers {
				if answer {
					yes[id]++
				}
			}
		}
		out.Submissions = len(seen)
		if out.Submissions < 2 {
			return ErrConflict
		}
		for _, q := range form.Questions {
			if yes[q.ID] > 0 && yes[q.ID] < out.Submissions {
				out.Disagreements = append(out.Disagreements, q.ID)
			}
		}
		if len(s.Events) >= 10000 {
			return ErrLimit
		}
		s.Events = append(s.Events, reviewEvent{Scope: seg.Scope, ActorID: actor.UserID, SessionID: actor.ID, Action: "calibrate", CardID: card, Version: version, At: now})
		return r.save(actor.TenantID, s)
	})
	if errors.Is(err, rec.ErrUnavailable) {
		err = ErrNotFound
	}
	if err != nil {
		return Calibration{}, err
	}
	return out, nil
}
