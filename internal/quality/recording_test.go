package quality

import (
	"projectpoutinev2/internal/recordingevidence"
	"testing"
	"time"
)

const (
	tenant      = "00000000-0000-4000-8000-000000000001"
	otherTenant = "00000000-0000-4000-8000-000000000002"
	task        = "00000000-0000-4000-8000-000000000003"
	leg         = "00000000-0000-4000-8000-000000000004"
	segment     = "00000000-0000-4000-8000-000000000005"
	original    = "00000000-0000-4000-8000-000000000006"
	transferred = "00000000-0000-4000-8000-000000000007"
	agent       = "00000000-0000-4000-8000-000000000008"
	reviewer    = "00000000-0000-4000-8000-000000000009"
	first       = "00000000-0000-4000-8000-000000000010"
	second      = "00000000-0000-4000-8000-000000000011"
	acceptance  = "00000000-0000-4000-8000-000000000012"
	other       = "00000000-0000-4000-8000-000000000013"
	version     = "00000000-0000-4000-8000-000000000014"
)

func recordingFixture(role recordingevidence.Role) (recordingevidence.Request, recordingevidence.Facts, time.Time) {
	now := time.Date(2025, time.May, 3, 12, 0, 0, 0, time.UTC)
	scope := recordingevidence.Scope{TenantID: tenant, TaskID: task, LegID: leg, SegmentID: segment, MediaVersionID: version}
	window := recordingevidence.Window{NotBefore: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}
	observed := recordingevidence.Observation{CheckedAt: now.Add(-time.Second), ValidUntil: now.Add(10 * time.Second)}
	user, sessionID := agent, first
	if role != recordingevidence.Agent {
		user, sessionID = reviewer, second
	}
	return recordingevidence.Request{Scope: scope, SessionID: sessionID}, recordingevidence.Facts{
		Session: recordingevidence.Session{TenantID: tenant, UserID: user, ID: sessionID, Role: role, UserActive: true, Window: window, Observation: observed},
		Segment: recordingevidence.Segment{Scope: scope, OriginalQueueID: original, AgentID: agent, AcceptedSessionID: first,
			AcceptanceID: acceptance, AcceptedAt: now.Add(-20 * time.Minute), StartedAt: now.Add(-19 * time.Minute), EndedAt: now.Add(-5 * time.Minute)},
		Consent: recordingevidence.Consent{Scope: scope, Synthetic: true, Granted: true, GrantedAt: now.Add(-19 * time.Minute), Observation: observed},
		Media: recordingevidence.Media{Scope: scope, Synthetic: true, Private: true, Finalized: true, Bound: true,
			FinalizedAt: now.Add(-4 * time.Minute), RetainedUntil: now.Add(24 * time.Hour), Observation: observed},
		Assignment: recordingevidence.AgentAssignment{TenantID: tenant, TaskID: task, LegID: leg, QueueID: original,
			AgentID: agent, SessionID: first, AcceptanceID: acceptance, Current: true, Accepted: true, Observation: observed},
		QueueGrant: recordingevidence.QueueGrant{TenantID: tenant, UserID: user, QueueID: original, Role: role, Window: window, Observation: observed},
		Listen:     recordingevidence.ListenGrant{TenantID: tenant, UserID: user, Allowed: true, Window: window, Observation: observed},
	}, now
}

func TestRecordingReview(t *testing.T) {
	exerciseReview(t, false)
}

func TestDisputeAfterPurge(t *testing.T) {
	exerciseReview(t, true)
}

func exerciseReview(t *testing.T, purge bool) {
	req, f, now := recordingFixture(recordingevidence.Quality)
	a, af, _ := recordingFixture(recordingevidence.Agent)
	owner, err := recordingevidence.NewOwner(t.TempDir(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	owner.SetAccess(f)
	owner.SetAccess(af)
	if err = owner.Register(f.Segment, f.Consent, f.Media.RetainedUntil); err != nil {
		t.Fatal(err)
	}
	if err = owner.Finalize(req.Scope, []byte("leg")); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	reviews, err := NewRecordingReviews(owner, dir)
	if err != nil {
		t.Fatal(err)
	}
	grant := func() {
		reviews.Grant(req, ReviewRights{Publish: true, Score: true, Share: true, Resolve: true, Reopen: true})
		reviews.Grant(a, ReviewRights{ViewOwn: true, Dispute: true})
	}
	grant()
	c := ReviewCommand{CardID: other, EvaluatorID: reviewer, Questions: []Question{{"q", "Did the agent greet?", 1}}, Answers: map[string]bool{"q": true}}
	apply := func(who recordingevidence.Request, action string, rev int64, want error) RecordingReview {
		t.Helper()
		cmd := c
		cmd.Action = action
		cmd.Expected = rev
		v, err := reviews.Apply(who, cmd)
		if err != want {
			t.Fatalf("%s got %v want %v", action, err, want)
		}
		return v
	}
	apply(req, "publish", 0, nil)
	apply(req, "publish", 0, ErrConflict)
	c.Version = 1
	apply(req, "start", 0, nil)
	apply(req, "start", 0, ErrConflict)
	c.Questions[0].ID = "changed"
	apply(req, "publish", 0, nil)
	apply(a, "view", 0, ErrNotFound)
	race := func(left, right string, rev int64) {
		t.Helper()
		done := make(chan error, 2)
		for _, action := range []string{left, right} {
			go func() {
				cmd := c
				cmd.Action = action
				cmd.Expected = rev
				_, err := reviews.Apply(req, cmd)
				done <- err
			}()
		}
		x, y := <-done, <-done
		if !(x == nil && y == ErrConflict || x == ErrConflict && y == nil) {
			t.Fatalf("race %v %v", x, y)
		}
	}
	race("save", "save", 1)
	v := apply(req, "submit", 2, nil)
	submitted := now
	now = now.Add(time.Second)
	if v.Score != 100 || v.Form.Number != 1 || !v.SubmittedAt.Equal(submitted) {
		t.Fatal("lost pinned version")
	}
	apply(a, "view", 0, ErrNotFound)
	apply(req, "share", 3, nil)
	apply(a, "view", 0, nil)
	if _, _, err := reviews.Projection(a, reviewer, c.CardID); err != ErrNotFound {
		t.Fatal("agent projected shared feedback")
	}
	af.Session.UserID = otherTenant
	owner.SetAccess(af)
	apply(a, "view", 0, ErrNotFound)
	af.Session.UserID = agent
	owner.SetAccess(af)
	if purge {
		if err := owner.Purge(req.Scope); err != nil {
			t.Fatal(err)
		}
		f.Listen.Allowed = false
		owner.SetAccess(f)
		apply(req, "publish", 0, ErrNotFound)
	}
	c.Note = "Please reconsider"
	apply(a, "dispute", 4, nil)
	c.Note = ""
	apply(req, "uphold", 5, ErrInput)
	c.Note = "Reviewed"
	if purge {
		reviews.Grant(req, ReviewRights{Score: true})
		apply(req, "uphold", 5, ErrNotFound)
		reviews.Grant(req, ReviewRights{Resolve: true, Reopen: true})
		apply(req, "accept-reopen", 5, ErrNotFound)
		f.QueueGrant.Window.RevokedAt = now
		owner.SetAccess(f)
		apply(req, "uphold", 5, ErrNotFound)
		f.QueueGrant.Window.RevokedAt = time.Time{}
		owner.SetAccess(f)
		apply(req, "uphold", 5, nil)
		if b, err := owner.Play(req); err == nil || b != nil {
			t.Fatal("feedback granted media access")
		}
		if result := apply(a, "view", 0, nil); result.Reply != c.Note {
			t.Fatal("missing agent reply")
		}
	} else {
		race("accept-reopen", "uphold", 5)
	}
	reviews, err = NewRecordingReviews(owner, dir)
	if err != nil {
		t.Fatal(err)
	}
	apply(req, "view", 0, ErrNotFound)
	grant()
	v = apply(req, "view", 0, nil)
	segment, projection, err := reviews.Projection(req, reviewer, c.CardID)
	if err != nil || segment.Scope != req.Scope || projection.Revision != v.Revision || projection.Answers != nil || projection.Reason != "" || projection.Reply != "" || !projection.SubmittedAt.Equal(v.SubmittedAt) {
		t.Fatal("invalid projection after restart")
	}
	if v.Revision != 6 {
		t.Fatal("lost decision")
	}
	if v.Dispute == "accepted" {
		if v.Shared || v.Submitted || v.Score != 0 || !v.SubmittedAt.IsZero() {
			t.Fatal("reopened without clearing")
		}
		apply(a, "view", 0, ErrNotFound)
	} else if v.Dispute != "upheld" || !v.Submitted || !v.Shared || !v.SubmittedAt.Equal(submitted) {
		t.Fatal("bad decision")
	}
	state, err := reviews.load(tenant)
	if err != nil || len(state.Events) != 8 || state.Events[6].ActorID != agent || state.Events[7].ActorID != reviewer {
		t.Fatal("lost actor history")
	}
	if v.Submitted {
		state.Reviews[0].SubmittedAt = time.Time{}
		if err = reviews.save(tenant, state); err != nil {
			t.Fatal(err)
		}
		if _, _, err = reviews.Projection(req, reviewer, c.CardID); err != ErrNotFound {
			t.Fatal("projected legacy review without submission time")
		}
	}
	f.QueueGrant.Window.RevokedAt = now
	owner.SetAccess(f)
	apply(req, "view", 0, ErrNotFound)
}
