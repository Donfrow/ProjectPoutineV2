package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

func TestPhysicalTransferRegistrationExactAck(t *testing.T) {
	gate, challenge, ack := newPhysicalTransferRegistrationTestPipes(t)
	grant := registrationTestGrant(2 * time.Second)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- gate.acknowledge(ctx, grant) }()

	line := readPhysicalTransferRegistrationTestChallenge(t, challenge)
	var frame physicalTransferRegistrationChallenge
	if err := json.Unmarshal(line, &frame); err != nil {
		t.Fatal(err)
	}
	frameBytes, _ := json.Marshal(frame)
	grantBytes, _ := json.Marshal(grant)
	digest := sha256.Sum256(grantBytes)
	nonce, nonceErr := hex.DecodeString(frame.Nonce)
	if !bytes.Equal(line, append(frameBytes, '\n')) || frame.GrantDigest != hex.EncodeToString(digest[:]) ||
		frame.Attempt != grant.Attempt || !frame.ExecuteUntil.Equal(*grant.ExecuteUntil) || nonceErr != nil || len(nonce) != 16 ||
		bytes.Contains(line, []byte(grant.Station)) || bytes.Contains(line, []byte(grant.ReadinessDigest)) {
		t.Fatal("challenge did not contain only the original transfer's redacted commitment")
	}
	select {
	case err := <-result:
		t.Fatalf("transfer passed the gate before acknowledgement: %v", err)
	default:
	}
	body := registrationTestAck(t, line)
	writeRegistrationTestAck(t, ack, body[:len(body)/2])
	writeRegistrationTestAck(t, ack, body[len(body)/2:])
	select {
	case err := <-result:
		t.Fatalf("transfer passed the gate before acknowledgement EOF: %v", err)
	default:
	}
	if err := ack.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	if err := gate.acknowledge(ctx, grant); !errors.Is(err, errPhysicalTransferRegistration) {
		t.Fatalf("an acknowledged gate was reused: %v", err)
	}
}

func TestPhysicalTransferRegistrationRejectsWrongAck(t *testing.T) {
	for _, test := range []struct {
		name string
		edit func([]byte) []byte
	}{
		{"wrong nonce", func(body []byte) []byte { return corruptRegistrationTestAck(body, `"nonce":"`) }},
		{"wrong digest", func(body []byte) []byte { return corruptRegistrationTestAck(body, `"grantDigest":"`) }},
		{"trailing bytes", func(body []byte) []byte { return append(body, ' ') }},
		{"duplicate ACK", func(body []byte) []byte { return append(body, body...) }},
		{"early EOF", func(body []byte) []byte { return body[:len(body)-1] }},
		{"closed without ACK", func([]byte) []byte { return nil }},
	} {
		t.Run(test.name, func(t *testing.T) {
			gate, challenge, ack := newPhysicalTransferRegistrationTestPipes(t)
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- gate.acknowledge(ctx, registrationTestGrant(2*time.Second)) }()
			body := registrationTestAck(t, readPhysicalTransferRegistrationTestChallenge(t, challenge))
			writeRegistrationTestAck(t, ack, test.edit(body))
			if err := ack.Close(); err != nil {
				t.Fatal(err)
			}
			if err := <-result; !errors.Is(err, errPhysicalTransferRegistration) {
				t.Fatalf("invalid acknowledgement was accepted: %v", err)
			}
		})
	}
}

func TestPhysicalTransferRegistrationDeadline(t *testing.T) {
	for _, test := range []struct {
		name     string
		socket   time.Duration
		grant    time.Duration
		closeAck bool
	}{
		{"grant cutoff", 2 * time.Second, 150 * time.Millisecond, false},
		{"socket cutoff", 150 * time.Millisecond, 2 * time.Second, false},
		{"ACK closed after cutoff", 2 * time.Second, 150 * time.Millisecond, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			gate, challenge, ack := newPhysicalTransferRegistrationTestPipes(t)
			ctx, cancel := context.WithTimeout(t.Context(), test.socket)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- gate.acknowledge(ctx, registrationTestGrant(test.grant)) }()
			body := registrationTestAck(t, readPhysicalTransferRegistrationTestChallenge(t, challenge))
			if test.closeAck {
				writeRegistrationTestAck(t, ack, body)
			}
			select {
			case err := <-result:
				if !errors.Is(err, errPhysicalTransferRegistration) {
					t.Fatalf("missing or late acknowledgement released the grant: %v", err)
				}
			case <-time.After(time.Second):
				t.Fatal("registration waited past the original cutoff")
			}
			if test.closeAck {
				if err := ack.Close(); err != nil {
					t.Fatal(err)
				}
				if err := gate.acknowledge(ctx, registrationTestGrant(time.Second)); !errors.Is(err, errPhysicalTransferRegistration) {
					t.Fatalf("a timed-out gate was reused: %v", err)
				}
			}
		})
	}
}

func TestPhysicalTransferRegistrationBackpressureAndClosedOutput(t *testing.T) {
	t.Run("full pipe", func(t *testing.T) {
		gate, _, _ := newPhysicalTransferRegistrationTestPipes(t)
		capacity, err := unix.FcntlInt(uintptr(gate.output.fd), unix.F_GETPIPE_SZ, 0)
		if err != nil || capacity < 1 || capacity > 1048576 {
			t.Fatalf("invalid test pipe capacity %d: %v", capacity, err)
		}
		if n, err := unix.Write(gate.output.fd, make([]byte, capacity)); n != capacity || err != nil {
			t.Fatalf("could not fill output pipe: %d, %v", n, err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
		defer cancel()
		if err := gate.acknowledge(ctx, registrationTestGrant(time.Second)); !errors.Is(err, errPhysicalTransferRegistration) {
			t.Fatalf("backpressured pipe released a grant: %v", err)
		}
	})
	t.Run("closed pipe", func(t *testing.T) {
		gate, challenge, _ := newPhysicalTransferRegistrationTestPipes(t)
		if err := challenge.Close(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := gate.acknowledge(ctx, registrationTestGrant(time.Second)); !errors.Is(err, errPhysicalTransferRegistration) {
			t.Fatalf("closed output pipe released a grant: %v", err)
		}
	})
}

func TestPhysicalTransferRegistrationRejectsUnusablePipes(t *testing.T) {
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer out.Close()
	regular, err := os.CreateTemp(t.TempDir(), "non-pipe")
	if err != nil {
		t.Fatal(err)
	}
	defer regular.Close()
	device, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer device.Close()
	closed, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]*os.File{{nil, out}, {in, nil}, {regular, out}, {device, out}, {closed, out}, {out, in}, {in, in}, {in, out}} {
		if gate, err := openPhysicalTransferRegistrationGate(pair[0], pair[1]); err == nil {
			gate.close()
			t.Fatal("accepted invalid or looped-back pipe descriptors")
		}
	}
	t.Setenv(physicalTransferRegistrationEnv, "")
	if gate, err := configuredPhysicalTransferRegistrationGate(false, io.Discard); gate != nil || err != nil {
		t.Fatal("legacy transfer changed without explicit opt-in")
	}
	t.Setenv(physicalTransferRegistrationEnv, "required")
	if gate, err := configuredPhysicalTransferRegistrationGate(false, out); gate != nil || err == nil {
		t.Fatal("opt-in accepted the nonrecipient transfer command")
	}
	t.Setenv("V2_CALLBACK_WORKER_SERVER_SHA256", "")
	if gate, err := configuredPhysicalTransferRegistrationGate(true, out); gate != nil || err == nil {
		t.Fatal("opt-in accepted a legacy transport without an installed server pin")
	}
}

func newPhysicalTransferRegistrationTestPipes(t *testing.T) (*physicalTransferRegistrationGate, *os.File, *os.File) {
	t.Helper()
	input, ack, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = ack.Close() })
	challenge, output, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = challenge.Close(); _ = output.Close() })
	gate, err := openPhysicalTransferRegistrationGate(input, output)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(gate.close)
	return gate, challenge, ack
}

func registrationTestGrant(validFor time.Duration) voicewire.CallbackPhysicalTransferResponse {
	cutoff := time.Now().UTC().Truncate(time.Microsecond).Add(validFor)
	return voicewire.CallbackPhysicalTransferResponse{Outcome: "stored", Attempt: "04a08000-0000-4000-8000-000000000001",
		Station: "04a08000-0000-4000-8000-000000000002", ReadinessDigest: "02e21dbe691350d215d271fc4c02fc325902adccb17df4f2ecf0094385def221",
		ExecuteUntil: &cutoff}
}

func readPhysicalTransferRegistrationTestChallenge(t *testing.T, pipe *os.File) []byte {
	t.Helper()
	if err := pipe.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(pipe).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func registrationTestAck(t *testing.T, line []byte) []byte {
	t.Helper()
	var ch physicalTransferRegistrationChallenge
	if err := json.Unmarshal(line, &ch); err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(physicalTransferRegistrationAck{Nonce: ch.Nonce, GrantDigest: ch.GrantDigest})
	if err != nil {
		t.Fatal(err)
	}
	return append(body, '\n')
}

func writeRegistrationTestAck(t *testing.T, pipe *os.File, body []byte) {
	t.Helper()
	if n, err := pipe.Write(body); err != nil || n != len(body) {
		t.Fatalf("could not write test acknowledgement: %d, %v", n, err)
	}
}

func corruptRegistrationTestAck(body []byte, field string) []byte {
	index := bytes.Index(body, []byte(field)) + len(field)
	if body[index] == 'a' {
		body[index] = 'b'
	} else {
		body[index] = 'a'
	}
	return body
}
