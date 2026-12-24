package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	qp "projectpoutinev2/internal/queueposition"
	"projectpoutinev2/internal/voicewire"
	"reflect"
	"testing"
	"time"
)

func positionClient(t *testing.T, p positionLeg, r qp.Result) *http.Client {
	return &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		var got positionLeg
		if req.Method != "POST" || req.URL.Scheme != "https" || req.URL.Hostname() != voicewire.ServerName || req.URL.Path != "/internal/voice/v1/position" || json.NewDecoder(req.Body).Decode(&got) != nil || p != got {
			t.Fatal("unexpected position query")
		}
		b, err := json.Marshal(r)
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(b))}, err
	})}
}
func TestPositionAnnouncement(t *testing.T) {
	p := positionLeg{newObservationID(), newObservationID(), newObservationID(), newObservationID()}
	now := time.Now()
	r := qp.Result{State: qp.Pending, Position: 3, SnapshotAt: now}
	get := func() []byte {
		return positionAudio(fetchPosition(context.Background(), positionClient(t, p, r), p), now)
	}
	basic := get()
	if len(basic) < 12000 {
		t.Fatal("missing spoken position")
	}
	r.Wait = &qp.WaitEstimate{Reason: qp.InsufficientSamples}
	if !bytes.Equal(basic, get()) {
		t.Fatal("unavailable wait changed prompt")
	}
	r.Wait = &qp.WaitEstimate{Available: true, Seconds: 130, Basis: qp.LiveSamples, Samples: 8}
	if b := get(); !bytes.HasPrefix(b, basic) || len(b) <= len(basic) {
		t.Fatal("missing wait")
	}
	r.SnapshotAt = now.Add(-time.Minute)
	if get() != nil {
		t.Fatal("stale result")
	}
	r.SnapshotAt = now
	for _, state := range []qp.State{qp.Reserved, qp.Deferred, qp.NoEligibleAgents, qp.NotReady, qp.NotWaiting} {
		r.State = state
		if get() != nil {
			t.Fatal(state)
		}
	}
	if !reflect.DeepEqual(spokenNumber(19937), []string{"19", "thousand", "9", "hundred", "30", "7"}) {
		t.Fatal("large number")
	}
	for i := 1; i <= qp.MaxTasks; i++ {
		for _, word := range spokenNumber(i) {
			if _, err := positionClips.ReadFile("position/" + word + ".PCMU"); err != nil {
				t.Fatal(i, err)
			}
		}
	}
}
func TestPositionRejectStaleLeg(t *testing.T) {
	s, cmd, now := endFixture(t)
	p := positionLeg{s.state.Active.Binding, cmd.Observation, cmd.Core, cmd.Caller}
	l := parkedLeg{kind: "park", core: p.Core, observation: p.Observation, deadline: cmd.Deadline}
	s.parked = map[string]parkedLeg{p.Leg: l}
	if s.positionEligible(p, now) {
		t.Fatal("connected pair")
	}
	clear(s.connected)
	if !s.positionEligible(p, now) || s.positionEligible(p, cmd.Deadline) {
		t.Fatal("park deadline")
	}
	l.transfer = newObservationID()
	s.parked[p.Leg] = l
	if s.positionEligible(p, now) {
		t.Fatal("transfer")
	}
	l.transfer = ""
	s.parked[p.Leg] = l
	s.state.Dispatches = []bridgeDispatch{{Command: cmd.BridgeCommand, At: now}}
	if s.positionEligible(p, now) {
		t.Fatal("pending bridge")
	}
	s.state.Dispatches = nil
	s.state.Active.Observation = newObservationID()
	if s.positionEligible(p, now) {
		t.Fatal("replaced observation")
	}
}
