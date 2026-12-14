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

const (
	physicalBridgeHandoffRoot = "/station-physical-bridge-handoff"
	PhysicalBridgeBrokerUID   = 65541
	physicalBridgePacketMax   = voicewire.MaxCallbackPhysicalParkProofBytes + 384
)

type PhysicalBridgeScope struct {
	Proof      voicewire.CallbackPhysicalParkProofScope `json:"proof"`
	Request    string                                   `json:"request"`
	SetupUntil *time.Time                               `json:"setupUntil,omitempty"`
}

func (scope PhysicalBridgeScope) Valid() bool {
	return scope.Proof.Valid() && voicewire.IsUUID(scope.Request) && (scope.SetupUntil == nil ||
		validSocketTime(*scope.SetupUntil) && scope.SetupUntil.Before(scope.Proof.OriginalDeadline))
}

type PhysicalBridgeProof struct {
	Envelope voicewire.CallbackPhysicalParkProofEnvelope `json:"envelope"`
	Ack      voicewire.CallbackPhysicalParkProofResponse `json:"ack"`
}

func (proof PhysicalBridgeProof) matches(scope PhysicalBridgeScope) bool {
	at := proof.Ack.RecordedAt
	return scope.Valid() && scope.Proof.Matches(proof.Envelope) &&
		proof.Ack.Outcome == "stored" && proof.Ack.Digest == proof.Envelope.ProofDigest &&
		at != nil && validSocketTime(*at) && !at.Before(proof.Envelope.Proof.ObservedAt) &&
		at.Before(proof.Envelope.Proof.ObservedAt.Add(time.Second)) && at.Before(scope.Proof.OriginalDeadline)
}

func physicalBridgeProofRequest(scope PhysicalBridgeScope) []byte {
	body, _ := json.Marshal(scope)
	digest := sha256.Sum256(body)
	return []byte("physical-bridge-proof/1 " + hex.EncodeToString(digest[:]) + "\n")
}

func physicalBridgeHandoffDirectory(producer bool) (int, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	root, err := unix.Open(physicalBridgeHandoffRoot, flags, 0)
	if err != nil {
		return -1, err
	}
	defer unix.Close(root)
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(root, &info) != nil || info.Uid != 0 || info.Gid != relayGID || info.Mode&unix.S_ISGID == 0 ||
		unix.Fstatfs(root, &fs) != nil || (fs.Flags&unix.ST_RDONLY != 0) == producer {
		return -1, errors.New("physical bridge handoff mount has an invalid boundary")
	}
	created := false
	if producer {
		err = unix.Mkdirat(root, controlDir, 0750)
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return -1, err
		}
		created = err == nil
	}
	dir, err := unix.Openat(root, controlDir, flags, 0)
	if err != nil {
		return -1, err
	}
	if (created && unix.Fchmod(dir, 02750) != nil) || unix.Fstat(dir, &info) != nil ||
		info.Uid != physicalRecipientParkProofUID || info.Gid != relayGID || info.Mode&07777 != 02750 {
		unix.Close(dir)
		return -1, errors.New("physical bridge handoff control directory has an invalid owner or mode")
	}
	return dir, nil
}

// PreparePhysicalBridgeProofHandoff makes the reporter's fixed private control
// directory available before it waits for the original V5 handoff.
func PreparePhysicalBridgeProofHandoff() error {
	if os.Geteuid() != physicalRecipientParkProofUID {
		return errors.New("physical bridge proof requires the dedicated reporter identity")
	}
	dir, err := physicalBridgeHandoffDirectory(true)
	if err == nil {
		unix.Close(dir)
	}
	return err
}

// ServePhysicalBridgeProof publishes the exact envelope and its first stored
// receipt to one verified broker. Delivery is spent before writing.
func ServePhysicalBridgeProof(ctx context.Context, scope PhysicalBridgeScope, proof PhysicalBridgeProof) error {
	if os.Geteuid() != physicalRecipientParkProofUID || !proof.matches(scope) {
		return errors.New("physical bridge proof handoff is unavailable")
	}
	cutoff := earlierPhysicalAdmissionCutoff(scope.Proof.OriginalDeadline, proof.Envelope.Proof.ObservedAt.Add(time.Second))
	ctx, cancel := context.WithDeadline(ctx, cutoff)
	defer cancel()
	body, err := json.Marshal(proof)
	if err != nil || len(body) > physicalBridgePacketMax || ctx.Err() != nil {
		return errors.New("physical bridge proof handoff is unavailable")
	}
	dir, err := physicalBridgeHandoffDirectory(true)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	listener, err := listenHandoff(dir, physicalRecipientParkProofUID, relayGID)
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
	request := physicalBridgeProofRequest(scope)
	for range 16 {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return errors.New("physical bridge proof was not delivered")
		}
		spent, err := sendAdmissionGrant(ctx, conn, PhysicalBridgeBrokerUID, cutoff, request, body, unpublish)
		if spent {
			return err
		}
	}
	return errors.New("physical bridge proof exceeded its peer budget")
}

func ReadPhysicalBridgeProof(ctx context.Context, scope PhysicalBridgeScope) (PhysicalBridgeProof, error) {
	var proof PhysicalBridgeProof
	if os.Geteuid() != PhysicalBridgeBrokerUID || !scope.Valid() || !scope.Proof.OriginalDeadline.After(time.Now()) {
		return proof, errors.New("physical bridge broker has no live prepared handoff")
	}
	ctx, cancel := context.WithDeadline(ctx, scope.Proof.OriginalDeadline)
	defer cancel()
	var dir int
	for {
		var err error
		dir, err = physicalBridgeHandoffDirectory(false)
		if err == nil {
			break
		}
		if !errors.Is(err, unix.ENOENT) {
			return proof, err
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return proof, errors.New("physical bridge reporter control did not become available")
		case <-timer.C:
		}
	}
	defer unix.Close(dir)
	conn, err := connectHandoff(ctx, dir, physicalRecipientParkProofUID, relayGID)
	if err != nil {
		return proof, errors.New("physical bridge broker could not reach the prepared reporter")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	request := physicalBridgeProofRequest(scope)
	if err := conn.SetDeadline(packetDeadline(ctx)); err != nil {
		return proof, err
	}
	if n, err := conn.Write(request); err != nil || n != len(request) || conn.CloseWrite() != nil {
		return proof, errors.New("physical bridge proof request was unconfirmed")
	}
	body, err := readHandoffPacket(conn, physicalBridgePacketMax, physicalRecipientParkProofUID)
	if err != nil || !handoffEOF(conn, physicalRecipientParkProofUID) ||
		!wirejson.Decode(body, &proof) || !proof.matches(scope) || ctx.Err() != nil ||
		!proof.Envelope.Proof.ObservedAt.Add(time.Second).After(time.Now()) {
		return PhysicalBridgeProof{}, errors.New("physical bridge broker did not receive a fresh exact proof")
	}
	canonical, err := json.Marshal(proof)
	if err != nil || !bytes.Equal(body, canonical) {
		return PhysicalBridgeProof{}, errors.New("physical bridge proof handoff is noncanonical")
	}
	return proof, nil
}
