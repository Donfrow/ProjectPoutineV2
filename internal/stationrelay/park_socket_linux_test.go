package stationrelay

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestStationRelayParkObservationClock(t *testing.T) {
	start := time.Unix(1_700_000_000, 0).UTC()
	deadline := start.Add(3 * time.Second)
	raw := start.Add(time.Second)
	commit := start.Add(2 * time.Second)
	for _, scenario := range []struct {
		name       string
		raw        time.Time
		commit     time.Time
		observedAt time.Time
		valid      bool
	}{
		{"valid cached Park before signed commitment", raw, commit, commit, true},
		{"valid signed commitment before Park", commit, raw, commit, true},
		{"precedes signed commitment", raw, commit, raw, false},
		{"precedes raw Park", commit, raw, raw, false},
		{"zero", raw, commit, time.Time{}, false},
		{"sub-microsecond", raw, commit, commit.Add(time.Nanosecond), false},
		{"exact deadline", raw, commit, deadline, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			checkpoint := ParkCheckpoint{Park: Fact{RawAt: scenario.raw}, CommitAt: scenario.commit}
			if checkpoint.validObservation(scenario.observedAt, deadline) != scenario.valid {
				t.Fatal("unexpected validation of independent native clocks")
			}
		})
	}
}

func TestStationRelayParkLostResultCannotReopen(t *testing.T) {
	fixture := newNativeFixture(t)
	path, uid, gid := stationRelayTestDir(t)
	expected := ParkReadScope{
		Challenge: "11111111-1111-4111-8111-111111111111", Tenant: fixture.scope.Tenant,
		Attempt: fixture.scope.Attempt, Runtime: fixture.scope.Runtime, Core: fixture.scope.Core,
		Generation: fixture.scope.Generation, Deadline: fixture.scope.Deadline,
	}
	checkpoint := ParkCheckpoint{Tenant: expected.Tenant, Attempt: expected.Attempt, Runtime: expected.Runtime,
		Core: expected.Core, Generation: expected.Generation, Park: Fact{Leg: testLeg, Sequence: 43, RawAt: fixture.parkAt}, CommitAt: fixture.commitAt}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	available, checking, allow := make(chan struct{}), make(chan struct{}), make(chan struct{})
	result := make(chan error, 1)
	var gate parkReadGate
	go func() {
		observedAt := time.Now().UTC().Truncate(time.Microsecond)
		result <- servePark(ctx, path, uid, gid, uid, expected, checkpoint, observedAt, &gate, func(ctx context.Context) bool {
			close(checking)
			select {
			case <-allow:
				return true
			case <-ctx.Done():
				return false
			}
		}, func() { close(available) })
	}()
	select {
	case <-available:
	case err := <-result:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("Park socket was never available")
	}
	connect := func(version int) *net.UnixConn {
		t.Helper()
		fd, err := openControlDir(path, uid, gid)
		if err != nil {
			t.Fatal(err)
		}
		defer unix.Close(fd)
		socket := &net.UnixAddr{Name: pinnedSocketPath(fd), Net: "unixpacket"}
		conn, err := net.DialUnix("unixpacket", nil, socket)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		body, err := json.Marshal(parkSocketRequest{Version: version, Scope: expected})
		if err != nil {
			t.Fatal(err)
		}
		if n, err := conn.Write(body); err != nil || n != len(body) || conn.CloseWrite() != nil {
			t.Fatal("could not send fixture Park packet")
		}
		return conn
	}
	invalid := connect(2)
	if n, err := invalid.Read(make([]byte, maxPacket)); n != 0 || err == nil {
		t.Fatal("malformed Park packet received data")
	}
	_ = invalid.Close()
	exact := connect(1)
	select {
	case <-checking:
	case <-ctx.Done():
		t.Fatal("valid read did not reach current native status")
	}
	if err := exact.Close(); err != nil {
		t.Fatal(err)
	}
	close(allow)
	if err := <-result; err == nil || !strings.Contains(err.Error(), "delivery was unconfirmed") {
		t.Fatalf("expected loss after consuming the authorized read, got %v", err)
	}
	if got, observedAt, err := readPark(ctx, path, uid, gid, expected, false); err == nil || got != (ParkCheckpoint{}) || !observedAt.IsZero() {
		t.Fatal("a retry after delivery loss received another Park observation")
	}
}
