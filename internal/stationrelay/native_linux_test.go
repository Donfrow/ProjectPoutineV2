package stationrelay

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testLeg     = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee"
	testOther   = "ffffffff-ffff-4fff-8fff-ffffffffffff"
	testAuthOK  = "Content-Type: command/reply\nReply-Text: +OK accepted\n\n"
	testWatchOK = "Content-Type: command/reply\nReply-Text: +OK event listener enabled json\n\n"
)

func TestStationRelayNativeQualifiesClocksAndCommands(t *testing.T) {
	f := newNativeFixture(t)
	f.repeatHangupCause(3, "NORMAL_CLEARING")
	ready := 0
	pair, err := capture(t.Context(), f.scope, f.password, func() { ready++; close(f.dispatch) }, f.dial)
	if err != nil {
		t.Fatal(err)
	}
	if ready != 1 || pair.Tenant != f.scope.Tenant || pair.Attempt != f.scope.Attempt || pair.Runtime != f.scope.Runtime ||
		pair.Core != f.scope.Core || pair.Generation != f.scope.Generation || pair.Park.Leg != testLeg || pair.Terminal.Leg != testLeg ||
		pair.Park.Sequence != 43 || pair.Terminal.Sequence != 47 || !pair.CommitAt.Equal(f.commitAt) ||
		!pair.Park.RawAt.Equal(f.parkAt) || !pair.Terminal.RawAt.Equal(f.terminalAt) || !pair.Terminal.RawAt.Before(pair.CommitAt) {
		t.Fatalf("unexpected sealed evidence %+v", pair)
	}
	encoded, err := json.Marshal(pair)
	if err != nil || strings.Contains(string(encoded), f.password) || strings.Contains(string(encoded), f.scope.StatusMAC) ||
		strings.Contains(string(encoded), f.scope.Digest) || strings.Contains(string(encoded), "secret-event-data") {
		t.Fatal("sealed evidence disclosed native source data")
	}
	f.assertConnections(t, 4)
}

func TestStationRelayNativeReturnsNoPartialProof(t *testing.T) {
	for _, test := range []struct {
		name         string
		mutate       func(*nativeFixture)
		wantReady    bool
		wantSessions int
	}{
		{"wrong boot before readiness", func(f *nativeFixture) { f.reportedBoot = testOther }, false, 1},
		{"misleading subscribe ack", func(f *nativeFixture) { f.subscribeReply = testAuthOK }, false, 2},
		{"boot changed", func(f *nativeFixture) { f.event(1)["Core-UUID"] = testOther }, true, 2},
		{"second candidate", func(f *nativeFixture) { f.event(1)["Unique-ID"] = testOther }, true, 2},
		{"wrong generation", func(f *nativeFixture) { f.event(1)["variable_poutine_station_generation"] = testOther }, true, 2},
		{"wrong context", func(f *nativeFixture) { f.event(2)["Caller-Context"] = "default" }, true, 2},
		{"mutable answer without commit", func(f *nativeFixture) { f.events = f.events[1:] }, true, 2},
		{"Park at cutoff", func(f *nativeFixture) { f.event(2)["Event-Date-Timestamp"] = micros(f.scope.Deadline) }, true, 2},
		{"native sequence conflict", func(f *nativeFixture) { f.event(2)["Event-Sequence"] = "42" }, true, 3},
		{"unrelated bridge before station", func(f *nativeFixture) {
			f.events = append([]any{nativeEvent{"Core-UUID": f.scope.Core, "Event-Name": "CHANNEL_BRIDGE", "Bridge-A-Unique-ID": testLeg}}, f.events...)
		}, true, 2},
		{"duplicate native header", func(f *nativeFixture) {
			f.events[1] = `{"Event-Name":"CHANNEL_ANSWER","Unique-ID":"x","Unique-ID":"y"}`
		}, true, 2},
		{"conflicting terminal cause", func(f *nativeFixture) { f.repeatHangupCause(3, "private-conflicting-value") }, true, 3},
		{"identical blank terminal cause", func(f *nativeFixture) {
			f.event(3)["Hangup-Cause"] = ""
			f.repeatHangupCause(3, "")
		}, true, 3},
		{"identical cause on Answer", func(f *nativeFixture) {
			f.event(1)["Hangup-Cause"] = "NORMAL_CLEARING"
			f.repeatHangupCause(1, "NORMAL_CLEARING")
		}, true, 2},
		{"wrong signed Park channel", func(f *nativeFixture) { f.parkStatus = f.status("committed", testOther, f.commitAt) }, true, 3},
		{"lost independent terminal", func(f *nativeFixture) { f.events = f.events[:3] }, true, 3},
		{"terminal raw before issuance", func(f *nativeFixture) {
			f.event(3)["Event-Date-Timestamp"] = micros(f.scope.IssuedAt.Add(-time.Microsecond))
		}, true, 3},
		{"terminal sequence not later", func(f *nativeFixture) { f.event(3)["Event-Sequence"] = "43" }, true, 3},
		{"wrong terminal commit", func(f *nativeFixture) {
			f.terminalStatus = f.status("terminal", testLeg, f.commitAt.Add(time.Microsecond))
		}, true, 4},
		{"oversize frame", func(f *nativeFixture) { f.events[1] = strings.Repeat("x", 128*1024+1) }, true, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newNativeFixture(t)
			test.mutate(f)
			ready := false
			pair, err := capture(t.Context(), f.scope, f.password, func() { ready = true; close(f.dispatch) }, f.dial)
			if err == nil || pair != (Pair{}) || ready != test.wantReady {
				t.Fatalf("expected no proof, ready=%v pair=%+v error=%v", ready, pair, err)
			}
			if strings.Contains(err.Error(), f.password) || strings.Contains(err.Error(), f.scope.StatusMAC) ||
				strings.Contains(err.Error(), "private-conflicting-value") {
				t.Fatal("native failure leaked a credential")
			}
			f.assertConnections(t, test.wantSessions)
		})
	}
}

func TestStationRelayNativeRejectsUnsafeProvisioningBeforeDial(t *testing.T) {
	f := newNativeFixture(t)
	for _, test := range []struct{ name, password, mac string }{
		{"password command injection", f.password + "\napi status", f.scope.StatusMAC},
		{"MAC command injection", f.password, strings.Repeat("a", 49) + "\napi uuid_kill"},
		{"missing password", "", f.scope.StatusMAC},
		{"zero MAC", f.password, strings.Repeat("0", 64)},
	} {
		t.Run(test.name, func(t *testing.T) {
			scope := f.scope
			scope.StatusMAC = test.mac
			pair, err := capture(t.Context(), scope, test.password, func() { t.Error("invalid scope became ready") }, f.dial)
			if err == nil || pair != (Pair{}) {
				t.Fatal("unsafe scope qualified")
			}
			f.assertConnections(t, 0)
		})
	}
}

type nativeFixture struct {
	t                            *testing.T
	scope                        Scope
	password                     string
	reportedBoot                 string
	subscribeReply               string
	parkStatus, terminalStatus   string
	commitAt, parkAt, terminalAt time.Time
	events                       []any
	dispatch                     chan struct{}
	mu                           sync.Mutex
	sessions                     int
	servers                      sync.WaitGroup
}

func newNativeFixture(t *testing.T) *nativeFixture {
	t.Helper()
	issued := time.Now().UTC().Add(-time.Second).Truncate(time.Microsecond)
	f := &nativeFixture{t: t, password: strings.Repeat("d", 64), dispatch: make(chan struct{}), subscribeReply: testWatchOK,
		scope: Scope{Tenant: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", Attempt: "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
			Runtime: "cccccccc-cccc-4ccc-8ccc-cccccccccccc", Core: "dddddddd-dddd-4ddd-8ddd-dddddddddddd",
			Generation: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaffff", Digest: strings.Repeat("e", 64), StatusMAC: strings.Repeat("f", 64),
			IssuedAt: issued, Deadline: issued.Add(6 * time.Second)},
		commitAt: issued.Add(100 * time.Millisecond), parkAt: issued.Add(50 * time.Millisecond),
		terminalAt: issued.Add(25 * time.Millisecond)}
	f.reportedBoot = f.scope.Core
	commit := nativeEvent{"Event-Name": "CUSTOM", "Event-Subclass": "poutine::station-answer-commit", "Core-UUID": f.scope.Core,
		"Unique-ID": testLeg, "Event-Sequence": "41", "Poutine-Station-Attempt": f.scope.Attempt,
		"Poutine-Station-Generation": f.scope.Generation, "Poutine-Station-Commit-UTC": micros(f.commitAt)}
	stationEvent := func(name, seq string, at time.Time) nativeEvent {
		return nativeEvent{"Event-Name": name, "Core-UUID": f.scope.Core, "Unique-ID": testLeg, "Event-Sequence": seq,
			"Event-Date-Timestamp": micros(at), "variable_poutine_station_attempt": f.scope.Attempt,
			"variable_poutine_station_generation": f.scope.Generation, "Caller-Context": "voice-callback-station",
			"Call-Direction": "inbound", "Answer-State": "answered", "variable_private_unrelated": "secret-event-data"}
	}
	terminal := stationEvent("CHANNEL_HANGUP_COMPLETE", "47", f.terminalAt)
	terminal["Hangup-Cause"] = "NORMAL_CLEARING"
	f.events = []any{commit, stationEvent("CHANNEL_ANSWER", "42", f.parkAt), stationEvent("CHANNEL_PARK", "43", f.parkAt), terminal}
	f.parkStatus, f.terminalStatus = f.status("committed", testLeg, f.commitAt), f.status("terminal", testLeg, f.commitAt)
	t.Cleanup(f.servers.Wait)
	return f
}

func micros(at time.Time) string { return strconv.FormatInt(at.UnixMicro(), 10) }

func (f *nativeFixture) status(state, leg string, at time.Time) string {
	return "+OK station-status " + state + " " + leg + " " + micros(at)
}

func (f *nativeFixture) event(i int) nativeEvent { return f.events[i].(nativeEvent) }

func (f *nativeFixture) repeatHangupCause(i int, independent string) {
	f.t.Helper()
	body, err := json.Marshal(f.events[i])
	if err != nil {
		f.t.Fatal(err)
	}
	// Put one cause before Event-Name so validation cannot depend on order.
	f.events[i] = `{"Hangup-Cause":` + strconv.Quote(independent) + "," + string(body[1:])
}

func (f *nativeFixture) assertConnections(t *testing.T, want int) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sessions != want {
		t.Fatalf("opened %d fake sessions, want %d", f.sessions, want)
	}
}

func (f *nativeFixture) dial(_ context.Context) (net.Conn, error) {
	f.mu.Lock()
	f.sessions++
	session := f.sessions
	f.mu.Unlock()
	client, server := net.Pipe()
	f.servers.Add(1)
	go func() {
		defer f.servers.Done()
		defer server.Close()
		_ = server.SetDeadline(time.Now().Add(3 * time.Second))
		f.serve(f.t.Context(), server, session)
	}()
	return client, nil
}

func (f *nativeFixture) serve(ctx context.Context, conn net.Conn, session int) {
	reader := bufio.NewReader(conn)
	readCommand := func(expected string) bool {
		line, err := reader.ReadString('\n')
		blank, endErr := reader.ReadString('\n')
		if err != nil || endErr != nil || line != expected+"\n" || blank != "\n" {
			f.t.Errorf("native session %d sent an unexpected command or framing", session)
			return false
		}
		return true
	}
	if _, err := io.WriteString(conn, "Content-Type: auth/request\n\n"); err != nil || !readCommand("auth "+f.password) {
		return
	}
	if _, err := io.WriteString(conn, testAuthOK); err != nil {
		return
	}
	switch session {
	case 1:
		if readCommand("api global_getvar core_uuid") {
			_, _ = io.WriteString(conn, testFrame("api/response", f.reportedBoot+"\n"))
		}
	case 2:
		if readCommand("event json CHANNEL_ANSWER CHANNEL_PARK CHANNEL_BRIDGE CHANNEL_HANGUP_COMPLETE CUSTOM poutine::station-answer-commit") {
			if _, err := io.WriteString(conn, f.subscribeReply); err != nil || f.subscribeReply != testWatchOK {
				return
			}
			select {
			case <-f.dispatch:
			case <-ctx.Done():
				return
			}
			for _, event := range f.events {
				body, raw := event.(string)
				if !raw {
					encoded, err := json.Marshal(event)
					if err != nil {
						f.t.Error(err)
						return
					}
					body = string(encoded)
				}
				if _, err := io.WriteString(conn, testFrame("text/event-json", body)); err != nil {
					return
				}
			}
		}
	case 3, 4:
		s := f.scope
		command := fmt.Sprintf("api poutine_station_guard status %s %s %s %s %s 0 - %s", s.Core, s.Runtime, s.Generation,
			s.Attempt, s.Digest, s.StatusMAC)
		if readCommand(command) {
			status := f.parkStatus
			if session == 4 {
				status = f.terminalStatus
			}
			_, _ = io.WriteString(conn, testFrame("api/response", status+"\n"))
		}
	default:
		f.t.Error("unexpected reconnect or additional native API request")
	}
}

func testFrame(kind, body string) string {
	return fmt.Sprintf("Content-Type: %s\nContent-Length: %d\n\n%s", kind, len(body), body)
}
