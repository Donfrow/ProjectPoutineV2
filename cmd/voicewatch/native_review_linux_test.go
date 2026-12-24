//go:build linux && securepauseqa

package main

import (
	"bytes"
	q "projectpoutinev2/internal/quality"
	e "projectpoutinev2/internal/recordingevidence"
	"testing"
	"time"
)

// Bind the two verified native channels to a single handling segment. Session,
// consent and queue are private synthetic owner facts for this test run.
func qualifyNativeReview(t *testing.T, task, leg string, accepted, start, end time.Time, in, out []byte) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner, err := e.NewOwner(t.TempDir(), time.Now)
	check(err)
	defer owner.Close()
	reviews, err := q.NewRecordingReviews(owner, t.TempDir())
	check(err)
	now := time.Now()
	obs := e.Observation{CheckedAt: now, ValidUntil: now.Add(20 * time.Second)}
	w := e.Window{NotBefore: accepted.Add(-time.Minute), ExpiresAt: now.Add(time.Minute)}
	tenant, agent, reviewer, queue := newObservationID(), newObservationID(), newObservationID(), newObservationID()
	session := e.Session{TenantID: tenant, ID: newObservationID(), Role: e.Quality, UserID: reviewer, UserActive: true, Window: w, Observation: obs}
	seg := e.Segment{Scope: e.Scope{TenantID: tenant, TaskID: task, LegID: leg, SegmentID: newObservationID()}, OriginalQueueID: queue, AgentID: agent, AcceptedSessionID: newObservationID(), AcceptanceID: newObservationID(), AcceptedAt: accepted, StartedAt: start, EndedAt: end}
	for i, data := range [][]byte{in, out} {
		seg.MediaVersionID = newObservationID()
		check(owner.Register(seg, e.Consent{Scope: seg.Scope, Synthetic: true, Granted: true, GrantedAt: accepted, Observation: obs}, w.ExpiresAt))
		check(owner.Finalize(seg.Scope, data))
		check(owner.Finalize(seg.Scope, data))
		req := e.Request{Scope: seg.Scope, SessionID: session.ID}
		f := e.Facts{Segment: seg, Session: session, QueueGrant: e.QueueGrant{TenantID: tenant, UserID: reviewer, QueueID: queue, Role: e.Quality, Window: w, Observation: obs}, Listen: e.ListenGrant{TenantID: tenant, UserID: reviewer, Allowed: true, Window: w, Observation: obs}}
		owner.SetAccess(f)
		audio, err := owner.Play(req)
		check(err)
		if !bytes.Equal(audio, data) {
			t.Fatal("native playback changed")
		}
		if i == 1 {
			a := e.Request{Scope: seg.Scope, SessionID: seg.AcceptedSessionID}
			owner.SetAccess(e.Facts{Segment: seg, Session: e.Session{TenantID: tenant, ID: a.SessionID, Role: e.Agent, UserID: agent, UserActive: true, Window: w, Observation: obs}})
			reviews.Grant(req, q.ReviewRights{Publish: true, Score: true, Share: true, Resolve: true})
			reviews.Grant(a, q.ReviewRights{ViewOwn: true, Dispute: true})
			cmd := q.ReviewCommand{CardID: newObservationID(), EvaluatorID: reviewer, Questions: []q.Question{{ID: "mask", Text: "Was the protected interval silent?", Weight: 1}}, Answers: map[string]bool{"mask": true}}
			for _, action := range []string{"publish", "start", "submit", "share", "dispute", "uphold", "view"} {
				who := req
				cmd.Action = action
				switch action {
				case "dispute":
					who = a
					cmd.Note = "Please check the masked interval"
				case "uphold":
					cmd.Note = "Both protected channels contained silence."
				case "view":
					who = a
				}
				result, err := reviews.Apply(who, cmd)
				if err != nil {
					t.Fatalf("native %s: %v", action, err)
				}
				cmd.Version = 1
				cmd.Expected = result.Revision
				if action == "view" && (result.Dispute != "upheld" || result.Score != 100 || result.Reply != cmd.Note) {
					t.Fatal("incorrect feedback")
				}
			}
		}
		f.Listen.Allowed = false
		owner.SetAccess(f)
		if _, err := owner.Play(req); err == nil {
			t.Fatal("revoked playback")
		}
		check(owner.Purge(seg.Scope))
		f.Listen.Allowed = true
		owner.SetAccess(f)
		if _, err := owner.Play(req); err == nil {
			t.Fatal("purged playback")
		}
	}
	t.Log("NATIVE_RECORDING_REVIEW_VERIFIED")
}
