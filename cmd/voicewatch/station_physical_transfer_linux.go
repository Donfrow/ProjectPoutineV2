package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

type physicalCustodyTransferProvision struct {
	scope voicewire.CallbackPhysicalTransferScope
	ready voicewire.CallbackPhysicalTransferReadiness
}

func (p physicalCustodyTransferProvision) matches(plan terminalCustodyPlan, digest string, pins terminalCustodyPhysicalPins) bool {
	return p.scope.Valid() && p.ready.Valid() && p.ready.ReadinessNonce == p.scope.ReadinessNonce && p.scope.PlanDigest == digest &&
		p.scope.Tenant == plan.Tenant && p.scope.Attempt == plan.Attempt && p.scope.Runtime == plan.Runtime && p.scope.Recipient == plan.Recipient &&
		p.scope.Challenge == pins.Challenge && p.scope.Deadline.Equal(plan.Deadline)
}

func relayStationTerminalCustodyTransfer(ctx context.Context, scope stationrelay.Scope, password string, out io.Writer) error {
	dir, err := openStationWitnessDirectory("/station-custody-transfer-secret")
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var provision physicalCustodyTransferProvision
	if !readStationCanonicalScope(dir, &provision.scope) || !readStationWitnessCanonical(dir, "ready.json", &provision.ready) {
		return errors.New("invalid physical custody transfer relay provision")
	}
	return relayStationTerminalCustodyParkMode(ctx, scope, password, out, true, &provision)
}

func requestStationPhysicalCustodyTransfer(ctx context.Context, out io.Writer) error {
	return requestPhysicalCustodyTransfer(ctx, out, false)
}

func requestStationPhysicalRecipientTransfer(ctx context.Context, out io.Writer) error {
	return requestPhysicalCustodyTransfer(ctx, out, true)
}

func requestPhysicalCustodyTransfer(ctx context.Context, out io.Writer, admission bool) error {
	if os.Geteuid() != 65537 {
		return errors.New("physical custody transfer requires its dedicated Unix identity")
	}
	gate, err := configuredPhysicalTransferRegistrationGate(admission, out)
	if err != nil {
		return err
	}
	if gate != nil {
		defer gate.close()
	}
	dir, err := openStationWitnessDirectory("/station-custody-transfer")
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	var scope voicewire.CallbackPhysicalTransferScope
	if !readStationCanonicalScope(dir, &scope) || !scope.Valid() {
		return errors.New("invalid physical custody transfer request scope")
	}
	identity, roots, err := stationWitnessTLS(dir, voicewire.CallbackPhysicalCustodyTransferName)
	if err != nil {
		return err
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackPhysicalCustodyTransferName)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	submit := func(ctx context.Context, frame stationrelay.PhysicalTransferReadiness) (voicewire.CallbackPhysicalTransferResponse, error) {
		reply, err := submitPhysicalCustodyTransfer(ctx, client, scope, frame)
		if err != nil || gate == nil {
			return reply, err
		}
		if err := gate.acknowledge(ctx, reply); err != nil || !physicalTransferRegistrationOpen(ctx, *reply.ExecuteUntil) {
			return voicewire.CallbackPhysicalTransferResponse{}, errPhysicalTransferRegistration
		}
		return reply, nil
	}
	var reply voicewire.CallbackPhysicalTransferResponse
	if admission {
		reply, err = stationrelay.ReadPhysicalTransferReadinessForGrant(ctx, scope, submit)
		if err != nil {
			return errors.New("physical custody transfer did not receive its first committed grant")
		}
	} else {
		frame, readErr := stationrelay.ReadPhysicalTransferReadiness(ctx, scope)
		if readErr != nil {
			return readErr
		}
		reply, err = submit(ctx, frame)
	}
	if err != nil {
		return err
	}
	if gate != nil {
		return nil
	}
	return json.NewEncoder(out).Encode(reply)
}

func submitPhysicalCustodyTransfer(ctx context.Context, client *http.Client, scope voicewire.CallbackPhysicalTransferScope,
	frame stationrelay.PhysicalTransferReadiness) (voicewire.CallbackPhysicalTransferResponse, error) {
	a := frame.Attestation
	input := frame.Request(scope)
	now := time.Now()
	ctx, cancel := context.WithDeadline(ctx, now.Add(frame.ExpiresAt.Sub(now)))
	defer cancel()
	reply, err := voicewire.RequestPhysicalCallbackCustodyTransfer(ctx, client, input)
	if err != nil || reply.Outcome != "stored" || reply.SwitchCore != a.SwitchCore || reply.AdapterBoot != a.AdapterBoot ||
		reply.Station != a.Station || reply.Recipient != a.Recipient || !reply.OriginalDeadline.Equal(scope.Deadline) ||
		reply.ExecuteUntil.After(frame.ExpiresAt) || ctx.Err() != nil || !time.Now().Before(*reply.ExecuteUntil) {
		return voicewire.CallbackPhysicalTransferResponse{}, errors.New("physical custody transfer did not receive its first committed grant")
	}
	return reply, nil
}
