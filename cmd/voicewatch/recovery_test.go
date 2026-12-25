package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestLateParkCannotReauthorizeTerminalLeg(t *testing.T) {
	for _, kind := range []string{"park", "station"} {
		t.Run(kind, func(t *testing.T) {
			now := time.Now().UTC().Truncate(time.Microsecond)
			s, err := loadDeliverySpool(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err = s.open(testCoreID, now); err != nil {
				t.Fatal(err)
			}
			ack := func() {
				event, ok := s.next()
				if !ok {
					t.Fatal("missing pending fact")
				}
				if err := s.acknowledge(voicewire.Receipt{ID: event.ID(), Outcome: "accepted"}); err != nil {
					t.Fatal(err)
				}
			}
			ack()
			observe := func(event observationEvent) {
				if err := s.observe(event, now); err != nil {
					t.Fatal(err)
				}
			}
			park := observationEvent{Kind: kind, LegID: testLegID, CoreID: testCore, At: now, Admission: true}
			end := park
			end.Kind, end.EndReason = "hangup", "caller_hangup"
			if kind == "station" {
				park.TokenDigest, _ = voicewire.StationDigest(strings.Repeat("a", 32))
				end.Kind, end.EndReason = "station_end", ""
			}
			observe(end)
			ack()
			observe(park)
			if len(s.parked) != 0 || len(s.state.Pending) != 0 {
				t.Fatal("late park restored an ended leg")
			}
			park.LegID = testLeg(3)
			for _, offset := range []time.Duration{3 * time.Second, -3 * time.Second} {
				park.At = now.Add(offset)
				observe(park)
			}
			if len(s.parked) != 0 || len(s.state.Pending) != 0 {
				t.Fatal("park outside observation clock tolerance")
			}
			park.At = now
			observe(park)
			if len(s.parked) != 1 {
				t.Fatal("fresh leg was suppressed")
			}
			event, _ := s.next()
			if err := s.acknowledge(voicewire.Receipt{ID: event.ID(), Outcome: "conflict"}); err != nil {
				t.Fatal(err)
			}
			observe(park)
			if len(s.parked) != 0 || len(s.state.Pending) != 0 {
				t.Fatal("conflicting fact restored eligibility")
			}
		})
	}
}

func TestRejectedRetirementFencesReplay(t *testing.T) {
	s, _, now := endFixture(t)
	if err := s.retire(now); err != nil {
		t.Fatal(err)
	}
	if err := s.open(testCoreID, now); err != nil {
		t.Fatal(err)
	}
	event, ok := s.next()
	if !ok || event.Kind != "retire" {
		t.Fatal("missing retirement")
	}
	if err := s.acknowledge(voicewire.Receipt{ID: event.ID(), Outcome: "stale"}); err == nil {
		t.Fatal("accepted stale retirement")
	}
	if _, ok := s.next(); ok || s.open(testCoreID, now) == nil {
		t.Fatal("released a generation after a rejected retirement")
	}
	restored, err := loadDeliverySpool(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := restored.next(); !ok || e != event {
		t.Fatal("lost rejected retirement on restart")
	}
}

func TestUnknownCommitStopsConcurrentCommands(t *testing.T) {
	s, c, now := endFixture(t)
	if err := os.WriteFile(filepath.Join(s.dir, deliveryStagingName), []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	write := func() error { t.Fatal("attempted a switch command in an uncertain state"); return nil }
	if err := s.dispatchEnd(c, now, write); err == nil {
		t.Fatal("ignored failed checkpoint")
	}
	if _, ok := s.endClaim(now); ok || s.open(testCoreID, now) == nil {
		t.Fatal("failed commit retained live authority")
	}
	if err := s.dispatchEnd(c, now, write); err != nil {
		t.Fatal(err)
	}
}

func TestObserverCommandAuthenticatesSwitchBoot(t *testing.T) {
	for _, boot := range []string{testCore, newCore, "unavailable"} {
		client, server := net.Pipe()
		_ = client.SetDeadline(time.Now().Add(time.Second))
		go func() {
			defer server.Close()
			expected := "api global_getvar core_uuid\n\n"
			data := make([]byte, len(expected))
			if _, err := io.ReadFull(server, data); err == nil && string(data) == expected {
				_, _ = fmt.Fprintf(server, "Content-Type: api/response\nContent-Length: %d\n\n%s", len(boot), boot)
			}
		}()
		ok := verifySwitchCore(client, bufio.NewReader(client), testCore)
		_ = client.Close()
		if ok != (boot == testCore) {
			t.Fatalf("incorrect switch acceptance for %s", boot)
		}
	}
	client := &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid claim left the observer")
		return nil, nil
	})}
	if _, ok := fetchBridgeCommand(t.Context(), client, voicewire.Claim{}); ok {
		t.Fatal("accepted unscoped claim")
	}
}
