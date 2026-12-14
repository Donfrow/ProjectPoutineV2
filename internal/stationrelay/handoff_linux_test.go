package stationrelay

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestStationExecutorHandoffSocket(t *testing.T) {
	t.Run("one_exact_handoff_with_malformed_packets_rejected", func(t *testing.T) {
		path, uid, gid := stationRelayTestDir(t)
		scope, capability := testHandoffScope()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		served := make(chan error, 1)
		go func() { served <- serveHandoff(ctx, path, uid, gid, uid, scope, capability, scope.Deadline) }()
		waitForHandoffSocket(t, path, ctx)
		conn := stationRelayTestDial(t, path)
		if _, err := conn.Write([]byte(handoffRequest)); err != nil {
			t.Fatal(err)
		}
		if err := stationRelayTestSend(conn, nil); err != nil {
			t.Fatal(err)
		}
		if err := conn.CloseWrite(); err != nil {
			t.Fatal(err)
		}
		if _, err := readPacket(conn, maxPacket); err == nil {
			t.Fatal("invalid empty trailing packet consumed the capability")
		}
		_ = conn.Close()
		readEnd, writeEnd, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer readEnd.Close()
		defer writeEnd.Close()
		for _, test := range []struct {
			name string
			body string
			oob  []byte
		}{
			{"SCM_RIGHTS", handoffRequest, unix.UnixRights(int(writeEnd.Fd()))},
			{"oversize with valid prefix", handoffRequest + strings.Repeat("x", maxPacket), nil},
		} {
			conn := stationRelayTestDial(t, path)
			if n, _, err := conn.WriteMsgUnix([]byte(test.body), test.oob, nil); err != nil || n != len(test.body) {
				t.Fatalf("send %s request: %v", test.name, err)
			}
			if err := conn.CloseWrite(); err != nil {
				t.Fatal(err)
			}
			if _, err := readPacket(conn, maxPacket); err == nil {
				t.Fatalf("%s request exposed a capability", test.name)
			}
			_ = conn.Close()
		}
		if err := writeEnd.Close(); err != nil {
			t.Fatal(err)
		}
		if err := readEnd.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, err := readEnd.Read(make([]byte, 1)); err != io.EOF {
			t.Fatalf("rejected SCM_RIGHTS descriptor was retained: %v", err)
		}
		got, err := readHandoff(ctx, path, uid, gid, scope, false)
		if err != nil || got != capability {
			t.Fatalf("exact authorized handoff did not succeed: %v", err)
		}
		if err := <-served; err != nil {
			t.Fatal(err)
		}
		readAgain, cancelAgain := context.WithTimeout(ctx, 50*time.Millisecond)
		defer cancelAgain()
		if got, err := readHandoff(readAgain, path, uid, gid, scope, false); err == nil || got != "" {
			t.Fatal("consumed handoff exposed a second capability")
		}
	})

	t.Run("wrong_kernel_uid_receives_nothing", func(t *testing.T) {
		path, uid, gid := stationRelayTestDir(t)
		scope, capability := testHandoffScope()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		served := make(chan error, 1)
		go func() { served <- serveHandoff(ctx, path, uid, gid, uid+1, scope, capability, scope.Deadline) }()
		if got, err := readHandoff(ctx, path, uid, gid, scope, false); err == nil || got != "" {
			t.Fatal("scope was delivered to the wrong connected Unix peer")
		}
		cancel()
		if err := <-served; err == nil {
			t.Fatal("wrong peer was accepted as a consumed delivery")
		}
	})

	t.Run("wrong_nonce_burns_exchange_without_returning_raw_capability", func(t *testing.T) {
		path, uid, gid := stationRelayTestDir(t)
		scope, capability := testHandoffScope()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		served := make(chan error, 1)
		go func() { served <- serveHandoff(ctx, path, uid, gid, uid, scope, capability, scope.Deadline) }()
		foreign := scope
		foreign.Nonce = scope.Attempt
		if got, err := readHandoff(ctx, path, uid, gid, foreign, false); err == nil || got != "" {
			t.Fatal("local SIP reader accepted a capability for a different scope")
		}
		if err := <-served; err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(filepath.Join(path, controlDir, socketName)); !os.IsNotExist(err) {
			t.Fatal("handoff was offered again after the first authenticated exchange")
		}
	})
}

func testHandoffScope() (HandoffScope, string) {
	capability := strings.Repeat("a", 64)
	digest := sha256.Sum256([]byte(capability))
	return HandoffScope{
		Nonce: "868173ca-dd81-4614-a254-b7fc0775a626", Attempt: "af20c4bf-59ec-4000-b66a-4b4f5326c8ac",
		Generation: "b2c8c933-a0a4-4294-8aaa-e0dde9dd09e5", TokenDigest: hex.EncodeToString(digest[:]),
		Deadline: time.Now().UTC().Truncate(time.Microsecond).Add(3 * time.Second),
	}, capability
}

func waitForHandoffSocket(t *testing.T, path string, ctx context.Context) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if info, err := os.Lstat(filepath.Join(path, controlDir, socketName)); err == nil && info.Mode()&os.ModeSocket != 0 {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatal("test handoff did not publish an endpoint")
		case <-ticker.C:
		}
	}
}
