//go:build linux && securepauseqa

package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/url"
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
	if err := recording.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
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
	qualifyNativeReview(t, a.leg, b.leg, b.at, startEvent.at, stopEvent.at, input, output)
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

func securePauseRecorderFact(t *testing.T, conn net.Conn, reader *bufio.Reader, kind string,
	caller qaNativeTransferEvent, path string) securePauseNativeFact {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal("bound the exact native record event witness")
	}
	return readSecurePauseRecorderFact(t, reader, kind, caller, path)
}

func readSecurePauseRecorderFact(t *testing.T, r *bufio.Reader, kind string, a qaNativeTransferEvent, path string) securePauseNativeFact {
	frame, err := readESLFrame(r)
	var f map[string]json.RawMessage
	if err != nil || frame.contentType != "text/event-json" || json.Unmarshal(frame.body, &f) != nil {
		t.Fatal("missing recorder event")
	}
	field := func(k string) string {
		var v string
		json.Unmarshal(f[k], &v)
		decoded, _ := url.PathUnescape(v)
		return decoded
	}
	seq, e := strconv.ParseUint(field("Event-Sequence"), 10, 64)
	at, e2 := strconv.ParseInt(field("Event-Date-Timestamp"), 10, 64)
	if field("Event-Name") != kind || field("Core-UUID") != a.core || field("Unique-ID") != a.leg || field("Record-File-Path") != path || e != nil || e2 != nil || seq == 0 || at <= 0 {
		t.Fatalf("incorrect %s identity, path match=%t", kind, field("Record-File-Path") == path)
	}
	return securePauseNativeFact{seq, time.UnixMicro(at)}
}
func securePauseCreate(t *testing.T, r *os.Root, name string) os.FileInfo {
	f, e := r.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		t.Fatal(e)
	}
	s, e := f.Stat()
	if f.Close() != nil || e != nil {
		t.Fatal("capture stat")
	}
	return s
}
func securePauseRead(t *testing.T, r *os.Root, name string, orig os.FileInfo) []byte {
	f, e := r.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	s, e := f.Stat()
	if e != nil || !os.SameFile(orig, s) || s.Mode() != 0600 || s.Sys().(*syscall.Stat_t).Nlink != 1 || s.Size() > 80000 {
		t.Fatal("private inode mismatch")
	}
	data, e := io.ReadAll(io.LimitReader(f, 80001))
	if e != nil || int64(len(data)) != s.Size() {
		t.Fatal("unstable capture")
	}
	return data
}
func pauseTone(spec securePauseSpectrum) []byte {
	data := make([]byte, 160)
	for i := range data {
		v := 0.0
		for _, hz := range spec {
			v += 5000 * math.Sin(2*math.Pi*hz*float64(i)/8000)
		}
		n := int(math.Abs(v)) + 132
		exp := 0
		for n >= 256<<exp {
			exp++
		}
		data[i] = ^byte(exp<<4 | (n>>(exp+3))&15)
		if v < 0 {
			data[i] &= 127
		}
	}
	return data
}
func openSecurePauseLeg(t *testing.T, ctx context.Context, target localsip.Target, code string, tones [3]securePauseSpectrum, phase *atomic.Uint32) *qaTransferLeg {
	return qaOpenMediaLeg(t, ctx, target, code, 0, func(l *qaTransferLeg, c context.Context) {
		payloads := [3][]byte{pauseTone(tones[0]), pauseTone(tones[1]), pauseTone(tones[2])}
		p := make([]byte, 172)
		p[0] = 128
		rand.Read(p[2:12])
		tick := time.NewTicker(time.Millisecond * 20)
		defer tick.Stop()
		for {
			select {
			case <-c.Done():
				return
			case <-tick.C:
				binary.BigEndian.PutUint16(p[2:], binary.BigEndian.Uint16(p[2:])+1)
				binary.BigEndian.PutUint32(p[4:], binary.BigEndian.Uint32(p[4:])+160)
				copy(p[12:], payloads[phase.Load()])
				if _, e := l.rtp.WriteToUDP(p, l.peer); e != nil {
					return
				}
			}
		}
	})
}
func securePauseLive(t *testing.T, a, b *qaTransferLeg, phase int) {
	for i, l := range []*qaTransferLeg{a, b} {
		want := pauseTone([]securePauseSpectrum{securePauseB[phase], securePauseA[phase]}[i])
		l.rtp.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		var p [2048]byte
		for hits := 0; hits < 3; {
			n, addr, e := l.rtp.ReadFromUDP(p[:])
			if e != nil {
				t.Fatalf("missing live PCMU phase %d direction %d", phase, i)
			}
			if addr.String() == l.peer.String() && n == 172 && bytes.Equal(p[12:n], want) {
				hits++
			}
		}
	}
}
func verifySecurePauseCapture(t *testing.T, data []byte, s [3]securePauseSpectrum, start, mask, resume, stop securePauseControlTimes) {
	duration := time.Duration(len(data)) * time.Second / 8000
	if math.Abs((duration-stop.started.Sub(start.acknowledged)).Seconds()) > .15 || bytes.Contains(data, pauseTone(s[1])[:40]) {
		t.Fatalf("timeline or protected signal failure %v", duration)
	}
	lo := int(mask.acknowledged.Sub(start.started).Seconds()*8000) + 960
	hi := int(resume.started.Sub(start.acknowledged).Seconds()*8000) - 960
	if hi <= lo+3200 || hi >= len(data) || bytes.Count(data[:lo], pauseTone(s[0])) < 15 || bytes.Count(data[hi:], pauseTone(s[2])) < 10 {
		t.Fatal("missing unmasked media")
	}
	for _, v := range data[lo:hi] {
		if v != 255 && v != 127 {
			t.Fatalf("non-silent masked PCMU %x", v)
		}
	}
}
