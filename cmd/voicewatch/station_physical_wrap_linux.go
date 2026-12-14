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
	stationPhysicalWrapUID      = 65548
	stationPhysicalWrapPlanPath = "/station-wrap-plan"
	stationPhysicalWrapTLSPath  = "/station-wrap-tls"
	stationPhysicalWrapPlanName = "plan.json"
	stationPhysicalWrapStartup  = 5 * time.Second
)

var errStationPhysicalWrap = errors.New("physical callback Wrap-up projection failed")

func runStationPhysicalWrap(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != stationPhysicalWrapUID || os.Getegid() != stationWitnessInputGroup || ctx.Err() != nil {
		return errStationPhysicalWrap
	}
	startup, cancelStartup := context.WithTimeout(ctx, stationPhysicalWrapStartup)
	defer cancelStartup()
	dir, err := openStationWitnessDirectory(stationPhysicalWrapPlanPath)
	if err != nil {
		return errStationPhysicalWrap
	}
	plan, err := readStationPhysicalWrapPlan(dir, time.Now())
	unix.Close(dir)
	if err != nil || startup.Err() != nil {
		return errStationPhysicalWrap
	}

	tlsDir, err := openStationWitnessDirectory(stationPhysicalWrapTLSPath)
	if err != nil {
		return errStationPhysicalWrap
	}
	identity, roots, err := stationWitnessTLS(tlsDir, voicewire.CallbackPhysicalWrapName)
	unix.Close(tlsDir)
	if err != nil || startup.Err() != nil || !plan.Valid(time.Now()) {
		return errStationPhysicalWrap
	}
	client, err := voicewire.NewCallbackPhysicalWrapClient(identity, roots, plan)
	if err != nil {
		return errStationPhysicalWrap
	}
	defer client.CloseIdleConnections()
	if startup.Err() != nil {
		return errStationPhysicalWrap
	}
	cancelStartup()
	bounded, cancel := context.WithDeadline(ctx, plan.Deadline)
	defer cancel()
	outcome, err := voicewire.ProjectCallbackPhysicalWrap(bounded, client, plan)
	if err != nil || bounded.Err() != nil || (outcome != "stored" && outcome != "replayed") {
		return errStationPhysicalWrap
	}
	if _, err := fmt.Fprintln(out, outcome); err != nil {
		return errStationPhysicalWrap
	}
	return nil
}

func readStationPhysicalWrapPlan(dir int, now time.Time) (voicewire.CallbackPhysicalWrapPlan, error) {
	var plan voicewire.CallbackPhysicalWrapPlan
	if !readStationWitnessCanonical(dir, stationPhysicalWrapPlanName, &plan) || !plan.Valid(now) {
		return voicewire.CallbackPhysicalWrapPlan{}, errStationPhysicalWrap
	}
	return plan, nil
}
