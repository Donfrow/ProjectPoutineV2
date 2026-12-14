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
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	custodyTransferRoot        = "/station-custody-transfer-ready"
	custodyTransferUID         = 65537
	custodyTransferPacketLimit = 1536
)

type PhysicalTransferReadiness struct {
	Attestation voicewire.CallbackCustodyAttestation        `json:"attestation"`
	Readiness   voicewire.CallbackPhysicalTransferReadiness `json:"readiness"`
	ExpiresAt   time.Time                                   `json:"expiresAt"`
}

type physicalGrantRequest struct {
	Version int                                     `json:"version"`
	Scope   voicewire.CallbackPhysicalTransferScope `json:"scope"`
}

// Request derives the original transfer request from the authenticated frame.
func (frame PhysicalTransferReadiness) Request(scope voicewire.CallbackPhysicalTransferScope) voicewire.CallbackPhysicalTransferRequest {
	body, _ := json.Marshal(frame.Attestation)
	digest := sha256.Sum256(body)
	return voicewire.CallbackPhysicalTransferRequest{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime,
		Request: scope.Request, EligibilityID: frame.Attestation.EligibilityID, CustodyDigest: hex.EncodeToString(digest[:]),
		ReadinessNonce: frame.Readiness.ReadinessNonce, ReadinessProof: frame.Readiness.ReadinessProof}
}

func (frame PhysicalTransferReadiness) acceptsGrant(scope voicewire.CallbackPhysicalTransferScope,
	grant voicewire.CallbackPhysicalTransferResponse, now time.Time) bool {
	a := frame.Attestation
	return frame.matches(scope, now) && grant.Matches(frame.Request(scope)) && grant.SwitchCore == a.SwitchCore &&
		grant.AdapterBoot == a.AdapterBoot && grant.Station == a.Station && grant.Recipient == a.Recipient &&
		grant.OriginalDeadline.Equal(scope.Deadline) && !grant.ExecuteUntil.After(frame.ExpiresAt) && grant.ExecuteUntil.After(now)
}

func (frame PhysicalTransferReadiness) matches(scope voicewire.CallbackPhysicalTransferScope, now time.Time) bool {
	a := frame.Attestation
	return scope.Valid() && a.Valid() && frame.Readiness.Valid() && a.Tenant == scope.Tenant && a.Attempt == scope.Attempt &&
		a.Runtime == scope.Runtime && a.Recipient == scope.Recipient && a.Challenge == scope.Challenge && a.PlanDigest == scope.PlanDigest &&
		frame.Readiness.ReadinessNonce == scope.ReadinessNonce && !a.BoundAt.After(now) && validSocketTime(frame.ExpiresAt) &&
		frame.ExpiresAt.After(now) && !frame.ExpiresAt.After(scope.Deadline) && !frame.ExpiresAt.After(a.BoundAt.Add(custodyBoundWindow))
}

func ServePhysicalTransferReadiness(parent context.Context, scope voicewire.CallbackPhysicalTransferScope, frame PhysicalTransferReadiness) error {
	_, err := servePhysicalTransferReadiness(parent, scope, frame, false)
	return err
}

// ServePhysicalTransferReadinessForGrant obtains the exact first stored reply
// on the same one-use authenticated socket after the worker's mTLS request.
func ServePhysicalTransferReadinessForGrant(parent context.Context, scope voicewire.CallbackPhysicalTransferScope,
	frame PhysicalTransferReadiness) (voicewire.CallbackPhysicalTransferResponse, error) {
	return servePhysicalTransferReadiness(parent, scope, frame, true)
}

func servePhysicalTransferReadiness(parent context.Context, scope voicewire.CallbackPhysicalTransferScope,
	frame PhysicalTransferReadiness, duplex bool) (voicewire.CallbackPhysicalTransferResponse, error) {
	var empty voicewire.CallbackPhysicalTransferResponse
	now := time.Now()
	if os.Geteuid() != relayUID || parent.Err() != nil || !frame.matches(scope, now) {
		return empty, errors.New("physical custody transfer readiness is unavailable")
	}
	ctx, cancel := context.WithDeadline(parent, now.Add(frame.ExpiresAt.Sub(now)))
	defer cancel()
	request, err := encodePhysicalTransferScope(scope, duplex)
	if err != nil || len(request) > maxPacket {
		return empty, errors.New("physical custody transfer readiness request is invalid")
	}
	body, err := json.Marshal(frame)
	if err != nil || len(body) > custodyTransferPacketLimit {
		return empty, errors.New("physical custody transfer readiness exceeds its packet budget")
	}
	dir, err := openControlDir(custodyTransferRoot, relayUID, relayGID)
	if err != nil {
		return empty, errors.New("physical custody transfer readiness mount is unavailable")
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, relayUID, relayGID)
	if err != nil {
		return empty, errors.New("physical custody transfer readiness could not publish its one-use socket")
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
	var gate parkReadGate
	for range 32 {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return empty, errors.New("physical custody transfer readiness closed before the authenticated read")
		}
		if duplex {
			grant, spent, err := exchangePhysicalTransferGrant(ctx, conn, scope, frame, request, body, closeSocket)
			if spent {
				return grant, err
			}
			continue
		}
		spent, err := sendPark(ctx, conn, custodyTransferUID, frame.ExpiresAt, request, body, &gate,
			func(ctx context.Context) bool { return ctx.Err() == nil && frame.ExpiresAt.After(time.Now()) }, closeSocket)
		if spent {
			return empty, err
		}
	}
	return empty, errors.New("physical custody transfer readiness request budget exhausted")
}

func encodePhysicalTransferScope(scope voicewire.CallbackPhysicalTransferScope, duplex bool) ([]byte, error) {
	if duplex {
		return json.Marshal(physicalGrantRequest{Version: 2, Scope: scope})
	}
	return json.Marshal(scope)
}

func exchangePhysicalTransferGrant(ctx context.Context, conn *net.UnixConn, scope voicewire.CallbackPhysicalTransferScope,
	frame PhysicalTransferReadiness, request, body []byte, unpublish func()) (voicewire.CallbackPhysicalTransferResponse, bool, error) {
	var grant voicewire.CallbackPhysicalTransferResponse
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if !peerUID(conn, custodyTransferUID) || conn.SetDeadline(packetDeadline(ctx)) != nil {
		return grant, false, nil
	}
	got, err := readHandoffPacket(conn, len(request), custodyTransferUID)
	if err != nil || !bytes.Equal(request, got) || ctx.Err() != nil {
		return grant, false, nil
	}
	unpublish()
	if n, err := conn.Write(body); err != nil || n != len(body) || ctx.Err() != nil {
		return grant, true, errors.New("physical custody transfer could not forward live readiness")
	}
	packet, err := readHandoffPacket(conn, custodyTransferPacketLimit, custodyTransferUID)
	if err != nil || !handoffEOF(conn, custodyTransferUID) || ctx.Err() != nil || !wirejson.Decode(packet, &grant) ||
		!frame.acceptsGrant(scope, grant, time.Now()) {
		return voicewire.CallbackPhysicalTransferResponse{}, true, errors.New("physical custody transfer did not return a first exact grant")
	}
	canonical, err := json.Marshal(grant)
	if err != nil || !bytes.Equal(packet, canonical) || ctx.Err() != nil {
		return voicewire.CallbackPhysicalTransferResponse{}, true, errors.New("physical custody transfer grant is noncanonical or expired")
	}
	return grant, true, nil
}

func ReadPhysicalTransferReadiness(parent context.Context, scope voicewire.CallbackPhysicalTransferScope) (PhysicalTransferReadiness, error) {
	frame, _, err := readPhysicalTransferReadiness(parent, scope, nil)
	return frame, err
}

// ReadPhysicalTransferReadinessForGrant submits once over the caller's private
// mTLS transport and returns only the first stored grant to the live relay.
func ReadPhysicalTransferReadinessForGrant(parent context.Context, scope voicewire.CallbackPhysicalTransferScope,
	submit func(context.Context, PhysicalTransferReadiness) (voicewire.CallbackPhysicalTransferResponse, error)) (voicewire.CallbackPhysicalTransferResponse, error) {
	if submit == nil {
		return voicewire.CallbackPhysicalTransferResponse{}, errors.New("physical custody transfer submission is unavailable")
	}
	_, grant, err := readPhysicalTransferReadiness(parent, scope, submit)
	return grant, err
}

func readPhysicalTransferReadiness(parent context.Context, scope voicewire.CallbackPhysicalTransferScope,
	submit func(context.Context, PhysicalTransferReadiness) (voicewire.CallbackPhysicalTransferResponse, error)) (PhysicalTransferReadiness, voicewire.CallbackPhysicalTransferResponse, error) {
	var frame PhysicalTransferReadiness
	var empty voicewire.CallbackPhysicalTransferResponse
	now := time.Now()
	if os.Geteuid() != custodyTransferUID || !scope.Valid() || !scope.Deadline.After(now) {
		return frame, empty, errors.New("physical custody transfer readiness requires its dedicated scoped identity")
	}
	ctx, cancel := context.WithDeadline(parent, now.Add(scope.Deadline.Sub(now)))
	defer cancel()
	dir, err := openControlDir(custodyTransferRoot, relayUID, relayGID)
	if err != nil {
		return frame, empty, errors.New("physical custody transfer readiness mount is unavailable")
	}
	defer unix.Close(dir)
	var filesystem unix.Statfs_t
	if unix.Fstatfs(dir, &filesystem) != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
		return frame, empty, errors.New("physical custody transfer readiness must be read-only")
	}
	conn, err := connectHandoff(ctx, dir, relayUID, relayGID)
	if err != nil {
		return frame, empty, errors.New("physical custody transfer readiness endpoint is unavailable")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	request, err := encodePhysicalTransferScope(scope, submit != nil)
	if err != nil || conn.SetDeadline(packetDeadline(ctx)) != nil {
		return frame, empty, errors.New("physical custody transfer readiness scope is invalid")
	}
	if n, err := conn.Write(request); err != nil || n != len(request) || submit == nil && conn.CloseWrite() != nil {
		return frame, empty, errors.New("physical custody transfer readiness request was unconfirmed")
	}
	body, err := readHandoffPacket(conn, custodyTransferPacketLimit, relayUID)
	if err != nil || submit == nil && !handoffEOF(conn, relayUID) || ctx.Err() != nil || !wirejson.Decode(body, &frame) || !frame.matches(scope, time.Now()) {
		return PhysicalTransferReadiness{}, empty, errors.New("physical custody transfer readiness was unconfirmed")
	}
	canonical, err := json.Marshal(frame)
	if err != nil || !bytes.Equal(body, canonical) {
		return PhysicalTransferReadiness{}, empty, errors.New("physical custody transfer readiness is noncanonical")
	}
	if submit == nil {
		return frame, empty, nil
	}
	now = time.Now()
	fresh, stopFresh := context.WithDeadline(ctx, now.Add(frame.ExpiresAt.Sub(now)))
	defer stopFresh()
	if fresh.Err() != nil {
		return PhysicalTransferReadiness{}, empty, errors.New("physical custody transfer expired before submission")
	}
	grant, err := submit(fresh, frame)
	if err != nil || fresh.Err() != nil || !frame.acceptsGrant(scope, grant, time.Now()) {
		return PhysicalTransferReadiness{}, empty, errors.New("physical custody transfer did not receive its first exact grant")
	}
	packet, err := json.Marshal(grant)
	if err != nil || len(packet) > custodyTransferPacketLimit || conn.SetWriteDeadline(packetDeadline(fresh)) != nil {
		return PhysicalTransferReadiness{}, empty, errors.New("physical custody transfer could not encode its first exact grant")
	}
	if n, err := conn.Write(packet); err != nil || n != len(packet) || conn.CloseWrite() != nil || fresh.Err() != nil {
		return PhysicalTransferReadiness{}, empty, errors.New("physical custody transfer grant delivery was unconfirmed")
	}
	return frame, grant, nil
}
