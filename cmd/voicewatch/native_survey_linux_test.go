//go:build linux && securepauseqa

package main

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	tools "projectpoutinev2/internal/interactiontools"
)

// The caller and station are live SIP endpoints on the isolated switch.
// Consent and disposition are synthetic. Only the workflow clock advances.
func TestNativeSurveyQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_SECURE_PAUSE_QA") != "1" {
		t.Skip("isolated switch only")
	}
	password := os.Getenv("V2_VOICE_SECURE_PAUSE_QA_PASSWORD")
	if !eslValidPassword(password) || os.Geteuid() != 65532 {
		t.Fatal("invalid fixture")
	}
	for _, mode := range []string{"complete", "timeout"} {
		if !t.Run(mode, func(t *testing.T) { qaNativeSurvey(t, password, mode) }) {
			return
		}
	}
	t.Log("NATIVE_SURVEY_VERIFIED")
}

func qaNativeSurvey(t *testing.T, password, mode string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	qaWait(t, ctx, 1200*time.Millisecond)
	events := qaHoldEvents(t, ctx, password)
	pair := qaBuildHoldPair(t, ctx, password, events)
	qaVerifyTransferMedia(t, ctx, pair.caller, pair.station)
	a, b := pair.a, pair.b
	dispatch := qaTransferDispatch{password: password}
	conn, status := dispatch.try(ctx, a.leg, b.leg, time.Now().Add(time.Second))
	if status != "sent" {
		t.Fatal(status)
	}
	defer conn.Close()
	qaTransferEvent(t, ctx, events, "survey caller park", func(e qaNativeTransferEvent) bool {
		return e.core == a.core && e.leg == a.leg && e.parked(qaTransferContext, qaTransferRelease, qaTransferMarker)
	})
	qaAwaitHoldBye(t, ctx, pair.stationBye)
	pair.station.cancel()
	q := qaCallbackTrial{t: t, ctx: ctx, password: password}
	if q.api("uuid_exists "+a.leg) != "true" || q.api("uuid_getvar "+a.leg+" poutine_voice_observer") != qaTransferMarker {
		t.Fatal("caller no longer in the survey park")
	}

	access := tools.Access{Tenant: "survey-fixture", Interaction: a.leg, Task: b.leg, Leg: b.leg, Generation: a.core, Session: newObservationID(), User: "workflow"}
	c := tools.Completion{Revision: newObservationID(), Final: true, Bridged: true, AgentReleased: true, CallerPresent: true, Consent: true, Origin: "inbound", Channel: "voice", Disconnect: "near_end", Disposition: "resolved"}
	c.Layers[0].Survey = []tools.Workflow{{ID: "cue", Version: "1"}}
	c.Layers[1].Near = []tools.Workflow{{ID: "after-call", Version: "1"}}
	c.Layers[2].Wrap = map[string][]tools.Workflow{"resolved": {{ID: "wrap", Version: "1"}}}
	now := time.Now().UTC()
	open := func(f tools.Completion) *tools.Owner {
		o, err := tools.Open(t.TempDir(), func() time.Time { return now }, func(x tools.Access) (tools.Facts, error) {
			if x != access {
				return tools.Facts{}, tools.ErrDenied
			}
			return tools.Facts{Role: "service:workflow", State: "Completed", Access: access, Completion: f}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { o.Close() })
		return o
	}
	refused := c
	refused.Consent = false
	if p, err := open(refused).Complete(access); err != nil || p.Survey != "ineligible" {
		t.Fatal("consent exclusion")
	}
	o := open(c)
	p, err := o.Complete(access)
	if err != nil || len(p.Runs) != 3 || p.Survey != "held" || !p.Deadline.Equal(now.Add(10*time.Minute)) {
		t.Fatal("expected held survey")
	}
	run, err := o.ClaimNext(access)
	if err != nil || run.Trigger != "survey" || run.Workflow.ID != "cue" || run.Operation != p.Runs[0].Operation {
		t.Fatal("survey priority")
	}
	if _, err = o.ClaimNext(access); err != tools.ErrConflict {
		t.Fatal("claim replay")
	}
	qaDrainNativeRTP(pair.caller.rtp)
	if !strings.HasPrefix(q.api("uuid_broadcast "+a.leg+" playback::"+workflowTone+" aleg"), "+OK") {
		t.Fatal("survey prompt rejected")
	}
	cue, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	if !qaHearVoicemailCue(pair.caller.rtp, pair.caller.peer, cue) {
		t.Fatal("survey cue not audible")
	}
	qaWait(t, ctx, 450*time.Millisecond)
	want := "released"
	if mode == "timeout" {
		now = p.Deadline
		want = "ended"
		if o.Finish(access, run.Operation, "complete") != tools.ErrConflict {
			t.Fatal("late completion")
		}
	} else if o.Finish(access, run.Operation, "complete") != nil {
		t.Fatal("survey settlement")
	}
	if state, err := o.Complete(access); err != nil || state.Survey != want {
		t.Fatal("survey release")
	}
	q.killBridgeLeg(a.leg)
	if pair.caller.sip.AwaitRemoteBye(ctx) != nil {
		t.Fatal("no survey BYE")
	}
	pair.caller.cancel()
	for i, trigger := range []string{"near_end", "wrap"} {
		r, err := o.ClaimNext(access)
		if err != nil || r.Trigger != trigger || r.Operation != p.Runs[i+1].Operation || o.Finish(access, r.Operation, "complete") != nil {
			t.Fatal("post-survey order")
		}
	}
	final, err := o.Complete(access)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.ClaimNext(access); err != tools.ErrDenied {
		t.Fatal("duplicate dispatch")
	}
	if again, err := o.Complete(access); err != nil || !reflect.DeepEqual(final, again) {
		t.Fatal("plan replay")
	}
}
