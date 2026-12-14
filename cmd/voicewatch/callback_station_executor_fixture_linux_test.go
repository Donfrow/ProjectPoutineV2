//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	stationExecutorFixtureDirectory = "/station-executor"
	stationSIPPlanDirectory         = "/station-sip-plan"
	stationSIPControlDirectory      = "/station-handoff/control"
	stationSIPActorUID              = 65534
)

type stationExecutorFixtureProvision struct {
	Nonce                string    `json:"nonce"`
	Tenant               string    `json:"tenant"`
	Attempt              string    `json:"attempt"`
	Runtime              string    `json:"runtime"`
	Request              string    `json:"request"`
	Binding              string    `json:"binding"`
	Queue                string    `json:"queue"`
	SwitchCore           string    `json:"switchCore"`
	AdapterBoot          string    `json:"adapterBoot"`
	ObservationID        string    `json:"observationId"`
	TokenDigest          string    `json:"tokenDigest"`
	Deadline             time.Time `json:"deadline"`
	BrowserLinked        bool      `json:"browserLinked,omitempty"`
	WindowedRecipient    bool      `json:"windowedRecipient,omitempty"`
	RecipientParkReceipt bool      `json:"recipientParkReceipt,omitempty"`
	PhysicalBridgeMode   string    `json:"physicalBridgeMode,omitempty"`
}

func observeStationExecutorFixture(t *testing.T, ctx context.Context, mode string) {
	t.Helper()
	// The coordinator owns only its independent event subscriptions and signed
	// status reads. The isolated SIP actor owns the SIP and RTP sockets.
	station := openStationControl(t, ctx)
	watch := &qaCallbackTrial{t: t, ctx: ctx, password: station.password,
		events: qaCallbackNativeEvents(t, ctx, station.password)}
	nonce := qaCallbackUUID(t)
	permit := newStationPermitWitness(t, qaCallbackUUID(t))
	browser := mode == "browser-delivery" || mode == "browser-stale-ready"
	recipientMode := os.Getenv("V2_CALLBACK_PHYSICAL_RECIPIENT_QA")
	if recipientMode != "" && mode != "browser-delivery" {
		t.Fatal("physical recipient fixture requires signed-in browser delivery")
	}
	naturalHangup := os.Getenv("V2_CALLBACK_NATURAL_RECIPIENT_HANGUP_QA") == "1"
	if naturalHangup && (recipientMode != "live" || os.Getenv(physicalBridgeNativeModeEnv) != "live") {
		t.Fatal("natural recipient hangup requires a live physical recipient and bridge")
	}
	var adapterLoss *stationAdapterLossObservation
	var generationRetirement *stationGenerationRetirementObservation
	var connectedEnd *stationConnectedEndObservation
	retireBeforeEnd := os.Getenv(stationConnectedEndRetireFirst) == "1"
	if retireBeforeEnd && os.Getenv(stationConnectedEndEnv) != "1" {
		t.Fatal("retirement followed by an End denial requires the dedicated connected End fixture")
	}
	var verifyConnectedTeardown func(*testing.T, string, qaCallbackNative, qaCallbackNative)
	if os.Getenv(stationAdapterLossEnv) == "1" {
		if mode != "browser-delivery" || naturalHangup || recipientMode != "live" || os.Getenv(physicalBridgeNativeModeEnv) != "live" {
			t.Fatal("adapter process loss requires the original browser and an independently observed live recipient")
		}
		adapterLoss = &stationAdapterLossObservation{}
		verifyConnectedTeardown = adapterLoss.verifyTerminals
	}
	if os.Getenv(stationGenerationRetirementEnv) == "1" {
		if mode != "browser-delivery" || naturalHangup || adapterLoss != nil || recipientMode != "live" || os.Getenv(physicalBridgeNativeModeEnv) != "live" {
			t.Fatal("generation retirement requires the original browser and a separately observed live recipient")
		}
		generationRetirement = &stationGenerationRetirementObservation{}
		verifyConnectedTeardown = generationRetirement.verifyTerminals
		if os.Getenv("V2_CALLBACK_PHYSICAL_CONNECTED_END_AUTHORITY_QA") == "1" {
			verifyConnectedTeardown = generationRetirement.verifyConnectedEndRetirement
		}
	}
	if os.Getenv(stationConnectedEndEnv) == "1" {
		if !browser || recipientMode != "live" || os.Getenv(physicalBridgeNativeModeEnv) != "live" || naturalHangup || verifyConnectedTeardown != nil {
			t.Fatal("connected End requires the sole native effect on the original browser and live recipient pair")
		}
		if retireBeforeEnd {
			generationRetirement = &stationGenerationRetirementObservation{}
			verifyConnectedTeardown = generationRetirement.verifyConnectedEndRetirement
		} else {
			connectedEnd = &stationConnectedEndObservation{}
			verifyConnectedTeardown = connectedEnd.verifyTerminals
		}
	}
	recipient := openPhysicalRecipientTrial(t, watch, recipientMode, nonce)
	setup, err := stageStationExecutorFixture(ctx, station, permit, nonce, browser)
	if err != nil {
		t.Fatal(err)
	}
	permit.attempt, permit.cutoff = setup.Attempt, *setup.Deadline
	fmt.Printf("STATION_EXECUTOR_PROVISIONED %s\n", nonce)
	if recipient != nil {
		recipient.prepare(station, permit, setup)
	}
	if mode == "executor-stale-ready" || mode == "browser-stale-ready" {
		waitStationRelayFixtureBarrier(t, ctx, stationRelayRejectedBarrier, nonce, 16*time.Second)
		qaWait(t, ctx, 125*time.Millisecond)
		assertStationRelayNativeEvents(t, watch, station.boot, "")
		if station.api(t, "global_getvar core_uuid") != station.boot || station.api(t, "show channels count") != "0 total." ||
			station.control(t, "status", station.boot, permit, "-") != "-ERR station-identity" {
			t.Fatal("stale readiness did not leave the original switch empty and the exact permit absent")
		}
		fmt.Printf("STATION_RELAY_NO_DISPATCH %s\n", nonce)
		return
	}

	park := awaitStationExecutorPark(t, watch, station.boot, permit.cutoff)
	status := station.awaitState(t, permit, "committed", time.Second)
	if status.channel != park.leg || status.commit.IsZero() {
		t.Fatal("SIP actor Park did not identify the exact committed permit")
	}
	station.requirePositiveEvents(t, permit, status)
	scope, err := readStationExecutorRelayFixtureScope(station, permit, setup)
	if err != nil {
		t.Fatal(err)
	}
	var hangup func()
	if browser {
		hangup = func() {
			if recipient != nil {
				watch.agentPark = park
				recipient.qualify(station, permit, status)
			}
			if adapterLoss != nil {
				adapterLoss.authorize(t, station, permit, nonce, status.channel, recipient.stage.Scope.Recipient)
				return
			}
			if generationRetirement != nil {
				generationRetirement.retire(t, station, permit, nonce, status.channel, recipient.stage.Scope.Recipient)
				return
			}
			if connectedEnd != nil {
				connectedEnd.observe(t, station, permit, nonce, status.channel, recipient.stage.Scope.Recipient)
				return
			}
			waitStationRelayFixtureBarrier(t, ctx, stationRelayHangupBarrier, nonce, 8*time.Second)
			if naturalHangup {
				// The SIP reader initiated BYE. Observe both original terminals without intervening.
				return
			}
			if recipient != nil {
				recipient.terminate()
			}
			if station.api(t, "global_getvar core_uuid") != station.boot {
				t.Fatal("switch changed boot before terminating the original protected Agent")
			}
			if recipient != nil && recipient.bridgeMode != "" && station.api(t, "uuid_exists "+status.channel) == "false" {
				// The native denial or coupled teardown may already have
				// ended A. The continuous observer still requires its exact
				// terminal and the signed historical station state.
				return
			}
			if station.api(t, "uuid_kill "+status.channel+" NORMAL_CLEARING") != "+OK" &&
				(recipient == nil || recipient.bridgeMode == "" || station.api(t, "uuid_exists "+status.channel) != "false") {
				t.Fatal("switch did not terminate the exact protected Agent leg")
			}
		}
	}
	if recipient != nil && recipient.mode == "live" {
		observeStationRelayFacts(t, station, watch, permit, scope.IssuedAt, status, nonce, true, hangup, verifyConnectedTeardown, recipient.stage.Scope.Recipient)
		return
	}
	observeStationRelayFacts(t, station, watch, permit, scope.IssuedAt, status, nonce, true, hangup, nil)
}

func awaitStationExecutorPark(t *testing.T, watch *qaCallbackTrial, boot string, cutoff time.Time) qaCallbackNative {
	t.Helper()
	ctx, cancel := context.WithDeadline(watch.ctx, cutoff)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("executor SIP actor did not Park before its original cutoff")
		case event, ok := <-watch.events:
			if !ok || event.core != boot || event.kind == "CHANNEL_BRIDGE" {
				t.Fatal("executor SIP actor event stream closed, changed boot or observed a bridge before Park")
			}
			watch.seen = append(watch.seen, event)
			if event.kind == "CHANNEL_PARK" && event.context == "voice-callback-station" && event.direction == "inbound" && ctx.Err() == nil {
				return event
			}
		}
	}
}

func stageStationExecutorFixture(ctx context.Context, station *stationQualification, permit stationPermitWitness, nonce string,
	browserAttempt bool) (stationPairOwnerRecord, error) {
	control, err := openStationPairFixtureDirectory()
	if err != nil {
		return stationPairOwnerRecord{}, err
	}
	defer unix.Close(control)
	setup, err := awaitStationPairSetup(ctx, control, station, permit, nonce, browserAttempt)
	if err != nil {
		return stationPairOwnerRecord{}, err
	}
	now := time.Now()
	if !voicewire.IsUUID(setup.Binding) || !voicewire.IsUUID(setup.Queue) || setup.Deadline == nil ||
		!stationPairExactUTC(*setup.Deadline) || !setup.Deadline.After(now) || setup.Deadline.Sub(now) > 30*time.Second {
		return stationPairOwnerRecord{}, errors.New("executor fixture setup lacks its original live routing reservation")
	}
	permit.attempt = setup.Attempt
	var bridgeArmMode string
	switch os.Getenv(physicalBridgeNativeModeEnv) {
	case "":
	case "live", "loss":
		bridgeArmMode = "live"
	case "hold", "revoke":
		bridgeArmMode = "hold"
	default:
		return stationPairOwnerRecord{}, errors.New("unknown physical bridge qualification mode")
	}
	provision := stationExecutorFixtureProvision{Nonce: nonce, Tenant: setup.Tenant, Attempt: permit.attempt, Runtime: station.runtime,
		Request: setup.Request, Binding: setup.Binding, Queue: setup.Queue, SwitchCore: station.boot, AdapterBoot: permit.generation,
		ObservationID: setup.ObservationID, TokenDigest: permit.digest, Deadline: *setup.Deadline, BrowserLinked: browserAttempt,
		WindowedRecipient:    browserAttempt && os.Getenv("V2_CALLBACK_PHYSICAL_RECIPIENT_QA") != "",
		RecipientParkReceipt: browserAttempt && os.Getenv("V2_CALLBACK_PHYSICAL_RECIPIENT_PARK_QA") != "",
		PhysicalBridgeMode:   bridgeArmMode}
	data, err := json.Marshal(provision)
	if err != nil || len(data) > 1536 {
		return stationPairOwnerRecord{}, errors.New("could not encode the exact executor fixture provision")
	}
	if err := writeStationExecutorFixtureFiles(data, station, permit); err != nil {
		return stationPairOwnerRecord{}, err
	}
	if browserAttempt {
		return setup, nil
	}
	plan := stationrelay.HandoffScope{Nonce: nonce, Attempt: permit.attempt, Generation: permit.generation,
		TokenDigest: permit.digest, Deadline: *setup.Deadline}
	planData, err := json.Marshal(plan)
	if err != nil || len(planData) > 1024 {
		return stationPairOwnerRecord{}, errors.New("could not encode the exact SIP actor plan")
	}
	dir, err := openStationExecutorFixtureDir(stationSIPPlanDirectory, 0o750, 0o2750)
	if err != nil {
		return stationPairOwnerRecord{}, err
	}
	defer unix.Close(dir)
	if err := stageStationExecutorFixtureFile(dir, stationSIPPlanDirectory, "expected.json", planData, 0o640); err != nil {
		return stationPairOwnerRecord{}, err
	}
	return setup, syncObservationDirectory(stationSIPPlanDirectory)
}

func writeStationExecutorFixtureFiles(provision []byte, station *stationQualification, permit stationPermitWitness) error {
	dir, err := openStationExecutorFixtureDir(stationExecutorFixtureDirectory, 0o700)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	for _, file := range []struct {
		name string
		body []byte
	}{
		{"capability", []byte(permit.raw)},
		{"signing-key", []byte(hex.EncodeToString(station.key))},
		{"esl-password", []byte(station.password)},
		{"provision.json", provision},
	} {
		if err := stageStationExecutorFixtureFile(dir, stationExecutorFixtureDirectory, file.name, file.body, 0o400); err != nil {
			return err
		}
	}
	return syncObservationDirectory(stationExecutorFixtureDirectory)
}

func openStationExecutorFixtureDir(path string, modes ...uint32) (int, error) {
	dir, err := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, errors.New("private station executor fixture directory is unavailable")
	}
	var stat unix.Stat_t
	if err := unix.Fstat(dir, &stat); err == nil && stat.Uid == stationRelayFixtureUID && stat.Gid == stationRelayFixtureUID {
		for _, mode := range modes {
			if stat.Mode&0o7777 == mode {
				return dir, nil
			}
		}
	}
	_ = unix.Close(dir)
	return -1, errors.New("station executor fixture directory has an unexpected identity or mode")
}

func stageStationExecutorFixtureFile(dir int, path, name string, body []byte, mode os.FileMode) error {
	stage, err := os.CreateTemp(path, ".fixture-")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	if err := stage.Chown(-1, stationRelayFixtureUID); err != nil {
		return err
	}
	if err := stage.Chmod(mode); err != nil {
		return err
	}
	if n, err := stage.Write(body); err != nil || n != len(body) {
		return errors.New("station executor fixture write did not complete")
	}
	if err := stage.Sync(); err != nil {
		return err
	}
	if err := stage.Close(); err != nil {
		return err
	}
	return unix.Renameat2(dir, filepath.Base(stage.Name()), dir, name, unix.RENAME_NOREPLACE)
}

func readStationExecutorRelayFixtureScope(station *stationQualification, permit stationPermitWitness, setup stationPairOwnerRecord) (stationrelay.Scope, error) {
	dir, err := openStationExecutorFixtureDir(stationRelayFixtureInput, 0o700)
	if err != nil {
		return stationrelay.Scope{}, err
	}
	defer unix.Close(dir)
	var scope stationrelay.Scope
	data, err := readStationRelayInput(dir, "scope.json", 1536)
	command := station.controlCommand("status", station.boot, permit, "-")
	_, mac, signed := strings.Cut(command, " 0 - ")
	if err != nil || !wirejson.Decode(data, &scope) || !scope.Valid() || !signed || scope.StatusMAC != mac ||
		scope.Tenant != setup.Tenant || scope.Runtime != setup.Runtime || scope.Attempt != setup.Attempt || scope.Core != setup.SwitchCore ||
		scope.Generation != setup.AdapterBoot || scope.Digest != setup.TokenDigest || !scope.Deadline.Equal(permit.cutoff) ||
		!stationPairExactUTC(scope.IssuedAt) || scope.IssuedAt.After(time.Now()) {
		return stationrelay.Scope{}, errors.New("executor relay readiness scope does not match the original station permit")
	}
	return scope, nil
}

func TestNativeCallbackStationSIPActor(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_RELAY_MODE") != "executor-delivery" {
		t.Skip("requires the isolated station SIP actor fixture")
	}
	if os.Geteuid() != stationSIPActorUID {
		t.Fatal("station SIP actor requires its dedicated uid")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	defer cancel()
	dir, err := openStationExecutorFixtureDir(stationSIPPlanDirectory, 0o750, 0o2750)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	var plan stationrelay.HandoffScope
	if err := awaitStationPairOwnerFile(ctx, dir, "expected.json", &plan, 8*time.Second); err != nil {
		t.Fatal(err)
	}
	if !voicewire.IsUUID(plan.Nonce) || !voicewire.IsUUID(plan.Attempt) || !voicewire.IsUUID(plan.Generation) ||
		!stationPairExactUTC(plan.Deadline) || !plan.Deadline.After(time.Now()) {
		t.Fatal("station SIP actor plan lacks its exact live reservation")
	}
	setup, stopSetup := context.WithDeadline(ctx, plan.Deadline)
	defer stopSetup()
	capability, err := stationrelay.ReadHandoff(setup, plan)
	digest := sha256.Sum256([]byte(capability))
	if err != nil || len(capability) != 64 || hex.EncodeToString(digest[:]) != plan.TokenDigest || setup.Err() != nil {
		t.Fatal("station SIP actor did not receive the exact one-use scope")
	}
	rtp, err := net.ListenUDP("udp4", stationLoopback(stationWitnessRTPPort))
	if err != nil {
		t.Fatal("station SIP actor could not bind its fixed RTP endpoint")
	}
	defer rtp.Close()
	dialog, err := localsip.NewProtectedStationDialog(plan.Generation, plan.Attempt, capability)
	if err != nil {
		t.Fatal("station SIP actor could not bind its fixed protected dialog")
	}
	defer dialog.CloseProtectedStation()
	if _, err := dialog.Establish(setup, stationWitnessRTPPort); err != nil {
		t.Fatal("station SIP actor did not complete the matched protected INVITE and ACK")
	}
	stopSetup()
	fmt.Printf("STATION_SIP_ACTOR_CONNECTED %s\n", plan.Nonce)
	if err := awaitStationSIPActorHangup(ctx, plan.Nonce); err != nil {
		t.Fatal(err)
	}
	bye, stopBye := context.WithTimeout(ctx, 2*time.Second)
	defer stopBye()
	if err := dialog.TerminateConfirmed(bye); err != nil {
		t.Fatal("station SIP actor did not receive the matching BYE response")
	}
	fmt.Printf("STATION_SIP_ACTOR_TERMINATED %s\n", plan.Nonce)
}

func awaitStationSIPActorHangup(parent context.Context, nonce string) error {
	dir, err := openStationExecutorFixtureDir(stationSIPControlDirectory, 0o2750)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		fd, err := unix.Openat(dir, "hangup", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err == nil {
			return readStationSIPActorHangup(dir, fd, nonce)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return errors.New("station SIP actor hangup authorization could not be opened")
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
	return errors.New("station SIP actor did not receive its hangup authorization")
}

func readStationSIPActorHangup(dir, fd int, nonce string) error {
	file := os.NewFile(uintptr(fd), "hangup")
	defer file.Close()
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil || stat.Uid != stationRelayFixtureUID || stat.Gid != stationRelayFixtureUID ||
		stat.Mode&(unix.S_IFMT|0o7777) != unix.S_IFREG|0o640 || stat.Nlink != 1 || stat.Size != int64(len(nonce)+1) {
		return errors.New("station SIP actor hangup authorization has an invalid identity")
	}
	body, err := io.ReadAll(io.LimitReader(file, int64(len(nonce)+2)))
	if err != nil || string(body) != nonce+"\n" {
		return errors.New("station SIP actor hangup authorization has the wrong nonce")
	}
	var current unix.Stat_t
	if err := unix.Fstatat(dir, "hangup", &current, unix.AT_SYMLINK_NOFOLLOW); err != nil || current.Dev != stat.Dev || current.Ino != stat.Ino {
		return errors.New("station SIP actor hangup authorization changed while being read")
	}
	return nil
}
