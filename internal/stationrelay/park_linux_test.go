package stationrelay

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStationRelayParkCheckpoint(t *testing.T) {
	for _, scenario := range []string{"exact one read", "changed live commitment", "terminal during live check", "stream EOF during live check"} {
		t.Run(scenario, func(t *testing.T) {
			fixture := newNativeFixture(t)
			path, uid, gid := stationRelayTestDir(t)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			const challenge = "11111111-1111-4111-8111-111111111111"
			expected := ParkReadScope{Challenge: challenge, Tenant: fixture.scope.Tenant, Attempt: fixture.scope.Attempt,
				Runtime: fixture.scope.Runtime, Core: fixture.scope.Core, Generation: fixture.scope.Generation, Deadline: fixture.scope.Deadline}
			available := make(chan time.Time, 1)
			readAsked := make(chan struct{})
			terminal := make(chan struct{})
			relayDone := make(chan error, 1)
			var sessions atomic.Int32
			dial := parkTestDial(ctx, fixture, &sessions, readAsked, terminal, scenario)
			go func() {
				relayDone <- capturePark(ctx, fixture.scope, fixture.password, challenge, func() { close(fixture.dispatch) }, dial,
					func(ctx context.Context, expected ParkReadScope, park ParkCheckpoint, observedAt time.Time, gate *parkReadGate,
						current func(context.Context) bool) error {
						return servePark(ctx, path, uid, gid, uid, expected, park, observedAt, gate, current, func() { available <- observedAt })
					})
			}()
			var firstObservation time.Time
			select {
			case firstObservation = <-available:
			case err := <-relayDone:
				t.Fatalf("Park did not reach availability: %v", err)
			case <-ctx.Done():
				t.Fatal("Park relay did not become available")
			}
			if scenario == "exact one read" {
				foreign := expected
				foreign.Challenge = expected.Attempt
				if result, observedAt, err := readPark(ctx, path, uid, gid, foreign, false); err == nil ||
					result != (ParkCheckpoint{}) || !observedAt.IsZero() || sessions.Load() != 3 {
					t.Fatal("wrong challenge reached the live native status check or received a checkpoint")
				}
				got, observedAt, err := readPark(ctx, path, uid, gid, expected, false)
				if err != nil || !got.matches(expected) || got.Park.Leg != testLeg || got.Park.Sequence != 43 ||
					!got.Park.RawAt.Equal(fixture.parkAt) || !got.CommitAt.Equal(fixture.commitAt) {
					t.Fatalf("exact Park read did not match the observed station: %v", err)
				}
				if observedAt != firstObservation || !got.validObservation(observedAt, expected.Deadline) {
					t.Fatal("the one-use read replaced the first native Park observation time")
				}
				if data, err := json.Marshal(got); err != nil || strings.Contains(string(data), challenge) ||
					strings.Contains(string(data), fixture.scope.StatusMAC) || strings.Contains(string(data), fixture.scope.Digest) ||
					strings.Contains(string(data), "terminal") || strings.Contains(string(data), "observedAt") {
					t.Fatal("Park checkpoint value changed the existing CLI output")
				}
				if result, observedAt, err := readPark(ctx, path, uid, gid, expected, false); err == nil || result != (ParkCheckpoint{}) || !observedAt.IsZero() {
					t.Fatal("the same Park read succeeded twice")
				}
				if err := <-relayDone; err != nil {
					t.Fatal(err)
				}
			} else {
				readDone := make(chan error, 1)
				go func() {
					result, observedAt, err := readPark(ctx, path, uid, gid, expected, false)
					if result != (ParkCheckpoint{}) || !observedAt.IsZero() {
						readDone <- nil
						return
					}
					readDone <- err
				}()
				select {
				case <-readAsked:
				case <-ctx.Done():
					t.Fatal("authorized Park read did not request fresh native status")
				}
				if scenario != "changed live commitment" {
					close(terminal)
				}
				select {
				case err := <-readDone:
					if err == nil {
						t.Fatal("sealed station returned a Park checkpoint")
					}
				case <-time.After(400 * time.Millisecond):
					t.Fatal("native seal waited for the stalled fresh status reply")
				}
				if err := <-relayDone; err == nil || (scenario == "terminal during live check" && !errors.Is(err, errParkRelayTerminal)) {
					t.Fatalf("sealed Park relay returned the wrong outcome: %v", err)
				}
			}
			if sessions.Load() != 4 {
				t.Fatalf("Park relay used %d native connections, want boot, subscription, initial Park and exact read", sessions.Load())
			}
			if _, err := os.Lstat(filepath.Join(path, controlDir, socketName)); !os.IsNotExist(err) {
				t.Fatal("Park relay left its one-read socket published")
			}
		})
	}
}

func parkTestDial(ctx context.Context, fixture *nativeFixture, sessions *atomic.Int32, readAsked chan<- struct{}, terminal <-chan struct{}, scenario string) nativeDial {
	return func(context.Context) (net.Conn, error) {
		index := sessions.Add(1)
		client, server := net.Pipe()
		fixture.servers.Add(1)
		go func() {
			defer fixture.servers.Done()
			defer server.Close()
			_ = server.SetDeadline(time.Now().Add(3 * time.Second))
			switch index {
			case 1, 3:
				fixture.serve(ctx, server, int(index))
			case 2:
				if parkTestNativeAuth(server, fixture.password, nativeSubscription) != nil {
					return
				}
				if _, err := io.WriteString(server, testWatchOK); err != nil {
					return
				}
				select {
				case <-fixture.dispatch:
				case <-ctx.Done():
					return
				}
				for _, event := range fixture.events[:3] {
					body, _ := json.Marshal(event)
					if _, err := io.WriteString(server, testFrame("text/event-json", string(body))); err != nil {
						return
					}
				}
				select {
				case <-terminal:
					if scenario == "stream EOF during live check" || scenario == "stream EOF during continuation" {
						return
					}
					body, _ := json.Marshal(fixture.events[3])
					_, _ = io.WriteString(server, testFrame("text/event-json", string(body)))
				case <-ctx.Done():
					return
				}
				_, _ = server.Read(make([]byte, 1))
			case 4:
				s := fixture.scope
				command := "api poutine_station_guard status " + strings.Join([]string{s.Core, s.Runtime, s.Generation, s.Attempt, s.Digest, "0", "-", s.StatusMAC}, " ")
				if parkTestNativeAuth(server, fixture.password, command) != nil {
					return
				}
				close(readAsked)
				switch scenario {
				case "exact one read", "continue station", "stream EOF during continuation":
					_, _ = io.WriteString(server, testFrame("api/response", fixture.parkStatus+"\n"))
				case "changed live commitment":
					status := fixture.status("committed", testLeg, fixture.commitAt.Add(time.Microsecond))
					_, _ = io.WriteString(server, testFrame("api/response", status+"\n"))
				default:
					_, _ = server.Read(make([]byte, 1))
				}
			case 5, 6:
				if scenario != "continue station" && scenario != "stream EOF during continuation" {
					fixture.t.Error("unexpected native status request after report")
					return
				}
				s := fixture.scope
				command := "api poutine_station_guard status " + strings.Join([]string{s.Core, s.Runtime, s.Generation, s.Attempt, s.Digest, "0", "-", s.StatusMAC}, " ")
				if parkTestNativeAuth(server, fixture.password, command) != nil {
					return
				}
				status := fixture.parkStatus
				if index == 6 {
					status = fixture.terminalStatus
				}
				_, _ = io.WriteString(server, testFrame("api/response", status+"\n"))
			default:
				fixture.t.Error("Park relay dialed an unexpected native connection")
			}
		}()
		return client, nil
	}
}

func parkTestNativeAuth(conn net.Conn, password, request string) error {
	reader := bufio.NewReader(conn)
	read := func(want string) error {
		line, err := reader.ReadString('\n')
		blank, endErr := reader.ReadString('\n')
		if err != nil || endErr != nil || line != want+"\n" || blank != "\n" {
			return fmt.Errorf("unexpected native Park command")
		}
		return nil
	}
	if _, err := io.WriteString(conn, "Content-Type: auth/request\n\n"); err != nil {
		return err
	}
	if err := read("auth " + password); err != nil {
		return err
	}
	if _, err := io.WriteString(conn, testAuthOK); err != nil {
		return err
	}
	return read(request)
}
