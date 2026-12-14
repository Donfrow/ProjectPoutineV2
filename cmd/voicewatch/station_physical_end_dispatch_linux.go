package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const (
	physicalEndDispatchScopeName = "dispatch.json"
	physicalEndDispatchInterval  = 100 * time.Millisecond
	physicalEndDispatchTimeout   = time.Second
)

type physicalEndDispatchScope struct {
	Tenant  string `json:"tenant"`
	Runtime string `json:"runtime"`
	Address string `json:"address,omitempty"`
}

func dispatchStationPhysicalEnd(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != physicalEndWorkerUID || os.Getegid() != stationWitnessInputGroup {
		return errors.New("physical End dispatch requires its dedicated worker identity")
	}
	var scope physicalEndDispatchScope
	startup, cancel := context.WithTimeout(ctx, 45*time.Second)
	err := awaitPhysicalEndPlan(startup, physicalEndDispatchScopeName, &scope)
	cancel()
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return err
	}
	if !voicewire.IsUUID(scope.Tenant) || !voicewire.IsUUID(scope.Runtime) {
		return errors.New("physical End dispatch requires an exact tenant and runtime")
	}
	client, err := physicalEndDispatchClient(scope.Address)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	credentials, err := readPhysicalEndCredentials()
	if err != nil {
		return err
	}
	root, err := openPhysicalEndSpoolRoot()
	if err != nil {
		return err
	}
	defer unix.Close(root)
	fmt.Fprintf(out, "STATION_PHYSICAL_END_DISPATCH_READY %s %s\n", scope.Tenant, scope.Runtime)
	runPhysicalEndDispatch(ctx, out, scope, physicalEndDispatchInterval, func(ctx context.Context, input voicewire.CallbackPhysicalEndDispatchRequest) (*voicewire.CallbackPhysicalEndDispatchWork, error) {
		reply, err := voicewire.RequestCallbackPhysicalEndDispatch(ctx, client, input)
		return reply.Work, err
	}, func(ctx context.Context, work voicewire.CallbackPhysicalEndDispatchWork) {
		executePhysicalEndDispatchWork(ctx, out, root, client, credentials, work)
	})
	return nil
}

func physicalEndDispatchClient(address string) (*http.Client, error) {
	if address == "" {
		return physicalEndPrivateClient()
	}
	dir, err := openStationWitnessDirectory(physicalEndTLSDir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	identity, roots, err := stationWitnessTLS(dir, voicewire.CallbackPhysicalEndWorkerName)
	if err != nil {
		return nil, err
	}
	return voicewire.NewCallbackPhysicalEndPrivateClient(identity, roots, address)
}

func runPhysicalEndDispatch(ctx context.Context, out io.Writer, scope physicalEndDispatchScope, interval time.Duration,
	poll func(context.Context, voicewire.CallbackPhysicalEndDispatchRequest) (*voicewire.CallbackPhysicalEndDispatchWork, error),
	execute func(context.Context, voicewire.CallbackPhysicalEndDispatchWork),
) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	input := voicewire.CallbackPhysicalEndDispatchRequest{Tenant: scope.Tenant, Runtime: scope.Runtime}
	firstScanComplete := false
	for ctx.Err() == nil {
		lookup, cancel := context.WithTimeout(ctx, physicalEndDispatchTimeout)
		work, err := poll(lookup, input)
		cancel()
		if err == nil && ctx.Err() == nil {
			if work == nil {
				input.After = ""
				if !firstScanComplete {
					firstScanComplete = true
					fmt.Fprintf(out, "STATION_PHYSICAL_END_DISPATCH_FIRST_SCAN_COMPLETE %s %s\n", scope.Tenant, scope.Runtime)
				}
			} else if work.Matches(input) {
				// Advance before examining the local spool. Busy, spent, and
				// malformed attempt stores cannot block the rest of the sweep.
				input.After = work.Attempt
				execute(ctx, *work)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func executePhysicalEndDispatchWork(ctx context.Context, out io.Writer, root int, client *http.Client,
	credentials stationrelay.PhysicalEndCredentials, work voicewire.CallbackPhysicalEndDispatchWork) {
	connected := work.Phase == voicewire.CallbackPhysicalEndPhaseConnected
	request := work.ClaimRequest()
	if !request.Valid() || (!connected && work.Phase != voicewire.CallbackPhysicalEndPhaseClassic) {
		return
	}
	sample := time.Now()
	window := work.Deadline.Sub(sample)
	if ctx.Err() != nil || window <= 0 || window > 15*time.Second {
		return
	}
	ctx, cancel := context.WithDeadline(ctx, sample.Add(window))
	defer cancel()
	spool, err := openPhysicalEndDispatchSpool(root, work.Tenant, work.Attempt)
	if err != nil {
		fmt.Fprintf(out, "STATION_PHYSICAL_END_DISPATCH_LOCAL_SKIP %s %s\n", work.Attempt, work.Request)
		return
	}
	defer spool.close()
	body, err := json.Marshal(work)
	if err != nil || ctx.Err() != nil || !time.Now().Before(work.Deadline) ||
		spool.spend(physicalEndClaimMarker, body) != nil {
		return
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_END_CLAIM_SPENT %s %s\n", work.Attempt, work.Request)
	if ctx.Err() != nil || !time.Now().Before(work.Deadline) {
		return
	}
	scope, promoted, err := claimPhysicalEnd(ctx, client, request, connected)
	if err != nil || scope.ClaimRequest() != request || !scope.Deadline.Equal(work.Deadline) || (promoted != nil) != connected {
		fmt.Fprintf(out, "STATION_PHYSICAL_END_DISPATCH_CLAIM_UNCONFIRMED %s %s\n", work.Attempt, work.Request)
		return
	}
	if err := executeClaimedPhysicalEnd(ctx, out, scope, promoted, credentials, spool); err != nil {
		fmt.Fprintf(out, "STATION_PHYSICAL_END_DISPATCH_NATIVE_UNCONFIRMED %s %s\n", work.Attempt, work.Request)
	}
}
