package quality

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	rec "projectpoutinev2/internal/recordingevidence"
)

// RecordingReviews is a single-writer local fixture. Its trusted adapter
// provisions recording-specific permissions. No permissions survive restart.
type RecordingReviews struct {
	mu          sync.Mutex
	owner       *rec.Owner
	dir         string
	permissions map[rec.Request]ReviewRights
}
type ReviewRights struct{ Publish, Score, Share, Resolve, Reopen, ViewOwn, Dispute, Coach, Calibrate bool }

func NewRecordingReviews(owner *rec.Owner, dir string) (*RecordingReviews, error) {
	if owner == nil || dir == "" {
		return nil, ErrInput
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &RecordingReviews{owner: owner, dir: dir, permissions: make(map[rec.Request]ReviewRights)}, nil
}

func (r *RecordingReviews) Grant(req rec.Request, rights ReviewRights) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.permissions[req] = rights
}

type ReviewCommand struct {
	CardID, EvaluatorID string
	// Publish takes the expected head number. Start pins the given version.
	Version, Expected int64
	Action            string
	Questions         []Question
	Answers           map[string]bool
	Note              string
}

type RecordingReview struct {
	Scope                                 rec.Scope
	AgentID, QueueID, EvaluatorID, CardID string
	Form                                  Revision
	Revision                              int64
	Submitted, Shared                     bool
	SubmittedAt                           time.Time
	Answers                               map[string]bool
	Score                                 float64
	Dispute, Reason, Reply                string
	Coaching                              Coaching
}

type reviewEvent struct {
	Scope                                           rec.Scope
	ActorID, SessionID, Action, CardID, EvaluatorID string
	At                                              time.Time
	Version, Revision                               int64
}

type reviewState struct {
	Cards   map[string][]Revision
	Reviews []RecordingReview
	Events  []reviewEvent
	// Preserve the original scored revision, dispute and feedback when a
	// resolution explicitly starts another scoring pass.
	Previous []RecordingReview
}

func (r *RecordingReviews) load(tenant string) (reviewState, error) {
	state := reviewState{Cards: make(map[string][]Revision)}
	raw, err := os.ReadFile(filepath.Join(r.dir, tenant+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil || json.Unmarshal(raw, &state) != nil || state.Cards == nil {
		return reviewState{}, ErrNotFound
	}
	return state, nil
}

func (r *RecordingReviews) save(tenant string, state reviewState) error {
	f, err := os.CreateTemp(r.dir, ".reviews-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(state)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); closeErr != nil {
		return closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(r.dir, tenant+".json"))
}

// Apply executes a revision-checked action against the exact recording.
// The tenant snapshot atomically replaces the prior state and actor history.
func (r *RecordingReviews) Apply(req rec.Request, c ReviewCommand) (RecordingReview, error) {
	return r.apply(req, c, nil)
}

// Projection obtains the current revision and immutable recording identity
// under the same owner locks. Only the scoped Quality viewer may project.
func (r *RecordingReviews) Projection(req rec.Request, evaluatorID, cardID string) (rec.Segment, RecordingReview, error) {
	var seg rec.Segment
	v, err := r.apply(req, ReviewCommand{Action: "view", EvaluatorID: evaluatorID, CardID: cardID}, &seg)
	if err != nil || v.Submitted == v.SubmittedAt.IsZero() || (v.Submitted && v.SubmittedAt.Before(seg.EndedAt)) {
		return rec.Segment{}, RecordingReview{}, ErrNotFound
	}
	return seg, RecordingReview{Scope: v.Scope, AgentID: v.AgentID, QueueID: v.QueueID, EvaluatorID: v.EvaluatorID,
		CardID: v.CardID, Revision: v.Revision, Submitted: v.Submitted, SubmittedAt: v.SubmittedAt, Score: v.Score}, nil
}

func (r *RecordingReviews) apply(req rec.Request, c ReviewCommand, projection *rec.Segment) (RecordingReview, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out RecordingReview
	if !uuidPattern.MatchString(c.CardID) {
		return out, ErrInput
	}
	transaction := r.owner.WithReview
	switch c.Action {
	// Reopening starts another scoring pass, which needs playable evidence.
	case "view", "dispute", "withdraw", "uphold", "accept", "coach", "acknowledge", "follow-up":
		transaction = r.owner.WithFeedback
	}
	err := transaction(req, func(actor rec.Session, seg rec.Segment, now time.Time) error {
		rights := r.permissions[req]
		state, err := r.load(actor.TenantID)
		if err != nil {
			return err
		}
		event := reviewEvent{Scope: req.Scope, ActorID: actor.UserID, SessionID: actor.ID, Action: c.Action, CardID: c.CardID, At: now}
		versions := state.Cards[c.CardID]
		if c.Action == "publish" {
			if actor.Role != rec.Quality || !rights.Publish {
				return ErrNotFound
			}
			if int64(len(versions)) != c.Version {
				return ErrConflict
			}
			if len(versions) >= maxRevisions || len(versions) == 0 && len(state.Cards) >= maxCards {
				return ErrLimit
			}
			if _, err = encodeQuestions(c.Questions); err != nil {
				return err
			}
			out = RecordingReview{CardID: c.CardID, Form: Revision{c.Version + 1, slices.Clone(c.Questions)}}
			state.Cards[c.CardID] = append(versions, out.Form)
		} else {
			var target *RecordingReview
			for i := range state.Reviews {
				item := &state.Reviews[i]
				if item.Scope.TaskID == seg.TaskID && item.Scope.LegID == seg.LegID && item.EvaluatorID == c.EvaluatorID && item.CardID == c.CardID {
					if item.Scope != seg.Scope {
						return ErrNotFound
					}
					target = item
					break
				}
			}
			if c.Action == "start" {
				if actor.Role != rec.Quality || !rights.Score || actor.UserID != c.EvaluatorID {
					return ErrNotFound
				}
				if target != nil || c.Expected != 0 || c.Version < 1 || c.Version != int64(len(versions)) {
					return ErrConflict
				}
				if len(state.Reviews) >= 1000 {
					return ErrLimit
				}
				state.Reviews = append(state.Reviews, RecordingReview{Scope: seg.Scope, AgentID: seg.AgentID, QueueID: seg.OriginalQueueID, EvaluatorID: actor.UserID, CardID: c.CardID, Form: versions[c.Version-1]})
				target = &state.Reviews[len(state.Reviews)-1]
			} else {
				if target == nil || target.AgentID != seg.AgentID || target.QueueID != seg.OriginalQueueID {
					return ErrNotFound
				}
				if actor.Role == rec.Agent && (!rights.ViewOwn || !target.Shared || !target.Submitted) {
					return ErrNotFound
				}
				if actor.Role == rec.Quality && !(rights.Resolve || (rights.Score || rights.Coach && target.Submitted && target.Shared) && target.EvaluatorID == actor.UserID) {
					return ErrNotFound
				}
				if c.Action == "view" {
					if projection != nil {
						if actor.Role != rec.Quality || target.SubmittedAt.After(now) {
							return ErrNotFound
						}
						*projection = seg
					}
					out = *target
					return nil
				}
				if c.Expected != target.Revision {
					return ErrConflict
				}
				if c.Action == "accept-reopen" {
					prior := *target
					prior.Dispute, prior.Reply = "accepted", c.Note
					state.Previous = append(state.Previous, prior)
				}
				if err := target.change(actor, rights, c, now); err != nil {
					return err
				}
			}
			target.Revision++
			out = *target
		}
		if len(state.Events) >= 10000 {
			return ErrLimit
		}
		event.Version, event.Revision, event.EvaluatorID = out.Form.Number, out.Revision, out.EvaluatorID
		state.Events = append(state.Events, event)
		return r.save(actor.TenantID, state)
	})
	if errors.Is(err, rec.ErrUnavailable) {
		err = ErrNotFound
	}
	if err != nil {
		return RecordingReview{}, err
	}
	return out, nil
}

func (v *RecordingReview) change(actor rec.Session, p ReviewRights, c ReviewCommand, now time.Time) error {
	own := actor.Role == rec.Quality && actor.UserID == v.EvaluatorID && p.Score
	switch c.Action {
	case "coach", "acknowledge", "follow-up":
		return v.coach(actor, p, c, now)
	case "save", "submit":
		if !own {
			return ErrNotFound
		}
		if v.Submitted {
			return ErrConflict
		}
		earned, possible, err := totalPoints(v.Form, c.Answers)
		if err != nil {
			return err
		}
		v.Answers = maps.Clone(c.Answers)
		if c.Action == "submit" {
			if v.Dispute == "accepted" {
				// The withdrawn submission and resolution remain in Previous.
				v.Dispute, v.Reason, v.Reply = "", "", ""
			}
			v.Submitted = true
			v.SubmittedAt = now.UTC()
			v.Score = displayScore(earned, possible)
		}
	case "share":
		if !own || !p.Share {
			return ErrNotFound
		}
		if !v.Submitted || v.Shared {
			return ErrConflict
		}
		v.Shared = true
	case "dispute":
		if actor.Role != rec.Agent || !p.Dispute {
			return ErrNotFound
		}
		if v.Dispute != "" {
			return ErrConflict
		}
		if !validText(c.Note, 1000) {
			return ErrInput
		}
		v.Dispute = "open"
		v.Reason = c.Note
	case "withdraw":
		if actor.Role != rec.Agent || !p.Dispute {
			return ErrNotFound
		}
		if v.Dispute != "open" {
			return ErrConflict
		}
		v.Dispute = "withdrawn"
	case "uphold", "accept", "accept-reopen":
		if actor.Role != rec.Quality || !p.Resolve || c.Action == "accept-reopen" && !p.Reopen {
			return ErrNotFound
		}
		if v.Dispute != "open" {
			return ErrConflict
		}
		if (c.Action == "uphold" || c.Note != "") && !validText(c.Note, 1000) {
			return ErrInput
		}
		v.Dispute = "accepted"
		v.Reply = c.Note
		if c.Action == "uphold" {
			v.Dispute = "upheld"
		}
		if c.Action == "accept-reopen" {
			v.Coaching = Coaching{}
			v.Submitted = false
			v.SubmittedAt = time.Time{}
			v.Shared = false
			v.Score = 0
		}
	default:
		return ErrInput
	}
	return nil
}
