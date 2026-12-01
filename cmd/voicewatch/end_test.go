package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func endFixture(t *testing.T) (*deliverySpool, voicewire.EndCommand, time.Time) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Microsecond)
	spool, err := loadDeliverySpool(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.open(testCoreID, now); err != nil {
		t.Fatal(err)
	}
	command := voicewire.EndCommand{Request: testLeg(9), BridgeCommand: voicewire.BridgeCommand{
		Attempt: newCore, Observation: spool.state.Active.Observation, Core: testCore,
		Caller: testLeg(1), Station: testLeg(2), Deadline: now.Add(8 * time.Second),
	}}
	spool.connected = map[string]connectedPair{
		command.Attempt: {command: command.BridgeCommand, deadline: now.Add(10 * time.Second)},
	}
	return spool, command, now
}

func TestEndDispatchFencesUnknownWritesAndDifferentPairs(t *testing.T) {
	spool, command, now := endFixture(t)
	writes := 0
	write := func() error {
		writes++
		restored, err := loadDeliverySpool(spool.dir)
		if err != nil || len(restored.state.EndDispatches) != 1 ||
			restored.state.EndDispatches[0].Command.Request != command.Request ||
			restored.state.EndDispatches[0].Command.Caller != command.Caller {
			t.Fatalf("kill write did not have a durable matching intent: %v", err)
		}
		return errors.New("unknown switch write result")
	}
	unrelated := command
	unrelated.Station = testLeg(3)
	otherRequest := command
	otherRequest.Request = testLeg(8)
	for _, candidate := range []voicewire.EndCommand{unrelated, command, command, otherRequest} {
		if err := spool.dispatchEnd(candidate, now, write); err != nil {
			t.Fatal(err)
		}
	}
	if writes != 1 {
		t.Fatalf("kill writes = %d, want one", writes)
	}
	restored, err := loadDeliverySpool(spool.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := restored.endClaim(now); ok {
		t.Fatal("disk ledger incorrectly re-established current media identity after restart")
	}
	if err := restored.dispatchEnd(command, now, write); err != nil || writes != 1 {
		t.Fatalf("restarted observer dispatched a prior-generation end: writes=%d err=%v", writes, err)
	}
}

func TestUnbridgeAndEitherTerminalLegInvalidateEnd(t *testing.T) {
	for _, test := range []struct {
		name, kind, leg, peer string
	}{
		{"reverse unbridge pair", "unbridged", testLeg(2), testLeg(1)},
		{"single-leg unbridge", "unbridged", testLeg(1), ""},
		{"caller ended", "hangup", testLeg(1), ""},
		{"station ended", "station_end", testLeg(2), ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			spool, command, now := endFixture(t)
			event := observationEvent{Kind: test.kind, CoreID: command.Core, LegID: test.leg, PeerID: test.peer, At: now}
			if test.kind == "hangup" {
				event.EndReason = "unknown_hangup"
			}
			if err := spool.observe(event, now); err != nil {
				t.Fatal(err)
			}
			if _, ok := spool.endClaim(now); ok {
				t.Fatal("ended pair remained eligible for an end claim")
			}
			if err := spool.dispatchEnd(command, now, func() error {
				t.Fatal("ended pair received a switch command")
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEndPreflightRequiresReciprocalSwitchPeers(t *testing.T) {
	for _, reciprocal := range []bool{false, true} {
		t.Run(fmt.Sprint(reciprocal), func(t *testing.T) {
			_, command, _ := endFixture(t)
			client, server := net.Pipe()
			defer client.Close()
			for _, conn := range []net.Conn{client, server} {
				if err := conn.SetDeadline(time.Now().Add(2 * time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			answered := make(chan error, 1)
			go func() {
				defer server.Close()
				reader := bufio.NewReader(server)
				callerPeer := command.Caller
				if !reciprocal {
					callerPeer = testLeg(3)
				}
				for _, lookup := range []struct{ leg, peer string }{
					{command.Caller, command.Station}, {command.Station, callerPeer},
				} {
					want := "api uuid_getvar " + lookup.leg + " bridge_uuid\n\n"
					raw := make([]byte, len(want))
					if _, err := io.ReadFull(reader, raw); err != nil || string(raw) != want {
						answered <- fmt.Errorf("unexpected peer lookup: %v", err)
						return
					}
					if _, err := fmt.Fprintf(server, "Content-Type: api/response\nContent-Length: %d\n\n%s",
						len(lookup.peer), lookup.peer); err != nil {
						answered <- err
						return
					}
				}
				answered <- nil
			}()
			if actual := verifySwitchPeers(client, bufio.NewReader(client), command.BridgeCommand); actual != reciprocal {
				t.Fatalf("peer preflight = %v, want %v", actual, reciprocal)
			}
			if err := <-answered; err != nil {
				t.Fatal(err)
			}
		})
	}
}
