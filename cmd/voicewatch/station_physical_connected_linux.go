package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

const (
	physicalConnectedBrokerUID = 65545
	physicalConnectedPlanDir   = "/station-physical-connected-plan/input"
	physicalConnectedTLSDir    = "/station-physical-connected-tls/input"
	physicalConnectedNativeDir = "/station-physical-connected-native/input"
	physicalConnectedSignerDir = "/station-physical-connected-attestation/input"
)

type physicalConnectedPlan struct {
	Tenant               string    `json:"tenant"`
	Attempt              string    `json:"attempt"`
	Runtime              string    `json:"runtime"`
	Request              string    `json:"request"`
	SwitchCore           string    `json:"switchCore"`
	AdapterBoot          string    `json:"adapterBoot"`
	CapabilityDigest     string    `json:"capabilityDigest"`
	Station              string    `json:"station"`
	Recipient            string    `json:"recipient"`
	BridgeGrant          string    `json:"bridgeGrant"`
	BridgeCommit         time.Time `json:"bridgeCommit"`
	SetupUntil           time.Time `json:"setupUntil"`
	HardDeadline         time.Time `json:"hardDeadline"`
	AttestationPublicKey string    `json:"attestationPublicKey"`
}

type physicalConnectedSpend struct {
	LeaseID     string `json:"leaseId"`
	ScopeDigest string `json:"scopeDigest"`
}

func (plan physicalConnectedPlan) request() voicewire.CallbackPhysicalConnectedClaimRequest {
	return voicewire.CallbackPhysicalConnectedClaimRequest{Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime, Request: plan.Request}
}

func (plan physicalConnectedPlan) valid() bool {
	if !plan.request().Valid() || !terminalCustodyClock(plan.BridgeCommit) || !terminalCustodyClock(plan.SetupUntil) ||
		!terminalCustodyClock(plan.HardDeadline) || !plan.BridgeCommit.Before(plan.SetupUntil) || !plan.SetupUntil.Before(plan.HardDeadline) ||
		plan.SetupUntil.Sub(plan.BridgeCommit) > 5*time.Second ||
		plan.Station == plan.Recipient || plan.Station == plan.Attempt || plan.Recipient == plan.Attempt {
		return false
	}
	for _, value := range []string{plan.SwitchCore, plan.AdapterBoot, plan.BridgeGrant, plan.Station, plan.Recipient} {
		if !voicewire.IsUUID(value) || value == "00000000-0000-0000-0000-000000000000" {
			return false
		}
	}
	_, capErr := physicalConnectedHex(plan.CapabilityDigest, 32)
	_, pinErr := physicalConnectedHex(plan.AttestationPublicKey, ed25519.PublicKeySize)
	return capErr == nil && pinErr == nil
}

func (plan physicalConnectedPlan) command(reply voicewire.CallbackPhysicalConnectedClaimResponse) (stationrelay.PhysicalConnectedCommand, bool) {
	if reply.Outcome != "stored" || !reply.ValidFor(plan.request()) || reply.SwitchCore != plan.SwitchCore || reply.AdapterBoot != plan.AdapterBoot ||
		reply.CapabilityDigest != plan.CapabilityDigest || reply.Station != plan.Station || reply.Recipient != plan.Recipient ||
		reply.BridgeGrant != plan.BridgeGrant || !reply.BridgeCommit.Equal(plan.BridgeCommit) || !reply.SetupUntil.Equal(plan.SetupUntil) ||
		reply.ConnectedUntil.After(plan.HardDeadline) {
		return stationrelay.PhysicalConnectedCommand{}, false
	}
	return stationrelay.PhysicalConnectedCommand{SwitchCore: reply.SwitchCore, Runtime: reply.Runtime, AdapterBoot: reply.AdapterBoot,
		Attempt: reply.Attempt, CapabilityDigest: reply.CapabilityDigest, Station: reply.Station, Recipient: reply.Recipient,
		BridgeGrant: reply.BridgeGrant, LeaseID: reply.LeaseID, ScopeDigest: reply.ScopeDigest, BridgeCommit: *reply.BridgeCommit,
		SetupUntil: *reply.SetupUntil, ConnectedUntil: *reply.ConnectedUntil}, true
}

func executeStationPhysicalConnected(ctx context.Context, out io.Writer) error {
	return runStationPhysicalConnected(ctx, out, stationrelay.ExecutePhysicalConnected)
}

type physicalConnectedExecutor func(context.Context, stationrelay.PhysicalConnectedCommand, string, [32]byte, func() error) error

func runStationPhysicalConnected(ctx context.Context, out io.Writer, execute physicalConnectedExecutor) error {
	if os.Geteuid() != physicalConnectedBrokerUID {
		return errors.New("physical connected media requires its dedicated broker identity")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	client, err := physicalConnectedClient()
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	password, key, private, err := physicalConnectedCredentials()
	if err != nil {
		return err
	}
	defer clear(private)
	spool, err := openPhysicalConnectedSpool(true)
	if err != nil {
		return err
	}
	defer spool.close()
	if !spool.fresh() {
		return errors.New("physical connected media broker is already spent")
	}
	fmt.Fprintln(out, "STATION_PHYSICAL_CONNECTED_WAITING")
	plan, err := awaitPhysicalConnectedPlan(ctx, true)
	if err != nil {
		return err
	}
	if hex.EncodeToString(private.Public().(ed25519.PublicKey)) != plan.AttestationPublicKey {
		return errors.New("physical connected media signing identity does not match the scoped public pin")
	}
	sampled := time.Now()
	if !plan.within(ctx, sampled) {
		return errors.New("physical connected media setup cutoff has elapsed")
	}
	ctx, stop := context.WithDeadline(ctx, sampled.Add(plan.SetupUntil.Sub(sampled)))
	defer stop()
	request := plan.request()
	if err := spool.save(physicalConnectedClaimStarted, request); err != nil || !plan.within(ctx, time.Now()) {
		return errors.New("physical connected media claim spend is unconfirmed")
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_CONNECTED_CLAIM_SPENT %s %s\n", plan.Attempt, plan.Request)
	reply, err := voicewire.RequestCallbackPhysicalConnectedClaim(ctx, client, request)
	command, fresh := plan.command(reply)
	if err != nil || !fresh || !plan.within(ctx, time.Now()) {
		return errors.New("physical connected media has no fresh acknowledged claim")
	}
	spent := physicalConnectedSpend{LeaseID: command.LeaseID, ScopeDigest: command.ScopeDigest}
	if err := execute(ctx, command, password, key, func() error {
		return spool.save(physicalConnectedNativeSpent, spent)
	}); err != nil {
		return err
	}
	now := time.Now()
	if !plan.within(ctx, now) {
		return errors.New("physical connected media native acknowledgment exceeded setup cutoff")
	}
	confirmation := voicewire.CallbackPhysicalConnectedConfirmation{Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime,
		Request: plan.Request, LeaseID: command.LeaseID, ScopeDigest: command.ScopeDigest, AcknowledgedAt: now.UTC().Truncate(time.Microsecond)}
	if err := confirmation.Sign(private); err != nil {
		return err
	}
	if err := spool.save(physicalConnectedConfirmation, confirmation); err != nil {
		return errors.New("physical connected media native acknowledgment was not durably saved")
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_CONNECTED_NATIVE_ACKNOWLEDGED %s %s\n", plan.Attempt, command.LeaseID)
	return submitPhysicalConnected(ctx, plan, client, spool, confirmation, false, out)
}

func replayStationPhysicalConnectedConfirmation(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != physicalConnectedBrokerUID {
		return errors.New("physical connected media requires its dedicated broker identity")
	}
	plan, err := awaitPhysicalConnectedPlan(ctx, false)
	if err != nil {
		return err
	}
	spool, err := openPhysicalConnectedSpool(false)
	if err != nil {
		return err
	}
	defer spool.close()
	confirmation, err := spool.replay(plan)
	if err != nil {
		return err
	}
	sampled := time.Now()
	if !plan.within(ctx, sampled) {
		return errors.New("physical connected media setup cutoff has elapsed")
	}
	ctx, stop := context.WithDeadline(ctx, sampled.Add(plan.SetupUntil.Sub(sampled)))
	defer stop()
	client, err := physicalConnectedClient()
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	return submitPhysicalConnected(ctx, plan, client, spool, confirmation, true, out)
}

func submitPhysicalConnected(ctx context.Context, plan physicalConnectedPlan, client *http.Client, spool *physicalConnectedSpool,
	confirmation voicewire.CallbackPhysicalConnectedConfirmation, replay bool, out io.Writer) error {
	marker := physicalConnectedConfirmStarted
	if replay {
		marker = physicalConnectedConfirmReplay
	}
	if err := spool.save(marker, confirmation.Digest()); err != nil || !plan.within(ctx, time.Now()) {
		return errors.New("physical connected media confirmation spend is unconfirmed")
	}
	ack, err := voicewire.SubmitCallbackPhysicalConnectedConfirmation(ctx, client, confirmation)
	now := time.Now()
	if err != nil || (!replay && ack.Outcome != "stored") || !plan.within(ctx, now) || !ack.RecordedAt.Before(plan.SetupUntil) {
		return errors.New("physical connected media confirmation received no exact current acknowledgment")
	}
	if err := spool.save(physicalConnectedConfirmAck, ack); err != nil {
		return errors.New("physical connected media confirmation acknowledgment was not durably saved")
	}
	_, err = fmt.Fprintf(out, "STATION_PHYSICAL_CONNECTED_CONFIRMED %s %s %s\n", plan.Attempt, confirmation.LeaseID, ack.Outcome)
	return err
}

func (plan physicalConnectedPlan) within(ctx context.Context, now time.Time) bool {
	return ctx.Err() == nil && !now.Before(plan.BridgeCommit) && now.Before(plan.SetupUntil)
}

func awaitPhysicalConnectedPlan(ctx context.Context, wait bool) (physicalConnectedPlan, error) {
	var plan physicalConnectedPlan
	dir, err := openStationWitnessDirectory(physicalConnectedPlanDir)
	if err != nil {
		return plan, err
	}
	defer unix.Close(dir)
	const name = "request.json"
	if wait {
		tick := time.NewTicker(5 * time.Millisecond)
		defer tick.Stop()
		for terminalCustodyNameAbsent(dir, name) {
			select {
			case <-ctx.Done():
				return plan, errors.New("physical connected media never received its exact plan")
			case <-tick.C:
			}
		}
	}
	if ctx.Err() != nil || !readStationWitnessCanonical(dir, name, &plan) || !plan.valid() {
		return plan, errors.New("physical connected media received an invalid scoped plan")
	}
	return plan, nil
}

func physicalConnectedClient() (*http.Client, error) {
	dir, err := openStationWitnessDirectory(physicalConnectedTLSDir)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	identity, roots, err := stationWitnessTLS(dir, voicewire.CallbackPhysicalConnectedBrokerName)
	if err != nil {
		return nil, err
	}
	return voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackPhysicalConnectedBrokerName)
}

func physicalConnectedCredentials() (string, [32]byte, ed25519.PrivateKey, error) {
	var key [32]byte
	dir, err := openStationWitnessDirectory(physicalConnectedNativeDir)
	if err != nil {
		return "", key, nil, err
	}
	defer unix.Close(dir)
	keyBytes, err := readStationWitnessInput(dir, "connected-key", 64)
	password, passwordErr := readStationWitnessInput(dir, "esl-password", 64)
	if err != nil || passwordErr != nil {
		return "", key, nil, errors.New("physical connected native credentials are unavailable")
	}
	decodedKey, err := physicalConnectedHex(string(keyBytes), len(key))
	if err != nil {
		return "", key, nil, err
	}
	defer clear(decodedKey)
	decodedPassword, err := physicalConnectedHex(string(password), 32)
	if err != nil {
		return "", key, nil, err
	}
	defer clear(decodedPassword)
	signerDir, err := openStationWitnessDirectory(physicalConnectedSignerDir)
	if err != nil {
		return "", key, nil, err
	}
	defer unix.Close(signerDir)
	seedText, err := readStationWitnessInput(signerDir, "seed", 64)
	if err != nil {
		return "", key, nil, errors.New("physical connected attestation seed is unavailable")
	}
	seed, err := physicalConnectedHex(string(seedText), ed25519.SeedSize)
	if err != nil {
		return "", key, nil, err
	}
	defer clear(seed)
	if bytes.Equal(seed, decodedKey) || bytes.Equal(seed, decodedPassword) || bytes.Equal(decodedKey, decodedPassword) {
		return "", key, nil, errors.New("physical connected media requires distinct credentials")
	}
	copy(key[:], decodedKey)
	return string(password), key, ed25519.NewKeyFromSeed(seed), nil
}

func physicalConnectedHex(value string, size int) ([]byte, error) {
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != size || value == strings.Repeat("0", 2*size) || hex.EncodeToString(decoded) != value {
		return nil, errors.New("invalid physical connected media hexadecimal value")
	}
	return decoded, nil
}
