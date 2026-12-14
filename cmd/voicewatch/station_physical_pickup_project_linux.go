package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

const (
	stationPhysicalPickupProjectUID      = 65549
	stationPhysicalPickupProjectPlanPath = "/station-pickup-project-plan"
	stationPhysicalPickupProjectTLSPath  = "/station-pickup-project-tls"
)

var errStationPhysicalPickupProject = errors.New("physical callback pickup projection failed")

func runStationPhysicalPickupProject(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != stationPhysicalPickupProjectUID || os.Getegid() != stationWitnessInputGroup || ctx.Err() != nil {
		return errStationPhysicalPickupProject
	}
	planDir, err := openStationWitnessDirectory(stationPhysicalPickupProjectPlanPath)
	if err != nil {
		return errStationPhysicalPickupProject
	}
	plan, err := readStationPhysicalPickupProjectPlan(planDir, time.Now())
	unix.Close(planDir)
	if err != nil {
		return errStationPhysicalPickupProject
	}
	tlsDir, err := openStationWitnessDirectory(stationPhysicalPickupProjectTLSPath)
	if err != nil {
		return errStationPhysicalPickupProject
	}
	identity, roots, err := stationWitnessTLS(tlsDir, voicewire.CallbackPhysicalPickupProjectName)
	unix.Close(tlsDir)
	if err != nil {
		return errStationPhysicalPickupProject
	}
	projector, err := voicewire.NewCallbackPhysicalPickupProjectClient(identity, roots, plan)
	if err != nil {
		return errStationPhysicalPickupProject
	}
	outcome, err := projector.Project(ctx)
	if err != nil {
		return errStationPhysicalPickupProject
	}
	_, err = fmt.Fprintln(out, outcome)
	return err
}

func readStationPhysicalPickupProjectPlan(dir int, now time.Time) (voicewire.CallbackPhysicalPickupProjectPlan, error) {
	var plan voicewire.CallbackPhysicalPickupProjectPlan
	if !readStationWitnessCanonical(dir, "plan.json", &plan) || !plan.Valid(now) {
		return voicewire.CallbackPhysicalPickupProjectPlan{}, errStationPhysicalPickupProject
	}
	return plan, nil
}
