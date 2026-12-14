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
	PhysicalPickupNativeReporterUID = 65542
	physicalPickupNativeHandoffRoot = "/station-physical-pickup-native-handoff"
)

type PhysicalPickupNativeBinding struct {
	Attempt          string    `json:"attempt"`
	GrantID          string    `json:"grantId"`
	ProofDigest      string    `json:"proofDigest"`
	OriginalDeadline time.Time `json:"originalDeadline"`
}

func (binding PhysicalPickupNativeBinding) Valid() bool {
	return voicewire.IsUUID(binding.Attempt) && voicewire.IsUUID(binding.GrantID) && validHex(binding.ProofDigest) &&
		validSocketTime(binding.OriginalDeadline)
}

type PhysicalPickupNativeObservation struct {
	Anchor     voicewire.CallbackPhysicalPickupAnchor `json:"anchor"`
	RawAt      time.Time                              `json:"rawAt"`
	ObservedAt time.Time                              `json:"observedAt"`
}

func (observation PhysicalPickupNativeObservation) matches(binding PhysicalPickupNativeBinding) bool {
	a := observation.Anchor
	return binding.Valid() && a.Valid() && a.Attempt == binding.Attempt && a.GrantID == binding.GrantID &&
		a.ProofDigest == binding.ProofDigest && validSocketTime(observation.RawAt) && validSocketTime(observation.ObservedAt) &&
		!observation.ObservedAt.Before(a.CommitAt) && !observation.ObservedAt.Before(observation.RawAt) &&
		observation.ObservedAt.Before(binding.OriginalDeadline) && observation.ObservedAt.Before(a.CommitAt.Add(2*time.Second))
}

func physicalPickupNativeRequest(binding PhysicalPickupNativeBinding) []byte {
	body, _ := json.Marshal(binding)
	digest := sha256.Sum256(body)
	return []byte("physical-pickup-native/1 " + hex.EncodeToString(digest[:]) + "\n")
}

func ServePhysicalPickupNativeObservation(ctx context.Context, binding PhysicalPickupNativeBinding, observation PhysicalPickupNativeObservation) error {
	if os.Geteuid() != relayUID || !observation.matches(binding) {
		return errors.New("native pickup observation does not match the exact trusted source and grant")
	}
	cutoff := earlierPhysicalAdmissionCutoff(binding.OriginalDeadline, observation.Anchor.CommitAt.Add(2*time.Second))
	ctx, cancel := context.WithDeadline(ctx, cutoff)
	defer cancel()
	body, err := json.Marshal(observation)
	if err != nil || ctx.Err() != nil {
		return errors.New("native pickup observation is unavailable")
	}
	dir, err := openControlDir(physicalPickupNativeHandoffRoot, relayUID, relayGID)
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
	request := physicalPickupNativeRequest(binding)
	for range 8 {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return errors.New("native pickup observation was not delivered")
		}
		spent, err := sendAdmissionGrant(ctx, conn, PhysicalPickupNativeReporterUID, cutoff, request, body, unpublish)
		if spent {
			return err
		}
	}
	return errors.New("native pickup observation exceeded its peer budget")
}

func ReadPhysicalPickupNativeObservation(ctx context.Context, binding PhysicalPickupNativeBinding) (PhysicalPickupNativeObservation, error) {
	var observation PhysicalPickupNativeObservation
	if os.Geteuid() != PhysicalPickupNativeReporterUID || !binding.Valid() {
		return observation, errors.New("native pickup reporter has no exact prepared grant")
	}
	ctx, cancel := context.WithDeadline(ctx, binding.OriginalDeadline)
	defer cancel()
	dir, err := openControlDir(physicalPickupNativeHandoffRoot, relayUID, relayGID)
	if err != nil {
		return observation, err
	}
	defer unix.Close(dir)
	var fs unix.Statfs_t
	if unix.Fstatfs(dir, &fs) != nil || fs.Flags&unix.ST_RDONLY == 0 {
		return observation, errors.New("native pickup reporter requires a read-only source mount")
	}
	conn, err := connectHandoff(ctx, dir, relayUID, relayGID)
	if err != nil {
		return observation, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	request := physicalPickupNativeRequest(binding)
	if err := conn.SetDeadline(packetDeadline(ctx)); err != nil {
		return observation, err
	}
	if n, err := conn.Write(request); err != nil || n != len(request) || conn.CloseWrite() != nil {
		return observation, errors.New("native pickup reporter request is unconfirmed")
	}
	body, err := readHandoffPacket(conn, 1536, relayUID)
	if err != nil || !handoffEOF(conn, relayUID) || !wirejson.Decode(body, &observation) ||
		!observation.matches(binding) || ctx.Err() != nil || !observation.Anchor.CommitAt.Add(2*time.Second).After(time.Now()) {
		return PhysicalPickupNativeObservation{}, errors.New("native pickup reporter did not receive one exact observation")
	}
	canonical, err := json.Marshal(observation)
	if err != nil || !bytes.Equal(body, canonical) {
		return PhysicalPickupNativeObservation{}, errors.New("native pickup observation is noncanonical")
	}
	return observation, nil
}
