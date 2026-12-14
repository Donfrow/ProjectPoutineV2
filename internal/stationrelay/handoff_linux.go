package stationrelay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	handoffRoot    = "/station-handoff"
	handoffUID     = 65534
	handoffRequest = "station-handoff/1\n"
)

// HandoffScope is the separate non-secret provision for one SIP actor.
type HandoffScope struct {
	Nonce       string    `json:"nonce"`
	Attempt     string    `json:"attempt"`
	Generation  string    `json:"generation"`
	TokenDigest string    `json:"tokenDigest"`
	Deadline    time.Time `json:"deadline"`
}

type handoffPacket struct {
	Version    int          `json:"version"`
	Scope      HandoffScope `json:"scope"`
	Capability string       `json:"capability"`
}

// ServeHandoff offers a capability to its one authorized peer once. A failed
// send still spends the offer and closes the endpoint. The send cutoff may be
// earlier than the immutable scope deadline transmitted to the SIP actor.
func ServeHandoff(ctx context.Context, scope HandoffScope, capability string, sendCutoff time.Time) error {
	if os.Geteuid() != relayUID {
		return errors.New("station executor handoff requires its dedicated Unix identity")
	}
	return serveHandoff(ctx, handoffRoot, relayUID, relayGID, handoffUID, scope, capability, sendCutoff)
}

// ReadHandoff waits for the local endpoint, then attempts exactly one exchange.
func ReadHandoff(ctx context.Context, expected HandoffScope) (string, error) {
	if os.Geteuid() != handoffUID {
		return "", errors.New("station SIP handoff requires its dedicated Unix identity")
	}
	return readHandoff(ctx, handoffRoot, relayUID, relayGID, expected, true)
}

func (scope HandoffScope) valid() bool {
	return voicewire.IsUUID(scope.Nonce) && voicewire.IsUUID(scope.Attempt) && voicewire.IsUUID(scope.Generation) &&
		validHex(scope.TokenDigest) && validSocketTime(scope.Deadline)
}

func (scope HandoffScope) accepts(capability string) bool {
	if !validHex(capability) {
		return false
	}
	digest := sha256.Sum256([]byte(capability))
	return hex.EncodeToString(digest[:]) == scope.TokenDigest
}

func handoffDeadline(ctx context.Context, scope HandoffScope, cutoff time.Time) (context.Context, context.CancelFunc, bool) {
	now := time.Now()
	remaining := cutoff.Sub(now)
	if !scope.valid() || !validSocketTime(cutoff) || cutoff.After(scope.Deadline) ||
		ctx.Err() != nil || remaining <= 0 || scope.Deadline.Sub(now) > 30*time.Second {
		return nil, nil, false
	}
	bounded, cancel := context.WithDeadline(ctx, now.Add(remaining))
	return bounded, cancel, true
}

func serveHandoff(ctx context.Context, path string, owner, group, peer uint32, scope HandoffScope, capability string, sendCutoff time.Time) error {
	ctx, cancel, ok := handoffDeadline(ctx, scope, sendCutoff)
	if !ok || !scope.accepts(capability) {
		if ok {
			cancel()
		}
		return errors.New("station executor handoff scope is unavailable")
	}
	defer cancel()
	scope.Deadline = scope.Deadline.UTC()
	body, err := json.Marshal(handoffPacket{Version: 1, Scope: scope, Capability: capability})
	if err != nil || len(body) > maxPacket {
		return errors.New("station executor handoff packet is invalid")
	}
	dir, err := openControlDir(path, owner, group)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, owner, group)
	if err != nil {
		return errors.New("station executor could not publish its one-use handoff")
	}
	published := true
	unpublish := func() {
		if published {
			published = false
			_ = listener.Close()
			_ = unix.Unlinkat(dir, socketName, 0)
		}
	}
	defer unpublish()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return errors.New("station executor handoff was not consumed")
		}
		spent, err := sendHandoff(ctx, conn, peer, sendCutoff, body, unpublish)
		if spent {
			return err
		}
	}
}

func listenHandoff(dir int, owner, group uint32) (*net.UnixListener, error) {
	// Publish only after the socket's owner, mode and listener are in place.
	const staging = ".handoff-bind"
	if err := unix.Mkdirat(dir, staging, 0700); err != nil {
		return nil, err
	}
	defer unix.Unlinkat(dir, staging, unix.AT_REMOVEDIR)
	stage, err := unix.Openat(dir, staging, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(stage)
	listener, err := listenPair(stage, owner, group)
	if err != nil {
		return nil, err
	}
	if err := unix.Renameat2(stage, socketName, dir, socketName, unix.RENAME_NOREPLACE); err != nil {
		_ = listener.Close()
		_ = unix.Unlinkat(stage, socketName, 0)
		return nil, err
	}
	return listener, nil
}

func sendHandoff(ctx context.Context, conn *net.UnixConn, peer uint32, deadline time.Time, body []byte, unpublish func()) (bool, error) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if !peerUID(conn, peer) || conn.SetDeadline(packetDeadline(ctx)) != nil {
		return false, nil
	}
	request, err := readHandoffPacket(conn, len(handoffRequest), peer)
	if err != nil || string(request) != handoffRequest || !handoffEOF(conn, peer) {
		return false, nil
	}
	// This authorized request spends the offer before any send is attempted.
	unpublish()
	if ctx.Err() != nil || !deadline.After(time.Now()) {
		return true, errors.New("station executor handoff cutoff closed")
	}
	if n, err := conn.Write(body); err != nil || n != len(body) {
		return true, errors.New("station executor handoff delivery is unconfirmed")
	}
	return true, nil
}

func readHandoff(ctx context.Context, path string, owner, group uint32, expected HandoffScope, requireReadOnly bool) (string, error) {
	ctx, cancel, ok := handoffDeadline(ctx, expected, expected.Deadline)
	if !ok {
		return "", errors.New("station SIP handoff scope is unavailable")
	}
	defer cancel()
	expected.Deadline = expected.Deadline.UTC()
	dir, err := openControlDir(path, owner, group)
	if err != nil {
		return "", err
	}
	defer unix.Close(dir)
	if requireReadOnly {
		var filesystem unix.Statfs_t
		if err := unix.Fstatfs(dir, &filesystem); err != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
			return "", errors.New("station SIP handoff requires a read-only socket mount")
		}
	}
	conn, err := connectHandoff(ctx, dir, owner, group)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := conn.SetDeadline(packetDeadline(ctx)); err != nil {
		return "", errors.New("station SIP handoff connection is unavailable")
	}
	if n, err := conn.Write([]byte(handoffRequest)); err != nil || n != len(handoffRequest) || conn.CloseWrite() != nil {
		return "", errors.New("station SIP handoff request was not confirmed")
	}
	body, err := readHandoffPacket(conn, maxPacket, owner)
	if err != nil || !handoffEOF(conn, owner) || ctx.Err() != nil || !expected.Deadline.After(time.Now()) {
		return "", errors.New("station SIP handoff was incomplete or expired")
	}
	var packet handoffPacket
	if !wirejson.Decode(body, &packet) || packet.Version != 1 || packet.Scope != expected || !expected.accepts(packet.Capability) {
		return "", errors.New("station SIP handoff did not match its provisioned scope")
	}
	canonical, err := json.Marshal(packet)
	if err != nil || !bytes.Equal(body, canonical) || ctx.Err() != nil || !expected.Deadline.After(time.Now()) {
		return "", errors.New("station SIP handoff packet was noncanonical or expired")
	}
	return packet.Capability, nil
}

var errInvalidHandoffPacket = errors.New("station handoff packet has invalid payload or credentials")

func readHandoffPacket(conn *net.UnixConn, limit int, peer uint32) ([]byte, error) {
	const linuxMaxRights = 253
	body := make([]byte, limit)
	control := make([]byte, unix.CmsgSpace(unix.SizeofUcred)+unix.CmsgSpace(linuxMaxRights*4))
	n, controlSize, flags, _, err := conn.ReadMsgUnix(body, control)
	// Drain and close any received descriptors before acting on the payload or
	// flags. Linux closes descriptors that do not fit in the control buffer.
	credentials := handoffCredentials(control[:controlSize], peer)
	flags &^= unix.MSG_CMSG_CLOEXEC
	if n == 0 && controlSize == 0 && flags == 0 && errors.Is(err, io.EOF) {
		return nil, io.EOF
	}
	if err != nil || n == 0 || flags&^unix.MSG_EOR != 0 || !credentials {
		return nil, errInvalidHandoffPacket
	}
	return body[:n], nil
}

func handoffCredentials(control []byte, peer uint32) bool {
	found, valid := false, true
	for len(control) > 0 {
		if len(control) < unix.CmsgLen(0) {
			return false
		}
		header, data, remainder, err := unix.ParseOneSocketControlMessage(control)
		if err != nil {
			return false
		}
		control = remainder
		message := unix.SocketControlMessage{Header: header, Data: data}
		switch {
		case header.Level == unix.SOL_SOCKET && header.Type == unix.SCM_RIGHTS:
			message.Data = data[:len(data)/4*4]
			fds, _ := unix.ParseUnixRights(&message)
			for _, fd := range fds {
				_ = unix.Close(fd)
			}
			valid = false
		case header.Level == unix.SOL_SOCKET && header.Type == unix.SCM_CREDENTIALS:
			cred, err := unix.ParseUnixCredentials(&message)
			if found || len(data) != unix.SizeofUcred || err != nil || cred.Uid != peer {
				valid = false
			}
			found = true
		default:
			valid = false
		}
	}
	return valid && found
}

func handoffEOF(conn *net.UnixConn, peer uint32) bool {
	_, err := readHandoffPacket(conn, 1, peer)
	return errors.Is(err, io.EOF)
}

func connectHandoff(ctx context.Context, dir int, owner, group uint32) (*net.UnixConn, error) {
	poll := time.NewTicker(15 * time.Millisecond)
	defer poll.Stop()
	for {
		before, err := socketIdentity(dir, owner, group)
		if err == nil {
			dialer := net.Dialer{Deadline: packetDeadline(ctx), Control: stationRelayPassCredentials}
			var conn net.Conn
			conn, err = dialer.DialContext(ctx, "unixpacket", pinnedSocketPath(dir))
			if err == nil {
				socket := conn.(*net.UnixConn)
				after, err := socketIdentity(dir, owner, group)
				if err == nil && before.Dev == after.Dev && before.Ino == after.Ino && peerUID(socket, owner) {
					return socket, nil
				}
				_ = socket.Close()
				return nil, errors.New("station SIP handoff peer identity mismatch")
			}
		}
		if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ECONNREFUSED) {
			return nil, errors.New("station SIP handoff socket is unavailable")
		}
		select {
		case <-ctx.Done():
			return nil, errors.New("station SIP handoff endpoint did not appear in its original window")
		case <-poll.C:
		}
	}
}
