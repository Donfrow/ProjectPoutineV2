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

const physicalConnectedEndPlanName = "connected-request.json"

func executeStationPhysicalEnd(ctx context.Context, out io.Writer, connected bool) error {
	if os.Geteuid() != physicalEndWorkerUID {
		return errors.New("physical End requires its dedicated worker identity")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	client, err := physicalEndPrivateClient()
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	credentials, err := readPhysicalEndCredentials()
	if err != nil {
		return err
	}
	spool, err := openPhysicalEndSpool()
	if err != nil {
		return err
	}
	defer spool.close()
	fmt.Fprintln(out, "STATION_PHYSICAL_END_WAITING")
	var planned voicewire.CallbackPhysicalEndScope
	var connectedPlan voicewire.CallbackPhysicalConnectedEndScope
	if connected {
		if err := awaitPhysicalEndPlan(ctx, physicalConnectedEndPlanName, &connectedPlan); err != nil {
			return err
		}
		if !connectedPlan.Valid() {
			return errors.New("physical connected End has no exact planned lease")
		}
		planned = connectedPlan.EndScope()
	} else if err := awaitPhysicalEndPlan(ctx, physicalEndPlanName, &planned); err != nil {
		return err
	}
	sample := time.Now()
	if !planned.Valid() || sample.Before(planned.RequestedAt) || !sample.Before(planned.Deadline) {
		return errors.New("physical End has no current exact planned command")
	}
	monotonicCutoff := sample.Add(planned.Deadline.Sub(sample))
	ctx, stop := context.WithDeadline(ctx, monotonicCutoff)
	defer stop()
	request := planned.ClaimRequest()
	body, err := json.Marshal(request)
	if err != nil || ctx.Err() != nil || spool.spend(physicalEndClaimMarker, body) != nil {
		return errors.New("physical End worker claim spend is unconfirmed")
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_END_CLAIM_SPENT %s %s\n", request.Attempt, request.Request)
	if ctx.Err() != nil || !time.Now().Before(planned.Deadline) {
		return errors.New("physical End window expired before the claim")
	}
	scope, promoted, err := claimPhysicalEnd(ctx, client, request, connected)
	if err != nil {
		return err
	}
	if scope != planned || (connected && (promoted == nil || *promoted != connectedPlan)) {
		return errors.New("physical End worker has no fresh acknowledged exact claim")
	}
	return executeClaimedPhysicalEnd(ctx, out, scope, promoted, credentials, spool)
}

func physicalEndPrivateClient() (*http.Client, error) {
	tlsDir, err := openStationWitnessDirectory(physicalEndTLSDir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(tlsDir)
	identity, roots, err := stationWitnessTLS(tlsDir, voicewire.CallbackPhysicalEndWorkerName)
	if err != nil {
		return nil, err
	}
	return voicewire.NewCallbackStationPrivateClient(identity, roots)
}

func claimPhysicalEnd(ctx context.Context, client *http.Client, request voicewire.CallbackPhysicalEndClaimRequest, connected bool) (
	voicewire.CallbackPhysicalEndScope, *voicewire.CallbackPhysicalConnectedEndScope, error,
) {
	var empty voicewire.CallbackPhysicalEndScope
	if connected {
		response, err := voicewire.RequestCallbackPhysicalConnectedEndClaim(ctx, client, request)
		if err != nil {
			return empty, nil, err
		}
		scope, first := response.Scope()
		if !first {
			return empty, nil, errors.New("physical connected End worker has no fresh acknowledged exact claim")
		}
		return scope.EndScope(), &scope, nil
	}
	response, err := voicewire.RequestCallbackPhysicalEndClaim(ctx, client, request)
	if err != nil {
		return empty, nil, err
	}
	scope, first := response.Scope()
	if !first {
		return empty, nil, errors.New("physical End worker has no fresh acknowledged exact claim")
	}
	return scope, nil, nil
}

func executeClaimedPhysicalEnd(ctx context.Context, out io.Writer, scope voicewire.CallbackPhysicalEndScope,
	promoted *voicewire.CallbackPhysicalConnectedEndScope, credentials stationrelay.PhysicalEndCredentials, spool *physicalEndSpool) error {
	command := stationrelay.PhysicalEndCommand{
		SwitchCore: scope.SwitchCore, Runtime: scope.Runtime, AdapterBoot: scope.AdapterBoot, Attempt: scope.Attempt,
		CapabilityDigest: scope.TokenDigest, Station: scope.Station, Recipient: scope.Recipient, BridgeGrant: scope.BridgeGrantID,
		BridgeCommitAt: scope.BridgeCommitAt, Request: scope.Request, RequestedAt: scope.RequestedAt, Deadline: scope.Deadline,
	}
	spend := func() error { return spool.spend(physicalEndSpentMarker, []byte(scope.Request)) }
	var committed time.Time
	var err error
	if promoted != nil {
		committed, err = stationrelay.ExecutePhysicalConnectedEnd(ctx, stationrelay.PhysicalConnectedEndCommand{
			PhysicalEndCommand:   command,
			ConnectedLeaseID:     promoted.ConnectedLeaseID,
			ConnectedScopeDigest: promoted.ConnectedScopeDigest,
			SetupUntil:           promoted.SetupUntil,
			ConnectedUntil:       promoted.ConnectedUntil,
		}, credentials, spend)
	} else {
		committed, err = stationrelay.ExecutePhysicalEnd(ctx, command, credentials, spend)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_END_NATIVE_COMMITTED %s %s %d\n", scope.Attempt, scope.Request, committed.UnixMicro())
	return nil
}
