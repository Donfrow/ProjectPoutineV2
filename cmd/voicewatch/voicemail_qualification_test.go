package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/voicewire"
)

const (
	qaRecordingRoot       = voicemailCaptureDir
	qaCaptureMarker       = workflowMarkerVariable
	qaSampleRate          = 8000
	qaNativeRecordSeconds = 2
)

func TestNativeVoicemailQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_VOICEMAIL_QA") != "1" {
		t.Skip("requires the isolated native voicemail switch")
	}
	password := os.Getenv("V2_VOICE_VOICEMAIL_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	if info, err := os.Stat(qaRecordingRoot); err != nil || !info.IsDir() {
		t.Fatal("disposable recording directory is unavailable")
	}
	ctx, stop := context.WithTimeout(context.Background(), 55*time.Second)
	defer stop()
	events := qaVoicemailEvents(t, ctx, password)
	for _, trial := range []struct {
		name  string
		early bool
	}{{"bounded native recording", false}, {"early caller BYE", true}} {
		t.Run(trial.name, func(t *testing.T) {
			qaRunVoicemail(t, ctx, password, events, trial.early)
		})
		if ctx.Err() == nil {
			qaWait(t, ctx, 1200*time.Millisecond)
		}
	}
	entries, err := os.ReadDir(qaRecordingRoot)
	if err != nil || len(entries) != 0 {
		t.Fatal("a disposable native recording was not cleaned")
	}
}

type qaVoicemailFact struct {
	native       qaNativeTransferEvent
	path, marker string
	projected    bool
}

func qaVoicemailEvents(t *testing.T, ctx context.Context, password string) <-chan qaVoicemailFact {
	t.Helper()
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	const subscription = "event json CHANNEL_PARK CHANNEL_HANGUP_COMPLETE PLAYBACK_STOP RECORD_START RECORD_STOP\n\n"
	if eslCommand(conn, reader, subscription) != nil || conn.SetDeadline(time.Time{}) != nil {
		t.Fatal("disposable native recording subscription failed")
	}
	events := make(chan qaVoicemailFact, 32)
	go func() {
		defer close(events)
		for {
			frame, err := readESLFrame(reader)
			if err != nil || frame.contentType != "text/event-json" {
				return
			}
			f, err := eslEventFields(frame.body)
			if err != nil {
				return
			}
			stamp, err := strconv.ParseInt(f["Event-Date-Timestamp"], 10, 64)
			if err != nil || stamp <= 0 || !eslUUID(f["Core-UUID"]) {
				return
			}
			var extras struct {
				Path   string `json:"Record-File-Path"`
				Marker string `json:"variable_poutine_workflow_operation"`
			}
			if json.Unmarshal(frame.body, &extras) != nil {
				return
			}
			path := extras.Path
			if f["Event-Name"] == "PLAYBACK_STOP" && f["Playback-Status"] == "done" {
				path = f["Playback-File-Path"]
			}
			e := qaVoicemailFact{native: qaNativeTransferEvent{
				kind: f["Event-Name"], core: f["Core-UUID"], leg: f["Unique-ID"], context: f["Caller-Context"],
				destination: f["Caller-Destination-Number"], marker: f["variable_poutine_voice_observer"],
				direction: f["Call-Direction"], cause: f["Hangup-Cause"], at: time.UnixMicro(stamp),
			}, path: path, marker: extras.Marker}
			if e.native.kind == "RECORD_START" || e.native.kind == "RECORD_STOP" {
				projected, err := decodeESLEvent(frame.body)
				e.projected = err == nil && (projected.Kind == "voicemail_start" || projected.Kind == "voicemail_stop")
			}
			select {
			case events <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	return events
}

func qaWaitVoicemailFact(t *testing.T, ctx context.Context, events <-chan qaVoicemailFact, kind string,
	matches func(qaVoicemailFact) bool) qaVoicemailFact {
	t.Helper()
	for {
		select {
		case <-ctx.Done():
			t.Fatalf("no matching native %s event", kind)
		case e, ok := <-events:
			if !ok {
				t.Fatalf("native stream stopped while waiting for %s", kind)
			}
			if e.native.kind == kind && matches(e) {
				return e
			}
		}
	}
}

type qaVoicemailCapture struct{ writes int }

func (capture *qaVoicemailCapture) dispatch(ctx context.Context, password, caller, op string, due time.Time) string {
	if capture.writes != 0 {
		return "replay"
	}
	if !due.After(time.Now()) {
		return "stale"
	}
	if !eslUUID(caller) || !eslUUID(op) {
		return "scope"
	}
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		return "control"
	}
	defer conn.Close()
	if !verifySwitchLeg(conn, reader, caller, eslAdmissionID) {
		return "scope"
	}
	peer, err := boundedESLAPI(conn, reader, "uuid_getvar "+caller+" bridge_uuid")
	if err != nil || peer != "_undef_" {
		return "scope"
	}
	reply, err := boundedESLAPI(conn, reader, "uuid_setvar_multi "+caller+" "+qaCaptureMarker+"="+op)
	if err != nil || reply != "+OK" {
		return "mark"
	}
	if !due.After(time.Now()) || conn.SetWriteDeadline(due) != nil {
		return "stale"
	}
	path := filepath.Join(qaRecordingRoot, op+".PCMU")
	capture.writes++
	// Keep command arguments fixed; this test intentionally ignores the API
	// response and waits for syscall-closed native file and switch events.
	message := fmt.Sprintf("api uuid_broadcast %s 'record::%s %d' aleg\n\n", caller, path, qaNativeRecordSeconds)
	if _, err := io.WriteString(conn, message); err != nil {
		return "unknown"
	}
	timer := time.NewTimer(35 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
	return "sent"
}

func qaRunVoicemail(t *testing.T, ctx context.Context, password string, events <-chan qaVoicemailFact, early bool) {
	t.Helper()
	sip, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		t.Fatal(err)
	}
	defer sip.Close()
	media, err := net.ListenUDP("udp4", qaLoopback(0))
	if err != nil {
		t.Fatal(err)
	}
	defer media.Close()
	dialog := localsip.NewDialog(sip, localsip.Admission)
	defer dialog.Cleanup(ctx)
	port, err := dialog.Establish(ctx, media.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	rtpCtx, stopRTP := context.WithCancel(ctx)
	defer stopRTP()
	remote := qaLoopback(port)
	go qaRecordingRTP(rtpCtx, media, remote)
	setup, stopSetup := context.WithTimeout(ctx, 5*time.Second)
	defer stopSetup()
	caller := qaWaitVoicemailFact(t, setup, events, "CHANNEL_PARK", func(e qaVoicemailFact) bool {
		return e.native.parked("voice-switch", "7003", eslAdmissionID)
	}).native
	sameCaller := func(e qaVoicemailFact) bool { return e.native.leg == caller.leg && e.native.core == caller.core }
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	expectedCue := "uuid_broadcast " + caller.leg + " playback::" + workflowTone + " aleg"
	_, err = boundedESLAPI(conn, reader, expectedCue)
	_ = conn.Close()
	if err != nil {
		t.Fatal("fixed cue command transport failed")
	}
	if !qaHearVoicemailCue(media, remote, setup) {
		t.Fatal("caller did not hear the fixed 440 Hz cue")
	}
	stoppedCue := qaWaitVoicemailFact(t, setup, events, "PLAYBACK_STOP", func(e qaVoicemailFact) bool {
		return sameCaller(e) && e.path == workflowTone
	})
	op := newObservationID()
	path := filepath.Join(qaRecordingRoot, op+".PCMU")
	defer func() { _ = os.Remove(path) }()
	precreate, err := os.OpenRoot(qaRecordingRoot)
	if err != nil {
		t.Fatal("could not open the private test capture area")
	}
	defer precreate.Close()
	expected, err := createCapture(precreate, op)
	if err != nil {
		t.Fatal("could not exclusively precreate the capture file")
	}
	capture := qaVoicemailCapture{}
	if got := capture.dispatch(ctx, password, callerUUIDForNegative(), op, time.Now().Add(time.Second)); got != "scope" {
		t.Fatal("unrelated caller was accepted")
	}
	if got := capture.dispatch(ctx, password, caller.leg, op, time.Now().Add(-time.Millisecond)); got != "stale" {
		t.Fatal("expired capture was accepted")
	}
	if got := capture.dispatch(ctx, password, caller.leg, op, time.Now().Add(time.Second)); got != "sent" {
		t.Fatalf("bounded native recording write failed: %s", got)
	}
	recorder := func(e qaVoicemailFact) bool { return sameCaller(e) && e.path == path && e.marker == op }
	recordStart := qaWaitVoicemailFact(t, setup, events, "RECORD_START", recorder)
	if !recordStart.projected || recordStart.native.at.Before(stoppedCue.native.at) {
		t.Fatal("native capture preceded cue completion")
	}
	if got := capture.dispatch(ctx, password, caller.leg, op, time.Now().Add(time.Second)); got != "replay" {
		t.Fatal("exact recording command replayed")
	}
	if early {
		qaWait(t, ctx, 1200*time.Millisecond)
		if err := dialog.Terminate(ctx); err != nil {
			t.Fatal("early caller BYE did not match its dialog")
		}
	}
	recordFinished, stopRecord := context.WithTimeout(ctx, 5*time.Second)
	defer stopRecord()
	recordStop := qaWaitVoicemailFact(t, recordFinished, events, "RECORD_STOP", recorder)
	if !recordStop.projected || recordStop.native.at.Before(recordStart.native.at) ||
		recordStop.native.at.Sub(recordStart.native.at) > 3*time.Second || capture.writes != 1 {
		t.Fatal("unexpected native recording window or duplicate write")
	}
	raw, err := loadCapture(precreate, op, expected)
	if err != nil {
		t.Fatal("native module did not preserve exact group-readable capture inode or closed bounds")
	}
	// FreeSWITCH's integer-second limit is checked against the native epoch
	// clock. The two-second argument can include its final partial tick.
	low, high := int(1.7*qaSampleRate), 3*qaSampleRate
	if early {
		low, high = voicewire.MinVoicemailPCMU, int(1.55*qaSampleRate)
	}
	if len(raw) < low || len(raw) > high || !qaIsTone(raw[0:160], 880) {
		t.Fatalf("closed native PCMU did not have expected duration or caller tone: bytes=%d early=%t", len(raw), early)
	}
	wav := qaMuLawWAV(raw)
	if string(wav[0:4]) != "RIFF" || binary.LittleEndian.Uint16(wav[20:22]) != 7 ||
		binary.LittleEndian.Uint32(wav[24:28]) != qaSampleRate || binary.LittleEndian.Uint32(wav[46:50]) != uint32(len(raw)) ||
		!bytes.Equal(wav[58:], raw) {
		t.Fatal("canonical WAV did not contain the exact closed caller PCMU")
	}
	t.Logf("matched cue, native start/closed stop, one write and canonical caller-only 8 kHz mu-law: bytes=%d early=%t", len(raw), early)
	if !early {
		if err := dialog.AwaitRemoteBye(ctx); err != nil {
			t.Fatal("caller did not reach its original matching native BYE")
		}
	}
	end := qaWaitVoicemailFact(t, ctx, events, "CHANNEL_HANGUP_COMPLETE", sameCaller).native
	if !early {
		elapsed := end.at.Sub(caller.at)
		if end.cause != "ALLOTTED_TIMEOUT" || elapsed < 18*time.Second || elapsed > 22*time.Second {
			t.Fatalf("recording changed the original native park cutoff: cause=%s duration=%s", end.cause, elapsed.Round(time.Millisecond))
		}
		t.Logf("original caller park cutoff preserved at %s", elapsed.Round(time.Millisecond))
	}
}

func qaMuLawWAV(raw []byte) []byte {
	result := make([]byte, 58+len(raw))
	copy(result[:4], "RIFF")
	binary.LittleEndian.PutUint32(result[4:8], uint32(len(result)-8))
	copy(result[8:16], "WAVEfmt ")
	binary.LittleEndian.PutUint32(result[16:20], 18)
	binary.LittleEndian.PutUint16(result[20:22], 7)
	binary.LittleEndian.PutUint16(result[22:24], 1)
	binary.LittleEndian.PutUint32(result[24:28], qaSampleRate)
	binary.LittleEndian.PutUint32(result[28:32], qaSampleRate)
	binary.LittleEndian.PutUint16(result[32:34], 1)
	binary.LittleEndian.PutUint16(result[34:36], 8)
	copy(result[38:42], "fact")
	binary.LittleEndian.PutUint32(result[42:46], 4)
	binary.LittleEndian.PutUint32(result[46:50], uint32(len(raw)))
	copy(result[50:54], "data")
	binary.LittleEndian.PutUint32(result[54:58], uint32(len(raw)))
	copy(result[58:], raw)
	return result
}

func qaHearVoicemailCue(conn *net.UDPConn, peer *net.UDPAddr, ctx context.Context) bool {
	deadline, _ := ctx.Deadline()
	_ = conn.SetReadDeadline(deadline)
	var packet [1200]byte
	seen := make(map[uint16]struct{})
	for {
		n, sender, err := conn.ReadFromUDP(packet[:])
		if err != nil {
			return false
		}
		if n != 172 || packet[0] != 0x80 || packet[1]&0x7f != 0 || sender.Port != peer.Port || !sender.IP.Equal(peer.IP) {
			continue
		}
		if qaIsTone(packet[12:n], 440) {
			seen[binary.BigEndian.Uint16(packet[2:4])] = struct{}{}
			if len(seen) == 12 {
				return true
			}
		}
	}
}

func qaIsTone(raw []byte, hz float64) bool {
	power := func(hz float64) (float64, float64) {
		var x, y, energy float64
		for i, s := range raw {
			u := ^s
			v := (((int(u&15) << 3) + 132) << int(u>>4&7)) - 132
			if u&128 != 0 {
				v = -v
			}
			f := float64(v)
			angle := 2 * math.Pi * hz * float64(i) / qaSampleRate
			x += f * math.Cos(angle)
			y += f * math.Sin(angle)
			energy += f * f
		}
		return x*x + y*y, energy
	}
	signal, total := power(hz)
	noise, _ := power(1320 - hz)
	return total > 0 && signal > total*float64(len(raw))/5 && signal > 8*noise
}

func qaRecordingRTP(ctx context.Context, conn *net.UDPConn, peer *net.UDPAddr) {
	var seed [10]byte
	_, _ = rand.Read(seed[:])
	sequence, timestamp := binary.BigEndian.Uint16(seed[:2]), binary.BigEndian.Uint32(seed[2:6])
	var packet [172]byte
	packet[0] = 0x80
	copy(packet[8:12], seed[6:])
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	var phase int
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		binary.BigEndian.PutUint16(packet[2:4], sequence)
		binary.BigEndian.PutUint32(packet[4:8], timestamp)
		for i := 12; i < len(packet); i++ {
			value := int(9000 * math.Sin(2*math.Pi*880*float64(phase)/qaSampleRate))
			sign := 0
			if value < 0 {
				value, sign = -value, 128
			}
			value += 132
			exponent := 7
			for mask := 0x4000; exponent > 0 && value&mask == 0; mask >>= 1 {
				exponent--
			}
			packet[i] = ^byte(sign | exponent<<4 | value>>(exponent+3)&15)
			phase = (phase + 1) % qaSampleRate
		}
		if conn.SetWriteDeadline(time.Now().Add(100*time.Millisecond)) != nil {
			return
		}
		if _, err := conn.WriteToUDP(packet[:], peer); err != nil {
			return
		}
		sequence++
		timestamp += 160
	}
}
