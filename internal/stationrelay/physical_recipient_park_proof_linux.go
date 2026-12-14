package stationrelay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const physicalRecipientParkProofRoot = "/station-recipient-park-proof"
const physicalRecipientParkProofUID = 65540

// NewPhysicalRecipientParkProofEnvelope preserves the exact compact proof
// already acknowledged by the V5 writer.
func NewPhysicalRecipientParkProofEnvelope(proof RecipientAdmissionParkProof, anchorDigest, v4GrantDigest string) (voicewire.CallbackPhysicalParkProofEnvelope, error) {
	var result voicewire.CallbackPhysicalParkProofEnvelope
	body, err := json.Marshal(proof)
	if err != nil || !wirejson.Decode(body, &result.Proof) {
		return result, errors.New("physical recipient Park proof is invalid")
	}
	canonical, err := json.Marshal(result.Proof)
	if err != nil || !bytes.Equal(body, canonical) {
		return voicewire.CallbackPhysicalParkProofEnvelope{}, errors.New("physical recipient Park proof does not preserve V5 encoding")
	}
	digest := sha256.Sum256(body)
	result.Version, result.ProofDigest = voicewire.CallbackPhysicalParkProofVersion, hex.EncodeToString(digest[:])
	result.AnchorDigest, result.V4GrantDigest = anchorDigest, v4GrantDigest
	if !result.Valid() {
		return voicewire.CallbackPhysicalParkProofEnvelope{}, errors.New("physical recipient Park proof digests are invalid")
	}
	return result, nil
}

func physicalRecipientParkProofRequest(scope voicewire.CallbackPhysicalParkProofScope) []byte {
	canonical, _ := json.Marshal(scope)
	digest := sha256.Sum256(canonical)
	return []byte("physical-recipient-park-proof/1 " + hex.EncodeToString(digest[:]) + "\n")
}

// ServePhysicalRecipientParkProof publishes the acknowledged V5 envelope to
// the independently provisioned reporter once. A failed send spends it.
func ServePhysicalRecipientParkProof(ctx context.Context, scope voicewire.CallbackPhysicalParkProofScope,
	envelope voicewire.CallbackPhysicalParkProofEnvelope) error {
	if os.Geteuid() != relayUID || !scope.Matches(envelope) || !scope.OriginalDeadline.After(time.Now()) {
		return errors.New("physical recipient Park proof handoff is unavailable")
	}
	ctx, cancel := context.WithDeadline(ctx, scope.OriginalDeadline)
	defer cancel()
	body, err := json.Marshal(envelope)
	if err != nil || len(body) > voicewire.MaxCallbackPhysicalParkProofBytes {
		return errors.New("physical recipient Park proof exceeds its handoff bound")
	}
	dir, err := openControlDir(physicalRecipientParkProofRoot, relayUID, relayGID)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, relayUID, relayGID)
	if err != nil {
		return err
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
	request := physicalRecipientParkProofRequest(scope)
	for range 16 {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return errors.New("physical recipient Park proof was not delivered")
		}
		// The kernel credential, exact request and EOF are checked before
		// the endpoint closes and the framed proof can be exposed.
		spent, err := sendAdmissionGrant(ctx, conn, physicalRecipientParkProofUID, scope.OriginalDeadline, request, body, unpublish)
		if spent {
			return err
		}
	}
	return errors.New("physical recipient Park proof exceeded its handoff peer budget")
}

// ReadPhysicalRecipientParkProof returns the exact verified envelope bytes to
// the reporter so it can make them durable before posting the proof.
func ReadPhysicalRecipientParkProof(ctx context.Context, scope voicewire.CallbackPhysicalParkProofScope) ([]byte, error) {
	if os.Geteuid() != physicalRecipientParkProofUID || !scope.Valid() || !scope.OriginalDeadline.After(time.Now()) {
		return nil, errors.New("physical recipient Park proof reporter scope is unavailable")
	}
	ctx, cancel := context.WithDeadline(ctx, scope.OriginalDeadline)
	defer cancel()
	dir, err := openControlDir(physicalRecipientParkProofRoot, relayUID, relayGID)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	var filesystem unix.Statfs_t
	if err := unix.Fstatfs(dir, &filesystem); err != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
		return nil, errors.New("physical recipient Park proof reporter requires a read-only handoff mount")
	}
	conn, err := connectHandoff(ctx, dir, relayUID, relayGID)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := conn.SetDeadline(packetDeadline(ctx)); err != nil {
		return nil, err
	}
	request := physicalRecipientParkProofRequest(scope)
	if n, err := conn.Write(request); err != nil || n != len(request) || conn.CloseWrite() != nil {
		return nil, errors.New("physical recipient Park proof request was unconfirmed")
	}
	body, err := readHandoffPacket(conn, voicewire.MaxCallbackPhysicalParkProofBytes, relayUID)
	var envelope voicewire.CallbackPhysicalParkProofEnvelope
	if err != nil || !handoffEOF(conn, relayUID) || !wirejson.Decode(body, &envelope) || !scope.Matches(envelope) ||
		ctx.Err() != nil || !scope.OriginalDeadline.After(time.Now()) {
		return nil, errors.New("physical recipient Park proof handoff did not match its immutable scope")
	}
	canonical, err := json.Marshal(envelope)
	if err != nil || !bytes.Equal(body, canonical) {
		return nil, errors.New("physical recipient Park proof handoff is noncanonical")
	}
	return body, nil
}
