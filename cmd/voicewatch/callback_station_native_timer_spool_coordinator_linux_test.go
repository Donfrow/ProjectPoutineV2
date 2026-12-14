//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/callbackstationqa"
)

const (
	timerObserverControlDir = "/timer-observer-control"
	timerObserverDispatch   = "/voice-runtime/timer-observer-dispatch"
	timerObserverGroup      = 65532
)

type timerObserverRequest struct {
	Nonce string                              `json:"nonce"`
	Scope callbackreceipt.Scope               `json:"scope"`
	Token callbackstationqa.NoAnswerReadToken `json:"token"`
}

func TestNativeCallbackStationTimerSpoolCoordinator(t *testing.T) {
	if os.Getenv("V2_TIMER_OBSERVER_COORDINATOR_QA") != "1" {
		t.Skip("requires the disposable timer observer and protected station")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) || os.Geteuid() == 0 {
		t.Fatal("requires a rootless disposable ESL coordinator identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	t.Cleanup(cancel)
	trial := openProtectedRecipientTrial(t, ctx, password, 10*time.Second)
	read := nativeStationTimerRead(trial)
	signed := read.signed(trial.station.key)
	mac := signed[strings.LastIndexByte(signed, ' ')+1:]
	request := timerObserverRequest{
		Nonce: qaCallbackUUID(t),
		Scope: (callbackreceipt.Scope{
			Tenant: qaCallbackUUID(t), Binding: qaCallbackUUID(t), Observation: qaCallbackUUID(t),
			Runtime: read.runtime, AdapterBoot: read.generation, SwitchCore: read.boot, Attempt: read.attempt,
			Station: read.station, Recipient: read.recipient, TokenDigest: read.digest,
			Deadline: trial.request.Deadline, ParkAt: trial.status.commit, ParkSequence: trial.agentPark.sequence,
		}).Canonical(),
		Token: callbackstationqa.NoAnswerReadToken{Boot: read.boot, Runtime: read.runtime, MAC: mac},
	}
	if !request.Scope.Valid() {
		t.Fatal("coordinator scope did not match its original protected station Park")
	}
	if err := publishTimerObserverRequest(request); err != nil {
		t.Fatalf("publish exact timer observer request: %v", err)
	}
	dispatch, stop := context.WithTimeout(trial.ctx, 5*time.Second)
	err := awaitTimerObserverDispatch(dispatch, request.Nonce)
	stop()
	if err != nil {
		t.Fatalf("wait for exact observer dispatch: %v", err)
	}

	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	recipientTerminal := ringing.completeCancellation(false)
	timer, _ := requireStationNativeTimerFact(ringing, recipientTerminal)
	trial.closeStation()
	stationTerminal := trial.await("independent exact protected station terminal", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_HANGUP_COMPLETE" && event.core == read.boot && event.leg == read.station &&
			event.context == "voice-callback-station" && event.direction == "inbound" && event.sequence > request.Scope.ParkSequence
	})
	trial.assertDrained()
	trial.assertNoBridge()

	station := (callbackreceipt.Receipt{Scope: request.Scope, Kind: "station_terminal", Leg: read.station,
		Sequence: stationTerminal.sequence, At: stationTerminal.at}).Canonical()
	recipient := (callbackreceipt.Receipt{Scope: request.Scope, Kind: "recipient_no_answer", Leg: read.recipient,
		Sequence: recipientTerminal.sequence, At: recipientTerminal.at, TimerUTCMicros: timer.timer.UnixMicro()}).Canonical()
	if !station.Valid() || !recipient.Valid() || station.Sequence == recipient.Sequence {
		t.Fatal("independent native receipts failed canonical validation")
	}
	fmt.Printf("TIMER_OBSERVER_EXPECTED %s %s %d %s %d %s\n", request.Nonce, read.boot,
		station.Sequence, station.Digest(), recipient.Sequence, recipient.Digest())
}

func publishTimerObserverRequest(request timerObserverRequest) error {
	body, err := json.Marshal(request)
	if err != nil || len(body) == 0 || len(body) > callbackstationqa.MaxReceiptObserverFrameBytes {
		return errors.New("timer observer request exceeds its file limit")
	}
	dir, err := os.Lstat(timerObserverControlDir)
	if err != nil || !dir.IsDir() {
		return errors.New("timer observer control directory is unavailable")
	}
	stage, err := os.CreateTemp(timerObserverControlDir, ".timer-request-*")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	defer stage.Close()
	if _, err = stage.Write(body); err != nil {
		return err
	}
	if err = stage.Chown(-1, timerObserverGroup); err != nil {
		return err
	}
	if err = stage.Chmod(0640); err != nil {
		return err
	}
	if err = stage.Sync(); err != nil {
		return err
	}
	if err = stage.Close(); err != nil {
		return err
	}
	if err := unix.Renameat2(unix.AT_FDCWD, stage.Name(), unix.AT_FDCWD,
		filepath.Join(timerObserverControlDir, "request.json"), unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return syncObservationDirectory(timerObserverControlDir)
}

func awaitTimerObserverDispatch(ctx context.Context, nonce string) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		file, err := os.OpenFile(timerObserverDispatch, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err == nil {
			return consumeTimerObserverDispatch(file, nonce)
		}
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
		}
	}
	return ctx.Err()
}

func consumeTimerObserverDispatch(file *os.File, nonce string) error {
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("invalid timer observer dispatch file")
	}
	body, err := io.ReadAll(io.LimitReader(file, int64(len(nonce)+2)))
	if err != nil || string(body) != nonce && string(body) != nonce+"\n" {
		return errors.New("timer observer dispatch nonce did not match")
	}
	current, err := os.Lstat(timerObserverDispatch)
	if err != nil || !os.SameFile(info, current) {
		return errors.New("timer observer dispatch file changed during verification")
	}
	return os.Remove(timerObserverDispatch)
}
