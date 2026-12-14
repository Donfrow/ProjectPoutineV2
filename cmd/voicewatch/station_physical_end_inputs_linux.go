package main

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
)

const (
	physicalEndPlanDir  = "/station-physical-end-plan/input"
	physicalEndTLSDir   = "/station-physical-end-tls/input"
	physicalEndAuthDir  = "/station-physical-end-native/input"
	physicalEndPlanName = "request.json"
)

func readPhysicalEndCredentials() (stationrelay.PhysicalEndCredentials, error) {
	var credentials stationrelay.PhysicalEndCredentials
	dir, err := openStationWitnessDirectory(physicalEndAuthDir)
	if err != nil {
		return credentials, err
	}
	defer unix.Close(dir)
	decode := func(name string) ([]byte, error) {
		raw, err := readStationWitnessInput(dir, name, 64)
		if err != nil || len(raw) != 64 {
			return nil, errors.New("physical End native credential is unavailable")
		}
		decoded, err := hex.DecodeString(string(raw))
		if err != nil || hex.EncodeToString(decoded) != string(raw) {
			return nil, errors.New("physical End native credential is invalid")
		}
		return decoded, nil
	}
	key, err := decode("end-key")
	if err != nil {
		return credentials, err
	}
	copy(credentials.SigningKey[:], key)
	password, err := decode("esl-password")
	if err != nil {
		return credentials, err
	}
	credentials.ESLPassword = hex.EncodeToString(password)
	return credentials, nil
}

func awaitPhysicalEndPlan(ctx context.Context, name string, scope any) error {
	dir, err := openStationWitnessDirectory(physicalEndPlanDir)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for terminalCustodyNameAbsent(dir, name) {
		select {
		case <-ctx.Done():
			return errors.New("physical End worker received no committed scoped request")
		case <-tick.C:
		}
	}
	if ctx.Err() != nil || !readStationWitnessCanonical(dir, name, scope) {
		return errors.New("physical End worker received an invalid scoped request")
	}
	return nil
}
