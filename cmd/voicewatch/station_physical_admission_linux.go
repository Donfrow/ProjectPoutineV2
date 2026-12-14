package main

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
)

const physicalAdmissionDirectory = "/station-physical-admission"

func executeStationPhysicalAdmission(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != 65538 {
		return errors.New("physical station admission requires its dedicated Unix identity")
	}
	dir, err := openStationWitnessDirectory(physicalAdmissionDirectory)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	body, err := readStationWitnessInput(dir, "scope.json", 1024)
	provision, valid := decodePhysicalAdmissionProvision(body)
	if err != nil || !valid {
		return errors.New("physical station admission scope is invalid")
	}
	var creds stationrelay.PhysicalAdmissionCredentials
	key, err := readStationWitnessInput(dir, "station-key", 64)
	if err != nil || !observerPassword.Match(key) {
		return errors.New("physical station admission signing key is unavailable")
	}
	if n, err := hex.Decode(creds.SigningKey[:], key); err != nil || n != len(creds.SigningKey) {
		return errors.New("physical station admission signing key is invalid")
	}
	password, err := readStationWitnessInput(dir, "esl-password", 64)
	if err != nil || !observerPassword.Match(password) {
		return errors.New("physical station admission ESL credential is unavailable")
	}
	creds.ESLPassword = string(password)
	return stationrelay.ExecutePhysicalAdmission(ctx, provision, creds, func() {
		fmt.Fprintf(out, "STATION_PHYSICAL_ADMISSION_READY %s\n", provision.Attempt)
	}, func() {
		fmt.Fprintf(out, "STATION_PHYSICAL_ADMISSION_JOINED %s\n", provision.Attempt)
	}, func() {
		fmt.Fprintf(out, "STATION_PHYSICAL_ADMISSION_ORIGINATED %s %s\n", provision.Attempt, provision.Recipient)
	})
}

func decodePhysicalAdmissionProvision(body []byte) (stationrelay.PhysicalAdmissionProvision, bool) {
	var provision stationrelay.PhysicalAdmissionProvision
	if json.Unmarshal(body, &provision) != nil || !provision.Valid() {
		return stationrelay.PhysicalAdmissionProvision{}, false
	}
	canonical, err := json.Marshal(provision)
	if err != nil || !bytes.Equal(body, canonical) {
		return stationrelay.PhysicalAdmissionProvision{}, false
	}
	return provision, true
}
