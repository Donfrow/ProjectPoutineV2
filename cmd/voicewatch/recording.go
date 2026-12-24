package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	rec "projectpoutinev2/internal/recordingevidence"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

// Owned solely by commandWorker. Stop before any operation which changes
// the bridge owner. Hold never issues an unmask.
type nativeRecorder struct {
	root   *os.Root
	names  [2]string
	files  [2]os.FileInfo
	report rec.NativeReport
}

func (r *nativeRecorder) discard() {
	if r.root == nil {
		return
	}
	for i, name := range r.names {
		if info, err := r.root.Lstat(name); err == nil && r.files[i] != nil && os.SameFile(info, r.files[i]) {
			_ = r.root.Remove(name)
		}
	}
	r.root.Close()
	*r = nativeRecorder{}
}

func (r *nativeRecorder) open(report rec.NativeReport) bool {
	if !report.Valid() {
		return false
	}
	root, err := os.OpenRoot(voicemailCaptureDir)
	if err != nil {
		return false
	}
	r.root = root
	r.report = report
	for i, suffix := range []string{"-in.PCMU", "-out.PCMU"} {
		name := report.Attempt + suffix
		f, e := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0660)
		if e != nil {
			r.discard()
			return false
		}
		r.names[i] = name
		r.files[i], e = f.Stat()
		chmod := f.Chmod(0660)
		if f.Close() != nil || e != nil || chmod != nil {
			r.discard()
			return false
		}
	}
	return true
}

func (r *nativeRecorder) audio(i int) []byte {
	f, err := r.root.Open(r.names[i])
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(r.files[i], info) || !info.Mode().IsRegular() || info.Mode().Perm() != 0660 || info.Size() > rec.NativeLimit {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(f, rec.NativeLimit+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil
	}
	return data
}

func recordingExchange(ctx context.Context, client *http.Client, report rec.NativeReport) (rec.NativeCommand, bool) {
	var d rec.NativeCommand
	if !report.Valid() {
		return d, false
	}
	b, err := json.Marshal(report)
	if err != nil {
		return d, false
	}
	defer clear(b)
	timeout := 350 * time.Millisecond
	if report.State == "final" {
		timeout = time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+net.JoinHostPort(voicewire.ServerName, deliveryPort)+rec.NativePath, bytes.NewReader(b))
	if err != nil {
		return d, false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return d, false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1025))
	if err != nil || resp.StatusCode != 200 || len(body) > 1024 || !wirejson.Decode(body, &d) {
		return d, false
	}
	return d, true
}

func (r *nativeRecorder) control(ctx context.Context, password, action string) bool {
	ok := false
	_ = withSwitchControl(ctx, password, time.Now().Add(400*time.Millisecond), func(_ context.Context, c net.Conn, rd *bufio.Reader) error {
		if action != "stop" {
			peer, err := boundedESLAPI(c, rd, "uuid_getvar "+r.report.Caller+" bridge_uuid")
			if err != nil || peer != r.report.Station || !verifySwitchLeg(c, rd, r.report.Station, eslStationID) {
				return nil
			}
			peer, err = boundedESLAPI(c, rd, "uuid_getvar "+r.report.Station+" bridge_uuid")
			if err != nil || peer != r.report.Caller {
				return nil
			}
		}
		response, err := boundedESLAPI(c, rd, "uuid_record "+r.report.Caller+" "+action+" "+voicemailCaptureDir+"/"+r.report.Attempt)
		ok = err == nil && response == "+OK Success"
		if !ok && action == "stop" {
			exists, e := boundedESLAPI(c, rd, "uuid_exists "+r.report.Caller)
			ok = e == nil && exists == "false"
		}
		return nil
	})
	return ok
}

func (r *nativeRecorder) stop(ctx context.Context, client *http.Client, password string, keep bool) {
	if r.root == nil {
		return
	}
	r.finalize(ctx, client, r.control(ctx, password, "stop") && keep)
}

// Stop capture before ownership changes, but send the potentially large
// final receipt only after the time-bound switch command. An unrelated
// bridge is never allowed to stop the current recording.
func (r *nativeRecorder) beforeChange(ctx context.Context, client *http.Client, password string, p voicewire.BridgeCommand) (func(), bool) {
	if r.root == nil || r.report.Attempt != p.Attempt {
		return func() {}, true
	}
	stopped := r.control(ctx, password, "stop")
	return func() { r.finalize(ctx, client, stopped) }, stopped
}

func (r *nativeRecorder) finalize(ctx context.Context, client *http.Client, keep bool) {
	defer r.discard()
	report := r.report
	if !keep {
		report.State = "failed"
		recordingExchange(ctx, client, report)
		return
	}
	report.State = "final"
	report.In, report.Out = r.audio(0), r.audio(1)
	defer clear(report.In)
	defer clear(report.Out)
	if report.Valid() {
		for range 2 {
			if d, ok := recordingExchange(ctx, client, report); ok && (d.Mode == "saved" || d.Mode == "revoked") {
				return
			}
		}
		// Preserve exact scratch media for local reconciliation after lost receipt.
		r.root.Close()
		*r = nativeRecorder{}
		return
	}
	report.In, report.Out = nil, nil
	report.State = "failed"
	recordingExchange(ctx, client, report)
}

func (r *nativeRecorder) poll(ctx context.Context, s *deliverySpool, client *http.Client, password string) {
	s.mu.Lock()
	var p rec.NativeReport
	if s.state.Active != nil {
		s.pruneConnected(observationEvent{}, time.Now())
		for _, pair := range s.connected {
			c := pair.command
			if r.root != nil && (c.Attempt != r.report.Attempt || c.Core != r.report.Claim.Core ||
				c.Observation != r.report.Claim.Observation || c.Caller != r.report.Caller || c.Station != r.report.Station) {
				continue
			}
			p = rec.NativeReport{Claim: voicewire.Claim{Version: voicewire.Version, Binding: s.state.Active.Binding, Observation: c.Observation, Core: c.Core}, Attempt: c.Attempt, Caller: c.Caller, Station: c.Station, State: "idle"}
			break
		}
	}
	s.mu.Unlock()
	if r.root != nil {
		if r.report.Attempt != p.Attempt {
			r.stop(ctx, client, password, true)
			return
		}
		p = r.report
	}
	if p.Attempt == "" {
		return
	}
	d, ok := recordingExchange(ctx, client, p)
	if !ok || d.Mode == "stop" || d.Mode == "off" || d.Mode == "revoked" || d.Revision < p.Revision {
		r.stop(ctx, client, password, ok && d.Mode == "stop")
		return
	}
	if d.Mode == p.State {
		return
	}
	if d.Revision <= 0 || d.Mode != "recording" && d.Mode != "paused" {
		r.stop(ctx, client, password, false)
		return
	}
	action := "mask"
	if r.root == nil {
		if d.Mode != "recording" || !r.open(p) {
			p.State, p.Revision = "failed", d.Revision
			recordingExchange(ctx, client, p)
			return
		}
		action = "start"
	} else if d.Mode == "recording" {
		action = "unmask"
	}
	r.report.Revision = d.Revision
	if !r.control(ctx, password, action) {
		r.stop(ctx, client, password, false)
		return
	}
	r.report.State = d.Mode
}
