package stationrelay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

func TestPhysicalNoAnswerGateDistinctUIDs(t *testing.T) {
	if os.Getenv("V2_TEST_NO_ANSWER_UID_GATE") != "1" || os.Geteuid() != 0 {
		t.Skip("requires disposable Linux with SETUID, SETGID and CHOWN")
	}
	path, err := os.MkdirTemp("", "no-answer-peer-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(path) })
	control := filepath.Join(path, controlDir)
	if err := os.Mkdir(control, 0750); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{control, path} {
		if err := unix.Chmod(dir, 02750); err != nil {
			t.Fatal(err)
		}
		if err := unix.Chown(dir, physicalNoAnswerObserver, physicalNoAnswerGateGID); err != nil {
			t.Fatal(err)
		}
	}
	p, grant, creds, _ := physicalAdmissionTestPlan()
	scope := physicalNoAnswerScope(p, grant, time.Now().UTC().Add(4*time.Second).Truncate(time.Microsecond), creds.SigningKey)
	input := struct {
		Plan  PhysicalNoAnswerPlan
		Scope PhysicalNoAnswerRecipientScope
	}{PhysicalNoAnswerPlan{CallbackNoAnswerScope: scope.CallbackNoAnswerScope, OperatorNonce: p.Challenge,
		Recipient: scope.Recipient, ReadinessNonce: scope.ReadinessNonce, OriginalDeadline: p.Deadline}, scope}
	launch := func(uid uint32) *exec.Cmd {
		child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestPhysicalNoAnswerGateUIDActor$")
		child.Env = append(os.Environ(), "V2_TEST_NO_ANSWER_UID_GATE_CHILD="+path)
		child.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: physicalNoAnswerGateGID, NoSetGroups: true}}
		child.Stdin = bytes.NewReader(noAnswerJSON(input))
		return child
	}
	observer := launch(physicalNoAnswerObserver)
	stdout, err := observer.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	observer.Stderr = os.Stderr
	if err := observer.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = observer.Process.Kill(); _ = observer.Wait() }()
	reader := bufio.NewReader(stdout)
	if line, err := reader.ReadString('\n'); line != "GATE READY\n" || err != nil {
		t.Fatalf("observer could not warm the cross-UID gate: %q %v", line, err)
	}
	if output, err := launch(physicalNoAnswerSender).CombinedOutput(); err != nil {
		t.Fatalf("cross-UID admission failed: %v %s", err, output)
	}
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := observer.Wait(); err != nil {
		t.Fatalf("cross-UID observer failed: %v %s", err, output)
	}
}

func TestPhysicalNoAnswerGateUIDActor(t *testing.T) {
	path := os.Getenv("V2_TEST_NO_ANSWER_UID_GATE_CHILD")
	if path == "" {
		t.Skip("subprocess fixture")
	}
	var input struct {
		Plan  PhysicalNoAnswerPlan
		Scope PhysicalNoAnswerRecipientScope
	}
	if err := json.NewDecoder(os.Stdin).Decode(&input); err != nil {
		t.Fatal(err)
	}
	endpoint := noAnswerGateEndpoint{path, physicalNoAnswerObserver, physicalNoAnswerGateGID, physicalNoAnswerSender}
	if os.Geteuid() == physicalNoAnswerObserver {
		_, _, err := endpoint.observe(t.Context(), input.Plan, func() { fmt.Println("GATE READY") }, func() {},
			func(_ context.Context, scope PhysicalNoAnswerRecipientScope, acknowledge func()) (voicewire.CallbackNoAnswerRecipient, error) {
				if scope != input.Scope {
					return voicewire.CallbackNoAnswerRecipient{}, errors.New("protected scope changed")
				}
				acknowledge()
				return voicewire.CallbackNoAnswerRecipient{}, nil
			})
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	gate, err := endpoint.open(t.Context(), input.Plan)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	if err := gate.Confirm(ctx, input.Scope); err != nil {
		t.Fatal(err)
	}
}

func TestPhysicalNoAnswerPrewarmUsesOriginalSubscription(t *testing.T) {
	p, grant, creds, _ := physicalAdmissionTestPlan()
	scope := physicalNoAnswerScope(p, grant, p.IssuedAt.Add(voicewire.CallbackStationBrowserReadyLimit), creds.SigningKey)
	client, native := net.Pipe()
	defer client.Close()
	defer native.Close()
	subscribed := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		reader := bufio.NewReader(native)
		if _, err := io.WriteString(native, "Content-Type: auth/request\n\n"); err != nil {
			return
		}
		exchanges := []struct{ request, response string }{
			{"auth " + creds.ESLPassword, testAuthOK},
			{"api global_getvar core_uuid", testFrame("api/response", scope.SwitchCore+"\n")},
			{noAnswerRecipientSubscription + " CHANNEL_PARK", "Content-Type: command/reply\nReply-Text: +OK event listener enabled json\n\n"},
		}
		for _, exchange := range exchanges {
			line, err := reader.ReadString('\n')
			blank, blankErr := reader.ReadString('\n')
			if err != nil || blankErr != nil || line != exchange.request+"\n" || blank != "\n" {
				t.Error("prewarm emitted an unexpected native request")
				return
			}
			if _, err := io.WriteString(native, exchange.response); err != nil {
				return
			}
		}
		close(subscribed)
		if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
			t.Error("prewarmed observer wrote an unexpected new native request on its subscription")
		}
	}()
	var dials int
	stream, err := preparePhysicalNoAnswerRecipient(t.Context(), scope.SwitchCore, creds.ESLPassword, func(context.Context) (net.Conn, error) {
		dials++
		return client, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-subscribed
	var calls int
	ctx, cancel := context.WithCancel(t.Context())
	_, err = stream.Capture(ctx, scope, func() { calls++; cancel() })
	_, second := stream.Capture(t.Context(), scope, func() { t.Error("consumed subscription acknowledged twice") })
	_ = stream.Close()
	<-done
	if err == nil || second == nil || dials != 1 || calls != 1 {
		t.Fatalf("unexpected prewarm ownership: dials=%d callbacks=%d first=%v second=%v", dials, calls, err, second)
	}
}

func TestPhysicalNoAnswerGateExactSocket(t *testing.T) {
	for _, mode := range []string{"exact", "wrong-plan", "wrong-peer", "no-subscription", "expired", "bad-scope"} {
		t.Run(mode, func(t *testing.T) {
			p, grant, creds, _ := physicalAdmissionTestPlan()
			readyUntil := p.IssuedAt.Add(voicewire.CallbackStationBrowserReadyLimit)
			scope := physicalNoAnswerScope(p, grant, readyUntil, creds.SigningKey)
			plan := PhysicalNoAnswerPlan{CallbackNoAnswerScope: scope.CallbackNoAnswerScope,
				OperatorNonce: p.Challenge, Recipient: scope.Recipient, ReadinessNonce: scope.ReadinessNonce, OriginalDeadline: p.Deadline}
			path := t.TempDir()
			if err := unix.Chmod(path, 0750); err != nil {
				t.Fatal(err)
			}
			control := filepath.Join(path, controlDir)
			if err := os.Mkdir(control, 0750); err != nil {
				t.Fatal(err)
			}
			if err := unix.Chmod(control, 02750); err != nil {
				t.Fatal(err)
			}
			endpoint := noAnswerGateEndpoint{path, uint32(os.Geteuid()), uint32(os.Getegid()), uint32(os.Geteuid())}
			if mode == "wrong-peer" {
				endpoint.senderUID++
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			listening := make(chan struct{})
			observed := make(chan error, 1)
			var captures, acknowledgments atomic.Int32
			go func() {
				got, _, err := endpoint.observe(ctx, plan, func() { close(listening) }, func() { acknowledgments.Add(1) },
					func(_ context.Context, input PhysicalNoAnswerRecipientScope, ready func()) (voicewire.CallbackNoAnswerRecipient, error) {
						captures.Add(1)
						if input != scope {
							t.Error("observer received the wrong protected scope")
						}
						if mode != "no-subscription" {
							ready()
						}
						return voicewire.CallbackNoAnswerRecipient{}, nil
					})
				if err == nil && got != scope {
					t.Error("observer returned the wrong acknowledged scope")
				}
				observed <- err
			}()
			select {
			case <-listening:
			case err := <-observed:
				t.Fatalf("observer did not prewarm: %v", err)
			}
			admissionPlan := plan
			if mode == "wrong-plan" {
				admissionPlan.OperatorNonce = p.Request
			}
			gate, err := endpoint.open(ctx, admissionPlan)
			if mode == "wrong-plan" || mode == "wrong-peer" {
				if err == nil {
					_ = gate.Close()
					t.Fatal("prewarm accepted a different plan or peer")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				if captures.Load() != 0 {
					t.Fatal("observer bound a scope before the final authorization packet")
				}
				forwardUntil := readyUntil.Add(-physicalNoAnswerMinimumReady - 10*time.Millisecond)
				if mode == "expired" {
					forwardUntil = time.Now().Add(-time.Millisecond)
				}
				input := scope
				if mode == "bad-scope" {
					input.ReadinessNonce = p.Request
				}
				forward, stop := context.WithDeadline(t.Context(), forwardUntil)
				confirmErr := gate.Confirm(forward, input)
				if (confirmErr == nil) != (mode == "exact") || gate.Confirm(forward, input) == nil {
					t.Fatalf("unexpected or repeated gate acknowledgment: %v", confirmErr)
				}
				stop()
				_ = gate.Close()
			}
			observerErr := <-observed
			wantCapture := mode == "exact" || mode == "no-subscription"
			if (observerErr == nil) != (mode == "exact") || (captures.Load() == 1) != wantCapture ||
				(acknowledgments.Load() == 1) != (mode == "exact") || errors.Is(observerErr, context.Canceled) {
				t.Fatalf("unexpected observer result: %v, capture=%d acknowledgment=%d", observerErr, captures.Load(), acknowledgments.Load())
			}
		})
	}
}
