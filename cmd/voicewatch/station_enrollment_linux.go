package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	stationEnrollmentLauncherUID = 65547
	stationEnrollmentPlanPath    = "/station-enrollment-plan"
	stationEnrollmentTLSPath     = "/station-enrollment-tls"
	stationEnrollmentPlanName    = "plan.json"
	stationEnrollmentStartup     = 5 * time.Second
)

var errStationEnrollment = errors.New("callback Station enrollment failed")

func runStationEnrollment(ctx context.Context, out io.Writer) error {
	return enrollStation(ctx, out, "")
}

func runPinnedStationEnrollment(ctx context.Context, out io.Writer) error {
	pin := os.Getenv("V2_CALLBACK_ENROLLMENT_OPERATOR_PLAN_SHA256")
	if !observerPassword.MatchString(pin) {
		return errStationEnrollment
	}
	return enrollStation(ctx, out, pin)
}

func enrollStation(ctx context.Context, out io.Writer, pin string) error {
	if os.Geteuid() != stationEnrollmentLauncherUID || os.Getegid() != stationWitnessInputGroup || ctx.Err() != nil {
		return errStationEnrollment
	}
	startup, cancelStartup := context.WithTimeout(ctx, stationEnrollmentStartup)
	defer cancelStartup()
	dir, err := openStationWitnessDirectory(stationEnrollmentPlanPath)
	if err != nil {
		return errStationEnrollment
	}
	plan, err := readStationEnrollmentPlan(dir, time.Now(), pin)
	unix.Close(dir)
	if err != nil || startup.Err() != nil {
		return errStationEnrollment
	}

	tlsDir, err := openStationWitnessDirectory(stationEnrollmentTLSPath)
	if err != nil {
		return errStationEnrollment
	}
	identity, roots, err := stationWitnessTLS(tlsDir, voicewire.CallbackStationEnrollmentName)
	unix.Close(tlsDir)
	if err != nil || startup.Err() != nil || !plan.Valid(time.Now()) {
		return errStationEnrollment
	}
	client, err := voicewire.NewCallbackStationEnrollmentClient(identity, roots, plan)
	if err != nil {
		return errStationEnrollment
	}
	defer client.CloseIdleConnections()
	if startup.Err() != nil {
		return errStationEnrollment
	}
	cancelStartup()
	bounded, cancel := context.WithDeadline(ctx, plan.Deadline)
	defer cancel()
	outcome, err := voicewire.EnrollCallbackStation(bounded, client, plan)
	if err != nil || bounded.Err() != nil || (outcome != "promoted" && outcome != "replayed") {
		return errStationEnrollment
	}
	if _, err := fmt.Fprintf(out, "STATION_CALLBACK_ENROLLMENT %s\n", outcome); err != nil {
		return errStationEnrollment
	}
	return nil
}

func readStationEnrollmentPlan(dir int, now time.Time, pin string) (voicewire.CallbackStationEnrollmentPlan, error) {
	var plan voicewire.CallbackStationEnrollmentPlan
	body, err := readStationWitnessInput(dir, stationEnrollmentPlanName, 1024)
	if err != nil || !wirejson.Decode(body, &plan) || !plan.Valid(now) {
		return voicewire.CallbackStationEnrollmentPlan{}, errStationEnrollment
	}
	canonical, err := json.Marshal(plan)
	digest := sha256.Sum256(body)
	if err != nil || !bytes.Equal(body, canonical) || (pin != "" && hex.EncodeToString(digest[:]) != pin) {
		return voicewire.CallbackStationEnrollmentPlan{}, errStationEnrollment
	}
	return plan, nil
}
