//go:build linux && securepauseqa

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
	rec "projectpoutinev2/internal/recordingevidence"
	"projectpoutinev2/internal/wirejson"
)

// Only the platform response is simulated. Carry a real native pair through
// the serving recorder and verify both directions from its final upload.
func TestServingRecordingControls(t *testing.T) {
	if os.Getenv("V2_VOICE_SECURE_PAUSE_QA") != "1" {
		t.Skip("isolated switch only")
	}
	password := os.Getenv("V2_VOICE_SECURE_PAUSE_QA_PASSWORD")
	if !eslValidPassword(password) || os.Geteuid() != 65532 {
		t.Fatal("invalid isolated switch identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	t.Cleanup(cancel)
	native := qaTransferEvents(t, ctx, password)
	qaWait(t, ctx, 1200*time.Millisecond)
	var phase atomic.Uint32
	caller := openSecurePauseLeg(t, ctx, localsip.Admission, "", securePauseA, &phase)
	a := qaTransferEvent(t, ctx, native, "original caller Park", func(event qaNativeTransferEvent) bool {
		return event.parked("voice-switch", "7003", eslAdmissionID)
	})
	qaWait(t, ctx, 1200*time.Millisecond)
	code, digest := qaStationCode(t)
	station := openSecurePauseLeg(t, ctx, localsip.Station, code, securePauseB, &phase)
	b := qaTransferEvent(t, ctx, native, "exact station Park", func(event qaNativeTransferEvent) bool {
		return event.parked("voice-switch", "7004", eslStationID) && event.core == a.core && event.digest == digest
	})
	qaBridgeTransferLegs(t, ctx, password, a.leg, b.leg, eslAdmissionID)
	qaTransferEvent(t, ctx, native, "exact original native bridge", func(event qaNativeTransferEvent) bool { return event.bridge(a, b) })
	securePauseLive(t, caller, station, 0)
	s, cmd, _ := endFixture(t)
	pair := cmd.BridgeCommand
	pair.Core, pair.Caller, pair.Station = a.core, a.leg, b.leg
	s.state.Active.Binding = newObservationID()
	s.connected[pair.Attempt] = connectedPair{command: pair, deadline: pair.Deadline}
	var saved rec.NativeReport
	count := 0
	client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		data, err := io.ReadAll(io.LimitReader(req.Body, 1<<20))
		var report rec.NativeReport
		if err != nil || req.URL.Path != rec.NativePath || !wirejson.Decode(data, &report) || !report.Valid() || report.Attempt != pair.Attempt || report.Caller != pair.Caller || report.Station != pair.Station || report.Claim.Core != pair.Core || report.Claim.Observation != pair.Observation || report.Claim.Binding != s.state.Active.Binding {
			t.Fatal("invalid serving recording report")
		}
		if count >= 4 || report.State != []string{"idle", "recording", "paused", "final"}[count] || report.Revision != int64(count) {
			t.Fatalf("unexpected state %q at %d", report.State, count)
		}
		if count == 3 {
			saved = report
		}
		d := rec.NativeCommand{Mode: []string{"recording", "paused", "recording", "saved"}[count], Revision: int64(count + 1)}
		count++
		body, err := json.Marshal(d)
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, err
	})}
	var r nativeRecorder
	defer r.discard()
	poll := func(mode string) securePauseControlTimes {
		t.Helper()
		started := time.Now()
		r.poll(ctx, s, client, password)
		ack := time.Now()
		if r.root == nil || r.report.State != mode {
			t.Fatalf("switch failed to enter %s", mode)
		}
		return securePauseControlTimes{started, ack}
	}
	start := poll("recording")
	qaWait(t, ctx, 700*time.Millisecond)
	mask := poll("paused")
	phase.Store(1)
	securePauseLive(t, caller, station, 1)
	qaWait(t, ctx, 670*time.Millisecond)
	phase.Store(2)
	qaWait(t, ctx, 100*time.Millisecond)
	resume := poll("recording")
	securePauseLive(t, caller, station, 2)
	qaWait(t, ctx, 500*time.Millisecond)
	stop := securePauseControlTimes{started: time.Now()}
	finish, ok := r.beforeChange(ctx, client, password, pair)
	stop.acknowledged = time.Now()
	if !ok || count != 3 {
		t.Fatal("native stop must precede upload")
	}
	names := r.names
	finish()
	if count != 4 || r.root != nil || !saved.Valid() {
		t.Fatal("missing final recording")
	}
	for i, audio := range [][]byte{saved.In, saved.Out} {
		verifySecurePauseCapture(t, audio, [][3]securePauseSpectrum{securePauseA, securePauseB}[i], start, mask, resume, stop)
		if _, err := os.Lstat(voicemailCaptureDir + "/" + names[i]); !os.IsNotExist(err) {
			t.Fatal("acknowledged capture still present")
		}
	}
	peerBye := make(chan error, 1)
	go func() { peerBye <- station.sip.AwaitRemoteBye(ctx) }()
	if err := caller.sip.TerminateConfirmed(ctx); err != nil {
		t.Fatal("original caller BYE did not complete")
	}
	qaAwaitHoldBye(t, ctx, peerBye)
	t.Log("SERVING_RECORDING_CONTROLS_VERIFIED")
}
