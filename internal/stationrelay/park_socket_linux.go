package stationrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/wirejson"
)

const parkRoot = "/station-park"

type parkSocketRequest struct {
	Version int           `json:"version"`
	Scope   ParkReadScope `json:"scope"`
}

type parkSocketResponse struct {
	Version    int            `json:"version"`
	Checkpoint ParkCheckpoint `json:"checkpoint"`
	ObservedAt time.Time      `json:"observedAt"`
}

// ReadPark obtains the single Park checkpoint for this exact configured scope.
func ReadPark(ctx context.Context, scope ParkReadScope) (ParkCheckpoint, error) {
	checkpoint, _, err := ReadParkObserved(ctx, scope)
	return checkpoint, err
}

// ReadParkObserved also returns the timestamp frozen at first native qualification.
func ReadParkObserved(ctx context.Context, scope ParkReadScope) (ParkCheckpoint, time.Time, error) {
	if os.Geteuid() != witnessUID {
		return ParkCheckpoint{}, time.Time{}, errors.New("station Park witness requires its dedicated Unix identity")
	}
	return readPark(ctx, parkRoot, relayUID, relayGID, scope, true)
}

func servePark(ctx context.Context, path string, owner, group, peer uint32, expected ParkReadScope,
	checkpoint ParkCheckpoint, observedAt time.Time, gate *parkReadGate, current func(context.Context) bool, available func()) error {
	now := time.Now()
	if ctx.Err() != nil || !expected.valid() || !expected.Deadline.After(now) || !checkpoint.matches(expected) ||
		!checkpoint.validObservation(observedAt, expected.Deadline) || observedAt.After(now) {
		return errors.New("station Park checkpoint is unavailable")
	}
	request, err := json.Marshal(parkSocketRequest{Version: 1, Scope: expected})
	if err != nil || len(request) > maxPacket {
		return errors.New("station Park request scope is invalid")
	}
	body, err := json.Marshal(parkSocketResponse{Version: 1, Checkpoint: checkpoint, ObservedAt: observedAt})
	if err != nil || len(body) > maxPacket {
		return errors.New("station Park checkpoint size is invalid")
	}
	dir, err := openControlDir(path, owner, group)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, owner, group)
	if err != nil {
		return errors.New("station Park relay could not publish its one-read socket")
	}
	published := true
	closeSocket := func() {
		if published {
			published = false
			_ = listener.Close()
			_ = unix.Unlinkat(dir, socketName, 0)
		}
	}
	defer closeSocket()
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	if ctx.Err() != nil || !expected.Deadline.After(time.Now()) {
		return errors.New("station Park checkpoint sealed before publication")
	}
	available()
	for range 32 {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return errors.New("station Park checkpoint closed without a confirmed read")
		}
		attempted, err := sendPark(ctx, conn, peer, expected.Deadline, request, body, gate, current, closeSocket)
		if attempted {
			return err
		}
	}
	return errors.New("station Park checkpoint request budget exhausted")
}

func sendPark(parent context.Context, conn *net.UnixConn, peer uint32, cutoff time.Time, request, response []byte,
	gate *parkReadGate, current func(context.Context) bool, closeSocket func()) (bool, error) {
	defer conn.Close()
	deadline := packetDeadline(parent)
	ctx, cancel := context.WithDeadline(parent, deadline)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if !peerUID(conn, peer) || conn.SetDeadline(deadline) != nil {
		return false, nil
	}
	got, err := readHandoffPacket(conn, len(request), peer)
	if err != nil || !bytes.Equal(got, request) || !handoffEOF(conn, peer) {
		return false, nil
	}
	if !current(ctx) || !gate.spend(ctx, cutoff) {
		return true, errors.New("station Park checkpoint no longer has the exact live commitment")
	}
	closeSocket()
	if ctx.Err() != nil || !cutoff.After(time.Now()) {
		return true, errors.New("station Park checkpoint sealed before delivery")
	}
	if n, err := conn.Write(response); err != nil || n != len(response) {
		return true, errors.New("station Park checkpoint delivery was unconfirmed")
	}
	return true, nil
}

func readPark(ctx context.Context, path string, owner, group uint32, expected ParkReadScope, requireReadOnly bool) (ParkCheckpoint, time.Time, error) {
	if !expected.valid() || !expected.Deadline.After(time.Now()) || ctx.Err() != nil {
		return ParkCheckpoint{}, time.Time{}, errors.New("station Park read scope is unavailable")
	}
	ctx, cancel := context.WithDeadline(ctx, expected.Deadline)
	defer cancel()
	dir, err := openControlDir(path, owner, group)
	if err != nil {
		return ParkCheckpoint{}, time.Time{}, err
	}
	defer unix.Close(dir)
	if requireReadOnly {
		var filesystem unix.Statfs_t
		if err := unix.Fstatfs(dir, &filesystem); err != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
			return ParkCheckpoint{}, time.Time{}, errors.New("station Park witness requires a read-only socket mount")
		}
	}
	before, err := socketIdentity(dir, owner, group)
	if err != nil {
		return ParkCheckpoint{}, time.Time{}, err
	}
	dialer := net.Dialer{Deadline: packetDeadline(ctx), Control: stationRelayPassCredentials}
	conn, err := dialer.DialContext(ctx, "unixpacket", pinnedSocketPath(dir))
	if err != nil {
		return ParkCheckpoint{}, time.Time{}, errors.New("station Park checkpoint socket is unavailable")
	}
	socket := conn.(*net.UnixConn)
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { _ = socket.Close() })
	defer stop()
	after, err := socketIdentity(dir, owner, group)
	if err != nil || before.Dev != after.Dev || before.Ino != after.Ino || !peerUID(socket, owner) {
		return ParkCheckpoint{}, time.Time{}, errors.New("station Park checkpoint peer identity mismatch")
	}
	if err := socket.SetDeadline(dialer.Deadline); err != nil {
		return ParkCheckpoint{}, time.Time{}, errors.New("station Park checkpoint read could not be bounded")
	}
	request, err := json.Marshal(parkSocketRequest{Version: 1, Scope: expected})
	if err != nil || len(request) > maxPacket {
		return ParkCheckpoint{}, time.Time{}, errors.New("station Park checkpoint request is invalid")
	}
	if n, err := socket.Write(request); err != nil || n != len(request) || socket.CloseWrite() != nil {
		return ParkCheckpoint{}, time.Time{}, errors.New("station Park checkpoint request was unconfirmed")
	}
	body, err := readHandoffPacket(socket, maxPacket, owner)
	if err != nil || !handoffEOF(socket, owner) || ctx.Err() != nil || !expected.Deadline.After(time.Now()) {
		return ParkCheckpoint{}, time.Time{}, errors.New("station Park checkpoint was incomplete or sealed")
	}
	var response parkSocketResponse
	if !wirejson.Decode(body, &response) || response.Version != 1 || !response.Checkpoint.matches(expected) ||
		!response.Checkpoint.validObservation(response.ObservedAt, expected.Deadline) || response.ObservedAt.After(time.Now()) {
		return ParkCheckpoint{}, time.Time{}, errors.New("invalid station Park checkpoint response")
	}
	canonical, err := json.Marshal(response)
	if err != nil || !bytes.Equal(body, canonical) || ctx.Err() != nil || !expected.Deadline.After(time.Now()) {
		return ParkCheckpoint{}, time.Time{}, errors.New("noncanonical or expired station Park checkpoint response")
	}
	return response.Checkpoint, response.ObservedAt, nil
}
