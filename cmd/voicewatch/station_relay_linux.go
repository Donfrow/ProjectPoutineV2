package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/wirejson"
)

const stationRelayInputDirectory = "/station-relay-input"

func commandStationRelay(action string) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if action == "station-execute" {
		return executeStationOnce(ctx, os.Stdout)
	}
	if action == "station-retire-manual-generation" {
		return retireStationManualGeneration(ctx, os.Stdout)
	}
	if action == "station-witness-park" {
		return witnessStationPark(ctx, os.Stdout)
	}
	if action == "station-witness-park-submit" {
		return submitStationPark(ctx, os.Stdout)
	}
	if action == "station-recipient-eligibility" {
		return requestStationRecipientEligibility(ctx, os.Stdin, os.Stdout)
	}
	if action == "station-terminal-custody" {
		return stationTerminalCustody(ctx, os.Stdout)
	}
	if action == "station-terminal-custody-inspect" {
		return inspectStationTerminalCustody(ctx, os.Stdout)
	}
	if action == "station-terminal-custody-park" {
		return stationTerminalCustodyPark(ctx, os.Stdout)
	}
	if action == "station-witness-terminal-custody-submit" {
		return submitStationTerminalCustodyAttestation(ctx, os.Stdout)
	}
	if action == "station-terminal-custody-continue" {
		return stationTerminalCustodyContinue(ctx, os.Stdout)
	}
	if action == "station-witness-terminal-custody-continue" {
		return submitStationTerminalCustodyContinuation(ctx, os.Stdout)
	}
	if action == "station-request-physical-custody-transfer" {
		return requestStationPhysicalCustodyTransfer(ctx, os.Stdout)
	}
	if action == "station-terminal-custody-recipient" {
		return stationTerminalCustodyRecipient(ctx, os.Stdout)
	}
	if action == "station-execute-physical-admission" {
		return executeStationPhysicalAdmission(ctx, os.Stdout)
	}
	if action == "station-execute-physical-admission-no-answer" {
		return executeStationPhysicalAdmissionMode(ctx, os.Stdout, true)
	}
	if action == "station-request-physical-recipient-transfer" {
		return requestStationPhysicalRecipientTransfer(ctx, os.Stdout)
	}
	switch action {
	case "station-recipient-admission-read":
		return runPhysicalRecipientReader(ctx, os.Stdout)
	case "station-recipient-admission-broker":
		return runPhysicalRecipientAdmissionBroker(ctx, os.Stdout)
	case "station-recipient-admission-inspect":
		return inspectPhysicalRecipientAdmission(ctx, os.Stdout)
	case "station-recipient-admission-public-key":
		return printPhysicalRecipientAdmissionPublicKey(os.Stdout)
	case "station-recipient-admission-read-park":
		return runPhysicalRecipientParkReader(ctx, os.Stdout, false)
	case "station-recipient-admission-read-bridge-media":
		return runPhysicalRecipientParkReader(ctx, os.Stdout, true)
	case "station-recipient-admission-read-ringing":
		return runPhysicalRecipientRingingReader(ctx, os.Stdout)
	case "station-recipient-admission-broker-park":
		return runRecipientAdmissionBrokerMode(ctx, os.Stdout, true)
	case "station-recipient-admission-inspect-park":
		return inspectRecipientAdmissionMode(ctx, os.Stdout, true)
	case "station-recipient-park-proof-submit":
		return submitPhysicalRecipientParkProof(ctx, os.Stdout)
	case "station-recipient-park-proof-replay":
		return replayPhysicalRecipientParkProof(ctx, os.Stdout)
	case "station-physical-bridge-grant":
		return executeStationPhysicalBridgeGrant(ctx, os.Stdout)
	case "station-physical-end":
		return executeStationPhysicalEnd(ctx, os.Stdout, false)
	case "station-physical-connected-end":
		return executeStationPhysicalEnd(ctx, os.Stdout, true)
	case "station-dispatch-physical-end":
		return dispatchStationPhysicalEnd(ctx, os.Stdout)
	case "station-physical-connected":
		return executeStationPhysicalConnected(ctx, os.Stdout)
	case "station-physical-connected-confirm-replay":
		return replayStationPhysicalConnectedConfirmation(ctx, os.Stdout)
	case "station-witness-physical-pickup-native":
		return submitStationPhysicalPickupNative(ctx, os.Stdout)
	case "station-witness-terminal-pair-submit":
		return submitPhysicalTerminalPair(ctx, os.Stdout)
	case "station-witness-terminal-pair-replay":
		return replayPhysicalTerminalPair(ctx, os.Stdout)
	case "station-witness-no-answer-station":
		return runNoAnswerStation(ctx, os.Stdout)
	case "station-witness-no-answer-recipient":
		return runNoAnswerRecipient(ctx, os.Stdout)
	case "station-witness-no-answer-recipient-gated":
		return runGatedNoAnswerRecipient(ctx, os.Stdout)
	case "station-apply-no-answer":
		return runNoAnswerApply(ctx, os.Stdout)
	case "station-terminal-custody-recipient-proof":
		return stationTerminalCustodyRecipientProof(ctx, os.Stdout)
	}
	if action == "station-witness" || action == "station-witness-submit" {
		if os.Geteuid() != 65533 {
			return errors.New("station witness requires its dedicated Unix identity")
		}
		pair, err := stationrelay.Read(ctx)
		if err != nil {
			return err
		}
		if action == "station-witness-submit" {
			return submitStationWitnessPair(ctx, pair, os.Stdout)
		}
		return json.NewEncoder(os.Stdout).Encode(pair)
	}
	if os.Geteuid() != 65532 {
		return errors.New("station relay requires its dedicated Unix identity")
	}
	dir, err := unix.Open(stationRelayInputDirectory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return errors.New("private station relay inputs are unavailable")
	}
	defer unix.Close(dir)
	var info unix.Stat_t
	if err := unix.Fstat(dir, &info); err != nil || info.Uid != uint32(os.Geteuid()) || info.Mode&0o7777 != 0o700 {
		return errors.New("station relay inputs require a private directory")
	}
	var scope stationrelay.Scope
	data, err := readStationRelayInput(dir, "scope.json", 1536)
	if err != nil || !wirejson.Decode(data, &scope) || !scope.Valid() {
		return errors.New("station relay scope is invalid")
	}
	password, err := readStationRelayInput(dir, "esl-password", 64)
	if err != nil || !observerPassword.Match(password) {
		return errors.New("station relay ESL credential is unavailable")
	}
	if action == "station-relay-park" {
		return relayStationPark(ctx, dir, scope, string(password), os.Stdout)
	}
	if action == "station-relay-terminal-custody" {
		return relayStationTerminalCustody(ctx, scope, string(password), waitStationTerminalAnchor, os.Stdout)
	}
	if action == "station-relay-terminal-custody-park" {
		return relayStationTerminalCustodyPark(ctx, scope, string(password), os.Stdout)
	}
	if action == "station-relay-terminal-custody-continue" {
		return relayStationTerminalCustodyContinue(ctx, scope, string(password), os.Stdout)
	}
	if action == "station-relay-terminal-custody-transfer" {
		return relayStationTerminalCustodyTransfer(ctx, scope, string(password), os.Stdout)
	}
	if action == "station-relay-terminal-custody-recipient-proof" {
		return relayStationTerminalCustodyRecipientProof(ctx, scope, string(password), os.Stdout)
	}
	if action == "station-relay-terminal-custody-recipient" {
		return relayStationTerminalCustodyRecipient(ctx, scope, string(password), os.Stdout)
	}
	pair, err := stationrelay.Capture(ctx, scope, string(password), func() {
		fmt.Fprintln(os.Stdout, "station relay subscribed")
		fmt.Fprintf(os.Stdout, "STATION_RELAY_SCOPE %x\n", sha256.Sum256(data))
	})
	if err != nil {
		return err
	}
	return stationrelay.Serve(ctx, pair)
}

func readStationRelayInput(dir int, name string, limit int64) ([]byte, error) {
	fd, err := unix.Openat(dir, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, errors.New("station relay input could not be opened")
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	var info unix.Stat_t
	if err := unix.Fstat(fd, &info); err != nil || info.Mode&unix.S_IFMT != unix.S_IFREG ||
		info.Uid != uint32(os.Geteuid()) || info.Mode&0o7777 != 0o400 || info.Nlink != 1 ||
		info.Size < 1 || info.Size > limit {
		return nil, errors.New("station relay input is not a bounded private file")
	}
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(data)) != info.Size {
		return nil, errors.New("could not read the exact station relay input")
	}
	return data, nil
}
