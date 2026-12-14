package stationrelay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	custodyReportRoot = "/station-terminal-report"
	custodyWitnessUID = 65536
)

// CustodyReportScope is provisioned separately to both sides of the report
// socket. It selects a single original attempt and its original cutoff.
type CustodyReportScope struct {
	Tenant     string    `json:"tenant"`
	Attempt    string    `json:"attempt"`
	Challenge  string    `json:"challenge"`
	PlanDigest string    `json:"planDigest"`
	Deadline   time.Time `json:"deadline"`
}

func (scope CustodyReportScope) valid() bool {
	return voicewire.IsUUID(scope.Tenant) && voicewire.IsUUID(scope.Attempt) && voicewire.IsUUID(scope.Challenge) &&
		validHex(scope.PlanDigest) && strings.Trim(scope.PlanDigest, "0") != "" && validSocketTime(scope.Deadline)
}

func (scope CustodyReportScope) accepts(attestation voicewire.CallbackCustodyAttestation, now time.Time) bool {
	return attestation.Valid() && attestation.Tenant == scope.Tenant && attestation.Attempt == scope.Attempt &&
		attestation.Challenge == scope.Challenge && attestation.PlanDigest == scope.PlanDigest &&
		!attestation.BoundAt.After(now) && scope.Deadline.After(now) && attestation.BoundAt.Add(custodyBoundWindow).After(now)
}

type custodyReportRequest struct {
	Version int                `json:"version"`
	Scope   CustodyReportScope `json:"scope"`
}

// ServeCustodyReport serves one exact live report to the dedicated witness.
// The caller keeps ctx tied to the original native subscription and its clock.
func ServeCustodyReport(ctx context.Context, scope CustodyReportScope, attestation voicewire.CallbackCustodyAttestation,
	available func()) error {
	if os.Geteuid() != relayUID {
		return errors.New("custody report requires the relay Unix identity")
	}
	return serveCustodyReport(ctx, custodyReportRoot, relayUID, relayGID, custodyWitnessUID, scope, attestation, available)
}

func serveCustodyReport(parent context.Context, path string, owner, group, witness uint32, scope CustodyReportScope,
	attestation voicewire.CallbackCustodyAttestation, available func()) error {
	return serveScopedCustodyReport(parent, path, owner, group, witness, scope, attestation, available, false)
}

// ServeCustodyReportForTerminal waits for the dedicated witness's exact first
// stored HTTP acknowledgment before the caller can continue terminal capture.
func ServeCustodyReportForTerminal(ctx context.Context, scope CustodyReportScope, attestation voicewire.CallbackCustodyAttestation,
	available func()) error {
	if os.Geteuid() != relayUID {
		return errors.New("custody report requires the relay Unix identity")
	}
	return serveScopedCustodyReport(ctx, custodyReportRoot, relayUID, relayGID, custodyWitnessUID, scope, attestation, available, true)
}

func serveScopedCustodyReport(parent context.Context, path string, owner, group, witness uint32, scope CustodyReportScope,
	attestation voicewire.CallbackCustodyAttestation, available func(), duplex bool) error {
	now := time.Now()
	if !scope.valid() || !scope.accepts(attestation, now) || parent.Err() != nil || available == nil {
		return errors.New("custody report scope is unavailable")
	}
	cutoff := scope.Deadline
	if freshUntil := attestation.BoundAt.Add(custodyBoundWindow); freshUntil.Before(cutoff) {
		cutoff = freshUntil
	}
	ctx, cancel := context.WithDeadline(parent, now.Add(cutoff.Sub(now)))
	defer cancel()
	version := 1
	if duplex {
		version = 2
	}
	request, err := json.Marshal(custodyReportRequest{Version: version, Scope: scope})
	if err != nil || len(request) > maxPacket {
		return errors.New("custody report request is invalid")
	}
	body, err := json.Marshal(attestation)
	if err != nil || len(body) > maxPacket {
		return errors.New("custody report exceeds its packet budget")
	}
	dir, err := openControlDir(path, owner, group)
	if err != nil {
		return errors.New("custody report mount is unavailable")
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, owner, group)
	if err != nil {
		return errors.New("custody report could not publish its one-use socket")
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
	if ctx.Err() != nil || !scope.accepts(attestation, time.Now()) {
		return errors.New("custody report sealed before its socket opened")
	}
	available()
	var gate parkReadGate
	for range 32 {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return errors.New("custody report closed without an authenticated read")
		}
		if duplex {
			if attempted, err := sendCustodyReportForTerminal(ctx, conn, witness, request, body, attestation, closeSocket); attempted {
				return err
			}
			continue
		}
		attempted, err := sendPark(ctx, conn, witness, cutoff, request, body, &gate,
			func(ctx context.Context) bool { return ctx.Err() == nil && scope.accepts(attestation, time.Now()) }, closeSocket)
		if attempted {
			return err
		}
	}
	return errors.New("custody report request budget exhausted")
}

func sendCustodyReportForTerminal(ctx context.Context, conn *net.UnixConn, witness uint32, request, body []byte,
	attestation voicewire.CallbackCustodyAttestation, unpublish func()) (bool, error) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if !peerUID(conn, witness) || conn.SetDeadline(packetDeadline(ctx)) != nil {
		return false, nil
	}
	got, err := readHandoffPacket(conn, len(request), witness)
	if err != nil || !bytes.Equal(got, request) || ctx.Err() != nil {
		return false, nil
	}
	unpublish()
	if n, err := conn.Write(body); err != nil || n != len(body) || ctx.Err() != nil {
		return true, errors.New("custody report could not deliver the exact live attestation")
	}
	packet, err := readHandoffPacket(conn, maxPacket, witness)
	if err != nil || !handoffEOF(conn, witness) || ctx.Err() != nil {
		return true, errors.New("custody report durable acknowledgment was unconfirmed")
	}
	var ack voicewire.CallbackCustodyAttestationResponse
	if !wirejson.Decode(packet, &ack) || !validCustodyReportAck(ack, body, attestation, time.Now()) {
		return true, errors.New("custody report did not receive the first exact durable acknowledgment")
	}
	canonical, err := json.Marshal(ack)
	if err != nil || !bytes.Equal(canonical, packet) || ctx.Err() != nil {
		return true, errors.New("custody report durable acknowledgment was noncanonical or expired")
	}
	return true, nil
}

func validCustodyReportAck(ack voicewire.CallbackCustodyAttestationResponse, body []byte,
	attestation voicewire.CallbackCustodyAttestation, now time.Time) bool {
	if ack.Outcome != "stored" || ack.RecordedAt == nil || !validSocketTime(*ack.RecordedAt) ||
		ack.RecordedAt.Before(attestation.BoundAt) || ack.RecordedAt.After(now) || !attestation.BoundAt.Add(custodyBoundWindow).After(now) {
		return false
	}
	digest := sha256.Sum256(body)
	return ack.Digest == hex.EncodeToString(digest[:])
}

// ReadCustodyReport receives the exact canonical report after an authenticated
// one-use read. A connection that has already been made is never retried.
func ReadCustodyReport(ctx context.Context, scope CustodyReportScope) (voicewire.CallbackCustodyAttestation, error) {
	if os.Geteuid() != custodyWitnessUID {
		return voicewire.CallbackCustodyAttestation{}, errors.New("custody report requires the dedicated witness Unix identity")
	}
	return readCustodyReport(ctx, custodyReportRoot, relayUID, relayGID, scope, true)
}

func readCustodyReport(parent context.Context, path string, owner, group uint32, scope CustodyReportScope,
	requireReadOnly bool) (voicewire.CallbackCustodyAttestation, error) {
	attestation, _, err := readScopedCustodyReport(parent, path, owner, group, scope, requireReadOnly, nil)
	return attestation, err
}

// ReadCustodyReportForTerminal submits the exact report once through the
// provided physical witness and forwards just a first stored acknowledgment.
func ReadCustodyReportForTerminal(ctx context.Context, scope CustodyReportScope,
	submit func(context.Context, voicewire.CallbackCustodyAttestation) (voicewire.CallbackCustodyAttestationResponse, error)) (voicewire.CallbackCustodyAttestationResponse, error) {
	if os.Geteuid() != custodyWitnessUID || submit == nil {
		return voicewire.CallbackCustodyAttestationResponse{}, errors.New("custody report requires the dedicated witness and a submission callback")
	}
	_, ack, err := readScopedCustodyReport(ctx, custodyReportRoot, relayUID, relayGID, scope, true, submit)
	return ack, err
}

func readScopedCustodyReport(parent context.Context, path string, owner, group uint32, scope CustodyReportScope, requireReadOnly bool,
	submit func(context.Context, voicewire.CallbackCustodyAttestation) (voicewire.CallbackCustodyAttestationResponse, error)) (voicewire.CallbackCustodyAttestation, voicewire.CallbackCustodyAttestationResponse, error) {
	var emptyReport voicewire.CallbackCustodyAttestation
	var emptyAck voicewire.CallbackCustodyAttestationResponse
	now := time.Now()
	if !scope.valid() || !scope.Deadline.After(now) || parent.Err() != nil {
		return emptyReport, emptyAck, errors.New("custody report scope is unavailable")
	}
	ctx, cancel := context.WithDeadline(parent, now.Add(scope.Deadline.Sub(now)))
	defer cancel()
	dir, err := openControlDir(path, owner, group)
	if err != nil {
		return emptyReport, emptyAck, errors.New("custody report witness mount is unavailable")
	}
	defer unix.Close(dir)
	if requireReadOnly {
		var filesystem unix.Statfs_t
		if err := unix.Fstatfs(dir, &filesystem); err != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
			return emptyReport, emptyAck, errors.New("custody report witness requires a read-only socket mount")
		}
	}
	conn, err := connectHandoff(ctx, dir, owner, group)
	if err != nil {
		return emptyReport, emptyAck, errors.New("custody report socket is unavailable")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if conn.SetDeadline(packetDeadline(ctx)) != nil {
		return emptyReport, emptyAck, errors.New("custody report read could not be bounded")
	}
	version := 1
	if submit != nil {
		version = 2
	}
	request, err := json.Marshal(custodyReportRequest{Version: version, Scope: scope})
	if err != nil || len(request) > maxPacket {
		return emptyReport, emptyAck, errors.New("custody report request is invalid")
	}
	if n, err := conn.Write(request); err != nil || n != len(request) || submit == nil && conn.CloseWrite() != nil {
		return emptyReport, emptyAck, errors.New("custody report request was unconfirmed")
	}
	body, err := readHandoffPacket(conn, maxPacket, owner)
	if err != nil || submit == nil && !handoffEOF(conn, owner) || ctx.Err() != nil {
		return emptyReport, emptyAck, errors.New("custody report was not delivered")
	}
	var attestation voicewire.CallbackCustodyAttestation
	if !wirejson.Decode(body, &attestation) {
		return emptyReport, emptyAck, errors.New("invalid custody report")
	}
	canonical, err := json.Marshal(attestation)
	if err != nil || !bytes.Equal(body, canonical) || !scope.accepts(attestation, time.Now()) || ctx.Err() != nil {
		return emptyReport, emptyAck, errors.New("custody report was noncanonical or expired")
	}
	if submit == nil {
		return attestation, emptyAck, nil
	}
	return reportWithCustodyAck(ctx, conn, attestation, body, submit)
}

func reportWithCustodyAck(parent context.Context, conn *net.UnixConn, attestation voicewire.CallbackCustodyAttestation, body []byte,
	submit func(context.Context, voicewire.CallbackCustodyAttestation) (voicewire.CallbackCustodyAttestationResponse, error)) (voicewire.CallbackCustodyAttestation, voicewire.CallbackCustodyAttestationResponse, error) {
	var emptyReport voicewire.CallbackCustodyAttestation
	var emptyAck voicewire.CallbackCustodyAttestationResponse
	now := time.Now()
	ctx, cancel := context.WithDeadline(parent, now.Add(attestation.BoundAt.Add(custodyBoundWindow).Sub(now)))
	defer cancel()
	if ctx.Err() != nil {
		return emptyReport, emptyAck, errors.New("custody report expired before witness submission")
	}
	ack, err := submit(ctx, attestation)
	if err != nil || ctx.Err() != nil || !validCustodyReportAck(ack, body, attestation, time.Now()) {
		return emptyReport, emptyAck, errors.New("physical witness did not receive the first exact durable acknowledgment")
	}
	packet, err := json.Marshal(ack)
	if err != nil || len(packet) > maxPacket || conn.SetWriteDeadline(packetDeadline(ctx)) != nil {
		return emptyReport, emptyAck, errors.New("custody report could not encode its durable acknowledgment")
	}
	if n, err := conn.Write(packet); err != nil || n != len(packet) || conn.CloseWrite() != nil || ctx.Err() != nil {
		return emptyReport, emptyAck, errors.New("custody report durable acknowledgment delivery was unconfirmed")
	}
	return attestation, ack, nil
}
