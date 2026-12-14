package stationrelay

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestStationRelaySocket(t *testing.T) {
	t.Run("immutable_pair_and_one_fixed_request", func(t *testing.T) {
		path, uid, gid := stationRelayTestDir(t)
		pair := stationRelayTestPair()
		stationRelayTestServer(t, path, uid, gid, uid, pair)
		for range 2 {
			got, err := readPair(t.Context(), path, uid, gid)
			if err != nil || got != pair {
				t.Fatalf("read exact immutable pair: %+v, %v", got, err)
			}
		}
		for _, packets := range [][]string{
			{"station-relay/2\n"}, {"api uuid_kill"}, {readRequest, "status"},
			{readRequest, "", "status"},
			{strings.Repeat("x", 2*maxPacket)},
		} {
			conn := stationRelayTestDial(t, path)
			for _, packet := range packets {
				if err := stationRelayTestSend(conn, []byte(packet)); err != nil && !errors.Is(err, unix.EPIPE) && !errors.Is(err, unix.ECONNRESET) {
					t.Fatal(err)
				}
			}
			_ = conn.CloseWrite()
			if _, err := readPacket(conn, maxPacket); err == nil {
				t.Fatal("invalid or extra request received a pair")
			}
			_ = conn.Close()
		}
		if got, err := readPair(t.Context(), path, uid, gid); err != nil || got != pair {
			t.Fatalf("invalid request changed publication: %+v, %v", got, err)
		}
	})

	t.Run("kernel_peer_identity_in_both_directions", func(t *testing.T) {
		path, uid, gid := stationRelayTestDir(t)
		wrongUID := uid + 1
		stationRelayTestServer(t, path, uid, gid, wrongUID, stationRelayTestPair())
		if got, err := readPair(t.Context(), path, uid, gid); err == nil || got != (Pair{}) {
			t.Fatalf("untrusted witness received evidence: %+v, %v", got, err)
		}
		conn := stationRelayTestDial(t, path)
		defer conn.Close()
		if !peerUID(conn, uid) || peerUID(conn, wrongUID) {
			t.Fatal("witness peer check accepted a different UID or rejected the actual UID")
		}
	})

	t.Run("partial_malformed_and_oversize_publications", func(t *testing.T) {
		pair := stationRelayTestPair()
		body, err := json.Marshal(readResponse{Version: 1, Pair: pair})
		if err != nil {
			t.Fatal(err)
		}
		for _, test := range []struct {
			name    string
			packets [][]byte
		}{
			{"truncated", [][]byte{body[:len(body)/2]}},
			{"multiple", [][]byte{body, body}},
			{"empty_then_extra", [][]byte{body, nil, body}},
			{"oversize", [][]byte{[]byte(strings.Repeat("x", maxPacket+1))}},
			{"noncanonical", [][]byte{append([]byte(" "), body...)}},
			{"secret_field", [][]byte{[]byte(strings.TrimSuffix(string(body), "}") + `,"digest":"not-allowed"}`)}},
		} {
			t.Run(test.name, func(t *testing.T) {
				path, uid, gid := stationRelayTestDir(t)
				dir, err := openControlDir(path, uid, gid)
				if err != nil {
					t.Fatal(err)
				}
				defer unix.Close(dir)
				listener, err := listenPair(dir, uid, gid)
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
				if err := listener.SetDeadline(time.Now().Add(packetBudget)); err != nil {
					t.Fatal(err)
				}
				served := make(chan error, 1)
				go func() {
					served <- stationRelayTestRespond(listener, test.packets)
				}()
				if got, err := readPair(t.Context(), path, uid, gid); err == nil || got != (Pair{}) {
					t.Fatalf("invalid fixture response accepted: %+v, %v", got, err)
				}
				if err := <-served; err != nil {
					t.Fatalf("test peer could not serve response: %v", err)
				}
			})
		}
	})

	t.Run("private_path_and_no_stale_replacement", func(t *testing.T) {
		path, uid, gid := stationRelayTestDir(t)
		protected := filepath.Join(path, controlDir)
		socket := filepath.Join(protected, socketName)
		other := filepath.Join(t.TempDir(), "original")
		if err := os.WriteFile(other, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, socket); err != nil {
			t.Fatal(err)
		}
		if _, err := readPair(t.Context(), path, uid, gid); err == nil {
			t.Fatal("read followed socket symlink")
		}
		if err := servePair(t.Context(), path, uid, gid, uid, stationRelayTestPair()); !errors.Is(err, unix.EADDRINUSE) {
			t.Fatalf("listener replaced the existing path: %v", err)
		}
		if data, err := os.ReadFile(other); err != nil || string(data) != "preserve" {
			t.Fatalf("symlink target changed: %q, %v", data, err)
		}
		if err := os.Remove(socket); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, 0770); err != nil {
			t.Fatal(err)
		}
		if _, err := openControlDir(path, uid, gid); err == nil {
			t.Fatal("group-writable mount accepted")
		}
		if err := os.Chmod(path, 0750); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(protected, protected+"-real"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(protected+"-real", protected); err != nil {
			t.Fatal(err)
		}
		if _, err := openControlDir(path, uid, gid); err == nil {
			t.Fatal("control directory symlink accepted")
		}
	})

	t.Run("incomplete_pair_never_published", func(t *testing.T) {
		path, uid, gid := stationRelayTestDir(t)
		for _, mutate := range []func(*Pair){
			func(p *Pair) { p.Terminal = Fact{} },
			func(p *Pair) { p.Terminal.Leg = p.Generation },
			func(p *Pair) { p.Park.Leg, p.Terminal.Leg = p.Attempt, p.Attempt },
			func(p *Pair) { p.Terminal.Sequence = p.Park.Sequence },
			func(p *Pair) { p.CommitAt = time.Time{} },
			func(p *Pair) { p.Park.RawAt = p.Park.RawAt.Add(time.Nanosecond) },
		} {
			pair := stationRelayTestPair()
			mutate(&pair)
			if err := servePair(t.Context(), path, uid, gid, uid, pair); err == nil {
				t.Fatal("published invalid pair")
			}
		}
		if _, err := os.Lstat(filepath.Join(path, controlDir, socketName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("socket exists without complete pair: %v", err)
		}
	})
}

func stationRelayTestPair() Pair {
	at := time.UnixMicro(1700000000000020).UTC()
	leg := "ca6c283d-6497-4d48-8b35-cf5224a1e866"
	return Pair{
		Tenant: "868173ca-dd81-4614-a254-b7fc0775a626", Attempt: "af20c4bf-59ec-4000-b66a-4b4f5326c8ac",
		Runtime: "b2c8c933-a0a4-4294-8aaa-e0dde9dd09e5", Core: "241076c4-a4c9-4a74-be02-b834d292fbfd",
		Generation: "e5b2f318-eed9-4cf5-9c88-8e42efea3890", CommitAt: at.Add(-time.Microsecond),
		Park: Fact{Leg: leg, Sequence: 10, RawAt: at}, Terminal: Fact{Leg: leg, Sequence: 13, RawAt: at.Add(time.Microsecond)},
	}
}

func stationRelayTestDir(t *testing.T) (string, uint32, uint32) {
	t.Helper()
	path := t.TempDir()
	if err := os.Chmod(path, 0750); err != nil {
		t.Fatal(err)
	}
	control := filepath.Join(path, controlDir)
	if err := os.Mkdir(control, 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(control, 0750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	return path, uint32(os.Geteuid()), uint32(os.Getegid())
}

func stationRelayTestServer(t *testing.T, path string, uid, gid, peer uint32, pair Pair) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan error, 1)
	go func() { result <- servePair(ctx, path, uid, gid, peer, pair) }()
	t.Cleanup(func() {
		cancel()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Errorf("station relay server shutdown: %v", err)
		}
	})
	deadline := time.Now().Add(packetBudget)
	dir, err := openControlDir(path, uid, gid)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("unixpacket", pinnedSocketPath(dir), time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("station relay did not start")
}

func stationRelayTestDial(t *testing.T, path string) *net.UnixConn {
	t.Helper()
	dir, err := openControlDir(path, uint32(os.Geteuid()), uint32(os.Getegid()))
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	conn, err := net.DialTimeout("unixpacket", pinnedSocketPath(dir), packetBudget)
	if err != nil {
		t.Fatal(err)
	}
	unixConn := conn.(*net.UnixConn)
	if err := unixConn.SetDeadline(time.Now().Add(packetBudget)); err != nil {
		_ = unixConn.Close()
		t.Fatal(err)
	}
	return unixConn
}

func stationRelayTestRespond(listener *net.UnixListener, packets [][]byte) error {
	conn, err := listener.AcceptUnix()
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(packetBudget)); err != nil {
		return err
	}
	if _, err := readPacket(conn, len(readRequest)); err != nil {
		return err
	}
	for _, packet := range packets {
		if err := stationRelayTestSend(conn, packet); err != nil && !errors.Is(err, unix.EPIPE) && !errors.Is(err, unix.ECONNRESET) {
			return err
		}
	}
	return nil
}

func stationRelayTestSend(conn *net.UnixConn, packet []byte) error {
	if len(packet) != 0 {
		_, err := conn.Write(packet)
		return err
	}
	// net.Conn.Write can optimize an empty write away. Issue sendmsg so the
	// receiving socket encounters an actual queued zero-length record.
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var sendErr error
	if err := raw.Write(func(fd uintptr) bool {
		_, sendErr = unix.SendmsgN(int(fd), packet, nil, nil, unix.MSG_NOSIGNAL)
		return !errors.Is(sendErr, unix.EAGAIN)
	}); err != nil {
		return err
	}
	return sendErr
}
