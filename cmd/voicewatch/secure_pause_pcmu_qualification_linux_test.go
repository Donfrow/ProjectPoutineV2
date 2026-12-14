//go:build linux && securepauseqa

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
)

const securePauseCaptureDir = "/voice-runtime/secure-pause-capture"
const securePauseRate = 8000
const securePauseFrame = 160

type securePauseSpectrum [3]float64

// The first frequency distinguishes each direction and phase. The two
// remaining frequencies form a real in-band DTMF tone in the PCMU waveform.
var securePauseA = [3]securePauseSpectrum{{300, 697, 1209}, {400, 770, 1336}, {500, 852, 1477}}
var securePauseB = [3]securePauseSpectrum{{1000, 941, 1477}, {1100, 697, 1209}, {1600, 770, 1336}}

func TestNativeSecurePausePCMUQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_SECURE_PAUSE_QA") != "1" {
		t.Skip("requires the isolated native secure pause switch")
	}
	password := os.Getenv("V2_VOICE_SECURE_PAUSE_QA_PASSWORD")
	if !eslValidPassword(password) || os.Geteuid() != 65532 {
		t.Fatal("secure pause qualification requires its disposable switch identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
	t.Cleanup(cancel)
	info, err := os.Lstat(securePauseCaptureDir)
	if err != nil || !info.IsDir() || info.Mode() != os.ModeDir|0700 || info.Sys().(*syscall.Stat_t).Uid != 65532 {
		t.Fatal("native secure pause capture directory is outside its private boundary")
	}
	root, err := os.OpenRoot(securePauseCaptureDir)
	if err != nil {
		t.Fatal("open private native secure pause capture directory")
	}
	defer root.Close()
	base := newObservationID()
	if !eslUUID(base) {
		t.Fatal("invalid native recorder identifier")
	}
	path := filepath.Join(securePauseCaptureDir, base)
	inName, outName := base+"-in.PCMU", base+"-out.PCMU"
	inodeA := securePauseCreate(t, root, inName)
	defer root.Remove(inName)
	inodeB := securePauseCreate(t, root, outName)
	defer root.Remove(outName)
	block := base + "-blocked"
	securePauseCreate(t, root, block)
	defer root.Remove(block)

	native := qaTransferEvents(t, ctx, password)
	recording, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal("connect independent native recording witness")
	}
	defer recording.Close()
	if eslCommand(recording, reader, "event json RECORD_START RECORD_STOP\n\n") != nil {
		t.Fatal("subscribe independent native recording witness")
	}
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
	securePauseControl(t, ctx, password, a.leg, "start", filepath.Join(securePauseCaptureDir, block, base), false)
	securePauseControl(t, ctx, password, a.leg, "mask", path, false)
	start := securePauseControl(t, ctx, password, a.leg, "start", path, true)
	startEvent := securePauseRecorderFact(t, recording, reader, "RECORD_START", a, path)
	securePauseControl(t, ctx, password, b.leg, "mask", path, false)
	securePauseControl(t, ctx, password, a.leg, "mask", path+"-missing", false)
	qaWait(t, ctx, 700*time.Millisecond)

	mask := securePauseControl(t, ctx, password, a.leg, "mask", path, true)
	phase.Store(1)
	securePauseLive(t, caller, station, 1)
	qaWait(t, ctx, 670*time.Millisecond)
	phase.Store(2)
	// Drain any protected source frames before allowing the recorder to resume.
	qaWait(t, ctx, 100*time.Millisecond)
	unmask := securePauseControl(t, ctx, password, a.leg, "unmask", path, true)
	securePauseLive(t, caller, station, 2)
	qaWait(t, ctx, 500*time.Millisecond)
	stop := securePauseControl(t, ctx, password, a.leg, "stop", path, true)
	stopEvent := securePauseRecorderFact(t, recording, reader, "RECORD_STOP", a, path)
	if stopEvent.sequence <= startEvent.sequence || stopEvent.at.Before(startEvent.at) || stopEvent.at.Sub(startEvent.at) < 2*time.Second {
		t.Fatal("native recorder did not prove an ordered continuous start/stop window")
	}
	securePauseControl(t, ctx, password, a.leg, "unmask", path, false)
	if err := recording.SetReadDeadline(time.Now().Add(100*time.Millisecond)); err != nil {
		t.Fatal("bound duplicate native recording event check")
	}
	if _, err := readESLFrame(reader); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("native recorder produced another event or the witness ended unexpectedly")
	}

	input := securePauseRead(t, root, inName, inodeA)
	output := securePauseRead(t, root, outName, inodeB)
	maskMin := unmask.started.Sub(mask.acknowledged)
	for i, capture := range [][]byte{input, output} {
		var signal = securePauseA
		if i == 1 {
			signal = securePauseB
		}
		verifySecurePauseCapture(t, capture, signal, start, mask, unmask, stop)
	}
	if durationDifference := math.Abs(float64(len(input) - len(output))); durationDifference > 4*securePauseFrame {
		t.Fatal("recorded native directions did not preserve one common continuous timeline")
	}
	peerBye := make(chan error, 1)
	go func() { peerBye <- station.sip.AwaitRemoteBye(ctx) }()
	if err := caller.sip.TerminateConfirmed(ctx); err != nil {
		t.Fatal("original caller BYE did not complete")
	}
	qaAwaitHoldBye(t, ctx, peerBye)
	seen := make(map[string]bool, 2)
	for len(seen) < 2 {
		end := qaTransferEvent(t, ctx, native, "exact original call terminal", func(event qaNativeTransferEvent) bool {
			return event.kind == "CHANNEL_HANGUP_COMPLETE" && event.core == a.core && (event.leg == a.leg || event.leg == b.leg)
		})
		seen[end.leg] = true
	}
	if root.Remove(inName) != nil || root.Remove(outName) != nil || root.Remove(block) != nil {
		t.Fatal("secure pause did not discard private fixture media")
	}
	t.Logf("SECURE_PAUSE_PCMU_VERIFIED %d %x %x %d %d", maskMin.Milliseconds(), sha256.Sum256(input), sha256.Sum256(output),
		len(input)*1000/securePauseRate, len(output)*1000/securePauseRate)
}

type securePauseControlTimes struct{ started, acknowledged time.Time }

func securePauseControl(t *testing.T, ctx context.Context, password, leg, action, path string, wantOK bool) securePauseControlTimes {
	t.Helper()
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal("connect to the isolated native record command")
	}
	defer conn.Close()
	started := time.Now()
	reply, err := boundedESLAPI(conn, reader, "uuid_record "+leg+" "+action+" "+path)
	acknowledged := time.Now()
	if err != nil || (wantOK && reply != "+OK Success") || (!wantOK && !strings.HasPrefix(reply, "-ERR Cannot ")) {
		t.Fatalf("unexpected native recorder %s outcome for expected success=%t", action, wantOK)
	}
	return securePauseControlTimes{started: started, acknowledged: acknowledged}
}

type securePauseNativeFact struct {
	sequence uint64
	at       time.Time
}

func securePauseRecorderFact(t *testing.T, conn net.Conn, reader interface{ Read([]byte) (int, error) }, kind string,
	caller qaNativeTransferEvent, path string) securePauseNativeFact {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal("bound the exact native record event witness")
	}
	return readSecurePauseRecorderFact(t, reader, kind, caller, path)
}
