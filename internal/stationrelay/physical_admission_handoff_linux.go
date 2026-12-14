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
	physicalAdmissionHandoffRoot = "/station-physical-admission-handoff"
	physicalAdmissionUID         = 65538
)

// ServePhysicalRecipientGrant forwards the first physical grant exactly once.
// It spends the transfer before the first write, including on ambiguous I/O.
func ServePhysicalRecipientGrant(ctx context.Context, scope voicewire.CallbackPhysicalTransferScope, grant voicewire.CallbackPhysicalTransferResponse) error {
	if os.Geteuid() != relayUID || !validPhysicalRecipientGrant(scope, grant) {
		return errors.New("physical admission could not validate the scoped grant to hand off")
	}
	ctx, cancel := context.WithDeadline(ctx, *grant.ExecuteUntil)
	defer cancel()
	if ctx.Err() != nil {
		return errors.New("physical admission grant handoff has expired")
	}
	body, err := json.Marshal(grant)
	if err != nil || len(body) > maxPacket {
		return errors.New("physical admission grant exceeds its fixed handoff")
	}
	request := physicalAdmissionHandoffRequest(scope)
	dir, err := openControlDir(physicalAdmissionHandoffRoot, relayUID, relayGID)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, relayUID, relayGID)
	if err != nil {
		return errors.New("physical admission grant socket could not be published")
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
			return errors.New("physical admission grant was not delivered")
		}
		spent, err := sendAdmissionGrant(ctx, conn, physicalAdmissionUID, *grant.ExecuteUntil, request, body, unpublish)
		if spent {
			return err
		}
	}
}

func sendAdmissionGrant(ctx context.Context, conn *net.UnixConn, peer uint32, cutoff time.Time, request, body []byte, consume func()) (bool, error) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if !peerUID(conn, peer) || conn.SetDeadline(packetDeadline(ctx)) != nil {
		return false, nil
	}
	packet, err := readHandoffPacket(conn, len(request), peer)
	if err != nil || !bytes.Equal(packet, request) || !handoffEOF(conn, peer) {
		return false, nil
	}
	consume()
	if ctx.Err() != nil || !cutoff.After(time.Now()) {
		return true, errors.New("physical admission grant expired before delivery")
	}
	if n, err := conn.Write(body); err != nil || n != len(body) {
		return true, errors.New("physical admission grant delivery is unconfirmed")
	}
	return true, nil
}

func readPhysicalRecipientGrant(ctx context.Context, scope voicewire.CallbackPhysicalTransferScope) (voicewire.CallbackPhysicalTransferResponse, error) {
	var empty voicewire.CallbackPhysicalTransferResponse
	if os.Geteuid() != physicalAdmissionUID || !scope.Valid() || !scope.Deadline.After(time.Now()) {
		return empty, errors.New("physical admission does not have a live prepared handoff")
	}
	dir, err := openControlDir(physicalAdmissionHandoffRoot, relayUID, relayGID)
	if err != nil {
		return empty, err
	}
	defer unix.Close(dir)
	var fs unix.Statfs_t
	if err := unix.Fstatfs(dir, &fs); err != nil || fs.Flags&unix.ST_RDONLY == 0 {
		return empty, errors.New("physical admission requires a read-only handoff mount")
	}
	conn, err := connectHandoff(ctx, dir, relayUID, relayGID)
	if err != nil {
		return empty, errors.New("physical admission could not receive its one scoped grant")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	request := physicalAdmissionHandoffRequest(scope)
	if err := conn.SetDeadline(packetDeadline(ctx)); err != nil {
		return empty, errors.New("physical admission handoff deadline is unavailable")
	}
	if n, err := conn.Write(request); err != nil || n != len(request) || conn.CloseWrite() != nil {
		return empty, errors.New("physical admission scope request was not sent exactly once")
	}
	body, err := readHandoffPacket(conn, maxPacket, relayUID)
	var grant voicewire.CallbackPhysicalTransferResponse
	if err != nil || !handoffEOF(conn, relayUID) || !wirejson.Decode(body, &grant) || !validPhysicalRecipientGrant(scope, grant) {
		return empty, errors.New("physical admission did not receive a complete fresh grant")
	}
	canonical, err := json.Marshal(grant)
	if err != nil || !bytes.Equal(body, canonical) || ctx.Err() != nil || !grant.ExecuteUntil.After(time.Now()) {
		return empty, errors.New("physical admission grant is noncanonical or has expired")
	}
	return grant, nil
}

func physicalAdmissionHandoffRequest(scope voicewire.CallbackPhysicalTransferScope) []byte {
	body, _ := json.Marshal(scope)
	digest := sha256.Sum256(body)
	return []byte("physical-admission/1 " + hex.EncodeToString(digest[:]) + "\n")
}

func validPhysicalRecipientGrant(scope voicewire.CallbackPhysicalTransferScope, grant voicewire.CallbackPhysicalTransferResponse) bool {
	return scope.Valid() && grant.Outcome == "stored" && grant.Tenant == scope.Tenant && grant.Attempt == scope.Attempt &&
		grant.Runtime == scope.Runtime && grant.Request == scope.Request && grant.Recipient == scope.Recipient &&
		grant.ReadinessNonce == scope.ReadinessNonce && validHex(grant.ReadinessDigest) && validHex(grant.CustodyDigest) &&
		voicewire.IsUUID(grant.EligibilityID) && voicewire.IsUUID(grant.SwitchCore) && voicewire.IsUUID(grant.AdapterBoot) &&
		voicewire.IsUUID(grant.Station) && grant.Station != grant.Attempt && grant.Station != grant.Recipient &&
		grant.OriginalDeadline != nil && grant.ExecuteUntil != nil && validSocketTime(*grant.OriginalDeadline) &&
		validSocketTime(*grant.ExecuteUntil) && grant.OriginalDeadline.Equal(scope.Deadline) &&
		!grant.ExecuteUntil.After(*grant.OriginalDeadline)
}
