package quality

import (
	"testing"
	"time"

	rec "projectpoutinev2/internal/recordingevidence"
)

func TestRecordingReviewCalibrationAndCoaching(t *testing.T) {
	q, f, now := recordingFixture(rec.Quality)
	a, af, _ := recordingFixture(rec.Agent)
	peer, pf := q, f
	peer.SessionID = other
	pf.Session.ID = peer.SessionID
	pf.Session.UserID = transferred
	pf.QueueGrant.UserID = transferred
	pf.Listen.UserID = transferred
	owner, err := rec.NewOwner(t.TempDir(), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	owner.SetAccess(f)
	owner.SetAccess(pf)
	owner.SetAccess(af)
	if err = owner.Register(f.Segment, f.Consent, f.Media.RetainedUntil); err != nil {
		t.Fatal(err)
	}
	if err = owner.Finalize(q.Scope, []byte("synthetic")); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	reviews, err := NewRecordingReviews(owner, dir)
	if err != nil {
		t.Fatal(err)
	}
	grants := ReviewRights{Score: true, Publish: true, Share: true, Coach: true, Calibrate: true}
	reviews.Grant(q, grants)
	reviews.Grant(peer, ReviewRights{Score: true})
	reviews.Grant(a, ReviewRights{ViewOwn: true, Dispute: true})
	apply := func(req rec.Request, act string, expected int64, want error) RecordingReview {
		t.Helper()
		who := reviewer
		if req == peer {
			who = transferred
		}
		cmd := ReviewCommand{CardID: original, Version: 1, EvaluatorID: who, Action: act, Expected: expected, Note: "Check the greeting", Answers: map[string]bool{"welcome": req != peer}}
		if act == "publish" {
			cmd.Version = 0
			cmd.Questions = []Question{{ID: "welcome", Text: "Greeting?", Weight: 1}}
		}
		v, err := reviews.Apply(req, cmd)
		if err != want {
			t.Fatalf("%s got %v want %v", act, err, want)
		}
		return v
	}
	apply(q, "publish", 0, nil)
	apply(q, "start", 0, nil)
	apply(q, "submit", 1, nil)
	apply(q, "coach", 2, ErrConflict)
	apply(q, "share", 2, nil)
	apply(peer, "start", 0, nil)
	if _, err = reviews.Calibrate(q, original, 1); err != ErrConflict {
		t.Fatalf("draft compared %v", err)
	}
	apply(peer, "submit", 1, nil)
	if _, err = reviews.Calibrate(peer, original, 1); err != ErrNotFound {
		t.Fatalf("unauthorized comparison %v", err)
	}
	out, err := reviews.Calibrate(q, original, 1)
	if err != nil || out.Minimum != 0 || out.Maximum != 100 || out.Submissions != 2 || len(out.Disagreements) != 1 || out.Disagreements[0] != "welcome" {
		t.Fatalf("%+v %v", out, err)
	}
	apply(q, "coach", 3, nil)
	apply(q, "follow-up", 4, ErrConflict)
	apply(a, "acknowledge", 4, nil)
	apply(a, "acknowledge", 4, ErrConflict)
	apply(q, "follow-up", 5, nil)
	reviews, err = NewRecordingReviews(owner, dir)
	if err != nil {
		t.Fatal(err)
	}
	apply(a, "view", 0, ErrNotFound)
	reviews.Grant(a, ReviewRights{ViewOwn: true, Dispute: true})
	reviews.Grant(q, grants)
	v := apply(a, "view", 0, nil)
	if v.Score != 100 || v.Revision != 6 || v.Coaching.State != "completed" {
		t.Fatal("feedback not retained")
	}
	apply(a, "dispute", 6, nil)
	if _, err = reviews.Calibrate(q, original, 1); err != ErrConflict {
		t.Fatalf("disputed submission counted %v", err)
	}
	apply(a, "withdraw", 7, nil)
	reviews.Grant(q, ReviewRights{Score: true, Share: true, Resolve: true, Reopen: true, Calibrate: true})
	before, err := reviews.load(tenant)
	if err != nil {
		t.Fatal(err)
	}
	// A withdrawn appeal must never trigger a second scoring pass.
	apply(q, "accept-reopen", 8, ErrConflict)
	after, err := reviews.load(tenant)
	if err != nil || len(before.Previous) != len(after.Previous) {
		t.Fatal("blocked reopening left a new version")
	}
	if err = owner.RevokeConsent(q.Scope); err != nil {
		t.Fatal(err)
	}
	if _, err = reviews.Calibrate(q, original, 1); err != ErrNotFound {
		t.Fatalf("revoked media compared %v", err)
	}
}
