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
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const physicalAdmissionDirectory = "/station-physical-admission"

func executeStationPhysicalAdmission(ctx context.Context, out io.Writer) error {
	return executeStationPhysicalAdmissionMode(ctx, out, false)
}

type noAnswerAdmissionInput struct {
	OperatorNonce string    `json:"operatorNonce"`
	ReadyUntil    time.Time `json:"readyUntil"`
}

func executeStationPhysicalAdmissionMode(ctx context.Context, out io.Writer, noAnswer bool) error {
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
	ready := func() {
		fmt.Fprintf(out, "STATION_PHYSICAL_ADMISSION_READY %s\n", provision.Attempt)
	}
	joined := func() {
		fmt.Fprintf(out, "STATION_PHYSICAL_ADMISSION_JOINED %s\n", provision.Attempt)
	}
	if noAnswer {
		if os.Getenv(stationExecutorRingingEnv) != "1" || !provision.PhysicalBridge {
			return errors.New("physical no-answer admission is unavailable")
		}
		return executeNoAnswerAdmission(ctx, out, dir, provision, creds, ready, joined)
	}
	return stationrelay.ExecutePhysicalAdmission(ctx, provision, creds, ready, joined, func() {
		fmt.Fprintf(out, "STATION_PHYSICAL_ADMISSION_ORIGINATED %s %s\n", provision.Attempt, provision.Recipient)
	})
}

func executeNoAnswerAdmission(ctx context.Context, out io.Writer, dir int, provision stationrelay.PhysicalAdmissionProvision,
	creds stationrelay.PhysicalAdmissionCredentials, ready, joined func()) error {
	body, err := readStationWitnessInput(dir, "no-answer.json", 512)
	var input noAnswerAdmissionInput
	if err != nil || !decodeNoAnswerFile(body, &input) || !voicewire.IsUUID(input.OperatorNonce) ||
		!input.ReadyUntil.After(time.Now()) || !input.ReadyUntil.Before(provision.Deadline) {
		return errors.New("physical no-answer admission input is invalid")
	}
	plan := stationrelay.PhysicalNoAnswerPlan{
		CallbackNoAnswerScope: voicewire.CallbackNoAnswerScope{Tenant: provision.Tenant, Attempt: provision.Attempt,
			Runtime: provision.Runtime, SwitchCore: provision.SwitchCore, AdapterBoot: provision.AdapterBoot},
		OperatorNonce: input.OperatorNonce, Recipient: provision.Recipient, ReadinessNonce: provision.ReadinessNonce,
		OriginalDeadline: provision.Deadline,
	}
	prewarm, cancel := context.WithDeadline(ctx, input.ReadyUntil)
	defer cancel()
	gate, err := stationrelay.OpenPhysicalNoAnswerGate(prewarm, plan)
	if err != nil {
		return err
	}
	defer gate.Close()
	return stationrelay.ExecutePhysicalNoAnswerAdmission(prewarm, provision, creds, input.ReadyUntil, gate.Confirm, ready, joined, func() {
		fmt.Fprintf(out, "STATION_PHYSICAL_NO_ANSWER_SENT %s %s\n", provision.Attempt, provision.Recipient)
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
