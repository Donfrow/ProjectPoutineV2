package stationrelay

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExpiredUncommittedRetirementFreeSWITCH(t *testing.T) {
	if os.Getenv("V2_CALLBACK_DISPOSABLE_CLAIM_RETIRE") != "1" {
		t.Skip("requires dedicated deny-all FreeSWITCH retirement rehearsal")
	}
	read := func(path string) string {
		t.Helper()
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal("the disposable native input is unavailable")
		}
		return strings.TrimSpace(string(body))
	}
	if os.Geteuid() != 65532 || os.Getegid() != 65532 ||
		read("/voice-runtime/fresh-claim-retire-fixture") != "disposable-uncommitted-claim" {
		t.Fatal("unrecognized private native rehearsal")
	}
	var key [32]byte
	if n, err := hex.Decode(key[:], []byte(read("/voice-runtime/station-qa-key"))); err != nil || n != 32 {
		t.Fatal("invalid disposable native signing key")
	}
	password := read("/voice-runtime/transfer-qa-credential")
	if !validHex(password) {
		t.Fatal("invalid disposable ESL password")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	f := newNativeFixture(t)
	f.scope.Runtime = read("/voice-runtime/station-qa-runtime")
	f.scope.Generation = read("/proc/sys/kernel/random/uuid")
	f.scope.Attempt = read("/proc/sys/kernel/random/uuid")
	f.scope.Tenant = read("/proc/sys/kernel/random/uuid")
	source := nativeSource{password: password, dial: func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	}}
	boot, err := source.api(ctx, "global_getvar core_uuid")
	if err != nil {
		t.Fatal("cannot read disposable switch boot")
	}
	f.scope.Core = boot
	f.scope.IssuedAt = time.Now().UTC().Truncate(time.Microsecond)
	f.scope.Deadline = f.scope.IssuedAt.Add(time.Second)
	macFor := func(control string) string {
		mac := hmac.New(sha256.New, key[:])
		_, _ = io.WriteString(mac, "station-v2 "+control)
		return hex.EncodeToString(mac.Sum(nil))
	}
	s := &f.scope
	status := strings.Join([]string{"status", s.Core, s.Runtime, s.Generation, s.Attempt, s.Digest, "0", "-"}, " ")
	s.StatusMAC = macFor(status)
	if !s.Valid() {
		t.Fatal("invalid disposable station scope")
	}
	command := func(control, want string) {
		t.Helper()
		actual, err := source.api(ctx, "poutine_station_guard "+control+" "+macFor(control))
		if err != nil || actual != want {
			t.Fatalf("unexpected response to fixed disposable native verb: %q, %v", actual, err)
		}
	}
	command(strings.Join([]string{"open", s.Core, s.Runtime, s.Generation, "-", "-", "0", "-"}, " "), "+OK station-ok")
	command(strings.Join([]string{"arm", s.Core, s.Runtime, s.Generation, s.Attempt, s.Digest,
		strconv.FormatInt(s.Deadline.UnixMicro(), 10), "ready"}, " "), "+OK station-ok")
	command(status, "+OK station-status armed - 0")
	time.Sleep(time.Until(s.Deadline) + 20*time.Millisecond)
	command(status, "+OK station-status armed - 0")
	if err := RetireExpiredUncommitted(ctx, *s, password, key); err != nil {
		t.Fatal(err)
	}
	command(status, "+OK station-status retired - 0")
	if err := RetireExpiredUncommitted(ctx, *s, password, key); err != nil {
		t.Fatal("verified native tombstone did not replay", err)
	}
	command(status, "+OK station-status retired - 0")
	t.Log("exact candidate authenticated armed - 0, native retirement ACK, retired - 0, stable replay, same idle core")
}

func TestExpiredUncommittedRetirement(t *testing.T) {
	for _, tt := range []struct {
		name, state, ack, readback, beforeCore, afterCore string
		wantRetire, wantSuccess                           bool
	}{
		{"one tombstone", "armed - 0", "+OK station-ok", "retired - 0", "", "", true, true},
		{"stable replay", "retired - 0", "", "retired - 0", "", "", false, true},
		{"known channel", "armed " + testLeg + " 0", "", "", "", "", false, false},
		{"known native commit", "committed " + testLeg + " 123456", "", "", "", "", false, false},
		{"unrecognized permit", "unknown - 0", "", "", "", "", false, false},
		{"failed native acknowledgement", "armed - 0", "-ERR station-identity", "", "", "", true, false},
		{"unconfirmed tombstone", "armed - 0", "+OK station-ok", "armed - 0", "", "", true, false},
		{"initial core mismatch", "armed - 0", "", "", testOther, "", false, false},
		{"post-retirement core mismatch", "armed - 0", "+OK station-ok", "retired - 0", "", testOther, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newNativeFixture(t)
			var key [32]byte
			copy(key[:], strings.Repeat("k", 32))
			s := f.scope
			nativeControl := "retire " + strings.Join([]string{s.Core, s.Runtime, s.Generation, "-", "-", "0", "-"}, " ")
			mac := hmac.New(sha256.New, key[:])
			_, _ = io.WriteString(mac, "station-v2 "+nativeControl)
			wantControl := "api poutine_station_guard " + nativeControl + " " + hex.EncodeToString(mac.Sum(nil))
			wantStatus := "api poutine_station_guard status " + strings.Join([]string{s.Core, s.Runtime, s.Generation, s.Attempt,
				s.Digest, "0", "-", s.StatusMAC}, " ")
			var mu sync.Mutex
			mutations, reads, boots := 0, 0, 0
			var servers sync.WaitGroup
			dial := func(context.Context) (net.Conn, error) {
				client, server := net.Pipe()
				servers.Add(1)
				go func() {
					defer servers.Done()
					defer server.Close()
					_ = server.SetDeadline(time.Now().Add(time.Second))
					reader := bufio.NewReader(server)
					_, _ = io.WriteString(server, "Content-Type: auth/request\n\n")
					auth, err := reader.ReadString('\n')
					blank, end := reader.ReadString('\n')
					if err != nil || end != nil || auth != "auth "+f.password+"\n" || blank != "\n" {
						return
					}
					_, _ = io.WriteString(server, testAuthOK)
					line, err := reader.ReadString('\n')
					blank, end = reader.ReadString('\n')
					if err != nil || end != nil || blank != "\n" {
						return
					}
					mu.Lock()
					var response string
					switch strings.TrimSuffix(line, "\n") {
					case "api global_getvar core_uuid":
						response = s.Core
						boots++
						if boots == 1 && tt.beforeCore != "" {
							response = tt.beforeCore
						}
						if boots == 2 && tt.afterCore != "" {
							response = tt.afterCore
						}
					case "api show channels count":
						response = "\n0 total.\n"
					case wantStatus:
						reads++
						response = "+OK station-status " + tt.state
						if reads > 1 {
							response = "+OK station-status " + tt.readback
						}
					case wantControl:
						mutations++
						response = tt.ack
					default:
						t.Error("unexpected native retirement command")
					}
					mu.Unlock()
					_, _ = io.WriteString(server, testFrame("api/response", response+"\n"))
				}()
				return client, nil
			}
			err := retireExpiredUncommitted(t.Context(), nativeSource{scope: s, password: f.password, dial: dial}, key)
			servers.Wait()
			if (err == nil) != tt.wantSuccess || (mutations == 1) != tt.wantRetire || mutations > 1 {
				t.Fatalf("retirement qualification err=%v, writes=%d", err, mutations)
			}
		})
	}
}
