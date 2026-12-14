package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	stationParkProofDirectory            = "/station-park-proof"
	stationRecipientEligibilityDirectory = "/station-recipient-eligibility"
	stationParkProofBundleEnv            = "V2_CALLBACK_PARK_PROOF_BUNDLE"
)

type stationParkProofScope struct {
	Tenant        string `json:"tenant"`
	Attempt       string `json:"attempt"`
	Runtime       string `json:"runtime"`
	SwitchCore    string `json:"switchCore"`
	AdapterBoot   string `json:"adapterBoot"`
	ObservationID string `json:"observationId"`
	Challenge     string `json:"challenge"`
}

func submitStationPark(ctx context.Context, out io.Writer) error {
	scope, err := loadStationParkReadScope()
	if err != nil {
		return err
	}
	mode := os.Getenv(stationParkProofBundleEnv)
	var privateOutput physicalTransferRegistrationPipe
	if mode != "" {
		privateOutput, err = openInstalledStationProofPipe(out, mode)
		if err != nil {
			return err
		}
		defer privateOutput.close()
	}
	dir, err := openStationWitnessDirectory(stationParkProofDirectory)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var proof stationParkProofScope
	if !readStationCanonicalScope(dir, &proof) || !voicewire.IsUUID(proof.ObservationID) || proof.Challenge != scope.Challenge ||
		proof.Tenant != scope.Tenant || proof.Attempt != scope.Attempt || proof.Runtime != scope.Runtime ||
		proof.SwitchCore != scope.Core || proof.AdapterBoot != scope.Generation {
		return errors.New("station Park proof scope does not match the provisioned native observation")
	}
	identity, roots, err := stationWitnessTLS(dir, voicewire.CallbackStationParkWitnessName)
	if err != nil {
		return err
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackStationParkWitnessName)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()

	ctx, cancel := context.WithDeadline(ctx, scope.Deadline)
	defer cancel()
	park, observedAt, err := stationrelay.ReadParkObserved(ctx, scope)
	if err != nil {
		return err
	}
	checkpoint := voicewire.CallbackStationParkCheckpoint{
		Tenant: park.Tenant, Attempt: park.Attempt, Runtime: park.Runtime, SwitchCore: park.Core, AdapterBoot: park.Generation,
		ObservationID: proof.ObservationID, Challenge: scope.Challenge, Leg: park.Park.Leg, Sequence: park.Park.Sequence,
		RawAt: park.Park.RawAt, CommitAt: park.CommitAt, ObservedAt: observedAt,
	}
	if mode == "required" {
		cutoff := observedAt.Add(2 * time.Second)
		if scope.Deadline.Before(cutoff) {
			cutoff = scope.Deadline
		}
		now := time.Now()
		bounded, stop := context.WithDeadline(ctx, now.Add(cutoff.Sub(now)))
		defer stop()
		receipt, err := voicewire.SubmitCallbackStationParkCheckpoint(bounded, client, checkpoint)
		if err != nil {
			return err
		}
		return writeStationParkProofBundle(bounded, cutoff, privateOutput, voicewire.CallbackStationParkProofBundle{
			Checkpoint: checkpoint, ParkAck: receipt,
		})
	}
	receipt, err := voicewire.SubmitCallbackStationParkCheckpoint(ctx, client, checkpoint)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(receipt)
}

func writeStationParkProofBundle(ctx context.Context, cutoff time.Time, pipe physicalTransferRegistrationPipe, proof voicewire.CallbackStationParkProofBundle) error {
	refused := errors.New("station Park bundle did not publish the first committed proof inside its original window")
	if !proof.Valid() || !proof.ParkAck.RecordedAt.Before(cutoff) {
		return refused
	}
	body, err := json.Marshal(proof)
	if err != nil || !writeStationPrivatePipeFrame(ctx, cutoff, pipe, append(body, '\n')) {
		return refused
	}
	return nil
}

type stationRecipientEligibilityScope struct {
	Tenant    string `json:"tenant"`
	Attempt   string `json:"attempt"`
	Runtime   string `json:"runtime"`
	Request   string `json:"request"`
	Recipient string `json:"recipient"`
}

func requestStationRecipientEligibility(ctx context.Context, in *os.File, out io.Writer) error {
	if os.Geteuid() != 65535 {
		return errors.New("station recipient eligibility requires its dedicated Unix identity")
	}
	dir, err := openStationWitnessDirectory(stationRecipientEligibilityDirectory)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var scope stationRecipientEligibilityScope
	if !readStationCanonicalScope(dir, &scope) {
		return errors.New("invalid station recipient eligibility scope")
	}
	identity, roots, err := stationWitnessTLS(dir, voicewire.CallbackRecipientEligibilityName)
	if err != nil {
		return err
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackRecipientEligibilityName)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	digest, err := readStationEligibilityDigest(ctx, in)
	if err != nil {
		return errors.New("station recipient eligibility requires a bounded Park digest input")
	}
	request := voicewire.CallbackRecipientEligibilityRequest{
		Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Request: scope.Request, Recipient: scope.Recipient,
		ParkDigest: digest,
	}
	result, err := voicewire.RequestCallbackRecipientEligibility(ctx, client, request)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}

func readStationEligibilityDigest(ctx context.Context, in *os.File) (string, error) {
	info, err := in.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		if info.Mode()&os.ModeNamedPipe == 0 {
			return "", errors.New("unsupported Park digest input")
		}
		fd, err := unix.FcntlInt(in.Fd(), unix.F_DUPFD_CLOEXEC, 0)
		if err != nil {
			return "", err
		}
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		if err != nil {
			unix.Close(fd)
			return "", err
		}
		if err := unix.SetNonblock(fd, true); err != nil {
			unix.Close(fd)
			return "", err
		}
		pipe := os.NewFile(uintptr(fd), "Park digest input")
		defer pipe.Close()
		defer unix.FcntlInt(uintptr(fd), unix.F_SETFL, flags)
		deadline, ok := ctx.Deadline()
		if !ok {
			return "", errors.New("missing Park digest input deadline")
		}
		if err := pipe.SetReadDeadline(deadline); err != nil {
			return "", err
		}
		in = pipe
	}
	body, err := io.ReadAll(io.LimitReader(in, 66))
	if err != nil {
		return "", err
	}
	return string(bytes.TrimSuffix(body, []byte{'\n'})), ctx.Err()
}

func readStationCanonicalScope(dir int, scope any) bool {
	return readStationWitnessCanonical(dir, "scope.json", scope)
}

func readStationWitnessCanonical(dir int, name string, scope any) bool {
	body, err := readStationWitnessInput(dir, name, 1024)
	if err != nil || !wirejson.Decode(body, scope) {
		return false
	}
	canonical, err := json.Marshal(scope)
	return err == nil && bytes.Equal(body, canonical)
}
