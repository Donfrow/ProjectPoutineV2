package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

const physicalTransferRegistrationEnv = "V2_CALLBACK_PHYSICAL_RECIPIENT_REGISTRATION_GATE"

var errPhysicalTransferRegistration = errors.New("physical recipient registration was not acknowledged before the original transfer cutoff")

type physicalTransferRegistrationChallenge struct {
	Nonce        string    `json:"nonce"`
	Attempt      string    `json:"attempt"`
	GrantDigest  string    `json:"grantDigest"`
	ExecuteUntil time.Time `json:"executeUntil"`
}

type physicalTransferRegistrationAck struct {
	Nonce       string `json:"nonce"`
	GrantDigest string `json:"grantDigest"`
}

type physicalTransferRegistrationPipe struct {
	fd    int
	flags int
	stat  unix.Stat_t
}

type physicalTransferRegistrationGate struct {
	input  physicalTransferRegistrationPipe
	output physicalTransferRegistrationPipe
	used   bool
}

func openInstalledStationProofPipe(out io.Writer, mode string) (physicalTransferRegistrationPipe, error) {
	file, ok := out.(*os.File)
	if !ok || mode != "required" || os.Getenv("V2_CALLBACK_WORKER_INGRESS") == "" || os.Getenv("V2_CALLBACK_WORKER_SERVER_SHA256") == "" {
		return physicalTransferRegistrationPipe{}, errors.New("station proof requires a private pipe and pinned installed ingress")
	}
	return openPhysicalTransferRegistrationPipe(file, unix.O_WRONLY)
}

func configuredPhysicalTransferRegistrationGate(admission bool, out io.Writer) (*physicalTransferRegistrationGate, error) {
	mode := os.Getenv(physicalTransferRegistrationEnv)
	if mode == "" {
		return nil, nil
	}
	output, pipe := out.(*os.File)
	if !admission || mode != "required" || !pipe || os.Getenv("V2_CALLBACK_WORKER_INGRESS") == "" ||
		os.Getenv("V2_CALLBACK_WORKER_SERVER_SHA256") == "" {
		return nil, errors.New("physical recipient registration requires its installed private pipe and pinned ingress")
	}
	return openPhysicalTransferRegistrationGate(os.Stdin, output)
}

func openPhysicalTransferRegistrationGate(in, out *os.File) (*physicalTransferRegistrationGate, error) {
	input, err := openPhysicalTransferRegistrationPipe(in, unix.O_RDONLY)
	if err != nil {
		return nil, err
	}
	output, err := openPhysicalTransferRegistrationPipe(out, unix.O_WRONLY)
	if err != nil {
		input.close()
		return nil, err
	}
	gate := &physicalTransferRegistrationGate{input: input, output: output}
	if input.stat.Dev == output.stat.Dev && input.stat.Ino == output.stat.Ino {
		gate.close()
		return nil, errors.New("physical recipient registration requires distinct private pipes")
	}
	return gate, nil
}

func openPhysicalTransferRegistrationPipe(file *os.File, access int) (physicalTransferRegistrationPipe, error) {
	var pipe physicalTransferRegistrationPipe
	invalid := errors.New("physical recipient registration requires a private subprocess pipe")
	if file == nil {
		return pipe, invalid
	}
	fd, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return pipe, invalid
	}
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil || flags&(unix.O_ACCMODE|unix.O_PATH) != access || unix.Fstat(fd, &pipe.stat) != nil ||
		pipe.stat.Mode&unix.S_IFMT != unix.S_IFIFO || unix.SetNonblock(fd, true) != nil {
		_ = unix.Close(fd)
		return physicalTransferRegistrationPipe{}, invalid
	}
	pipe.fd, pipe.flags = fd, flags
	return pipe, nil
}

func (pipe physicalTransferRegistrationPipe) close() {
	// A duplicate shares its open-file description with the original descriptor.
	_, _ = unix.FcntlInt(uintptr(pipe.fd), unix.F_SETFL, pipe.flags)
	_ = unix.Close(pipe.fd)
}

func (gate *physicalTransferRegistrationGate) close() {
	gate.output.close()
	gate.input.close()
}

func (gate *physicalTransferRegistrationGate) acknowledge(parent context.Context, grant voicewire.CallbackPhysicalTransferResponse) error {
	_, bounded := parent.Deadline()
	if gate.used || !bounded || grant.Outcome != "stored" || !voicewire.IsUUID(grant.Attempt) || grant.ExecuteUntil == nil ||
		!physicalTransferRegistrationOpen(parent, *grant.ExecuteUntil) {
		return errPhysicalTransferRegistration
	}
	gate.used = true
	now := time.Now()
	ctx, cancel := context.WithDeadline(parent, now.Add(grant.ExecuteUntil.Sub(now)))
	defer cancel()
	body, err := json.Marshal(grant)
	if err != nil {
		return errPhysicalTransferRegistration
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errPhysicalTransferRegistration
	}
	digest := sha256.Sum256(body)
	ch := physicalTransferRegistrationChallenge{Nonce: hex.EncodeToString(nonce[:]), Attempt: grant.Attempt,
		GrantDigest: hex.EncodeToString(digest[:]), ExecuteUntil: grant.ExecuteUntil.UTC()}
	challenge, err := json.Marshal(ch)
	if err != nil || !writeStationPrivatePipeFrame(ctx, *grant.ExecuteUntil, gate.output, append(challenge, '\n')) {
		return errPhysicalTransferRegistration
	}
	ack, err := json.Marshal(physicalTransferRegistrationAck{Nonce: ch.Nonce, GrantDigest: ch.GrantDigest})
	if err != nil || !gate.readAck(ctx, *grant.ExecuteUntil, append(ack, '\n')) ||
		!physicalTransferRegistrationOpen(ctx, *grant.ExecuteUntil) {
		return errPhysicalTransferRegistration
	}
	return nil
}

func physicalTransferRegistrationOpen(ctx context.Context, cutoff time.Time) bool {
	return ctx.Err() == nil && time.Now().Before(cutoff)
}

func writeStationPrivatePipeFrame(ctx context.Context, cutoff time.Time, pipe physicalTransferRegistrationPipe, frame []byte) bool {
	if len(frame) == 0 || len(frame) > 4096 {
		return false
	}
	for pollPhysicalTransferRegistrationPipe(ctx, cutoff, pipe.fd, unix.POLLOUT) {
		// A nonblocking Linux pipe writes at most PIPE_BUF atomically.
		n, err := unix.Write(pipe.fd, frame)
		if err != unix.EAGAIN && err != unix.EINTR {
			return err == nil && n == len(frame) && physicalTransferRegistrationOpen(ctx, cutoff)
		}
	}
	return false
}

func (gate *physicalTransferRegistrationGate) readAck(ctx context.Context, cutoff time.Time, expected []byte) bool {
	var chunk [256]byte
	for pollPhysicalTransferRegistrationPipe(ctx, cutoff, gate.input.fd, unix.POLLIN) {
		n, err := unix.Read(gate.input.fd, chunk[:])
		if err == unix.EAGAIN || err == unix.EINTR {
			continue
		}
		if err != nil || n > len(expected) || !bytes.Equal(chunk[:n], expected[:n]) {
			return false
		}
		if n == 0 {
			return len(expected) == 0
		}
		expected = expected[n:]
	}
	return false
}

func pollPhysicalTransferRegistrationPipe(ctx context.Context, cutoff time.Time, fd int, event int16) bool {
	deadline, _ := ctx.Deadline()
	fds := []unix.PollFd{{Fd: int32(fd), Events: event}}
	for physicalTransferRegistrationOpen(ctx, cutoff) {
		remaining := min(time.Until(deadline), 20*time.Millisecond)
		if remaining <= 0 {
			return false
		}
		n, err := unix.Poll(fds, int((remaining+time.Millisecond-1)/time.Millisecond))
		if err == unix.EINTR || err == nil && n == 0 {
			continue
		}
		ready := event
		if event == unix.POLLIN {
			ready |= unix.POLLHUP // The required EOF follows the exact ACK.
		}
		return err == nil && fds[0].Revents&(unix.POLLERR|unix.POLLNVAL) == 0 && fds[0].Revents&ready != 0 &&
			physicalTransferRegistrationOpen(ctx, cutoff)
	}
	return false
}
