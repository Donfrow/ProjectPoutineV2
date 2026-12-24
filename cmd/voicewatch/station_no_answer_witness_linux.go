package main

import (
	"bytes"
	"context"
	"crypto/rand"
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

type noAnswerWitnessPlan[P any] struct {
	Nonce string `json:"nonce"`
	Scope P      `json:"scope"`
}

type noAnswerWitnessRecord[R any] struct {
	Nonce   string `json:"nonce"`
	Receipt R      `json:"receipt"`
}

func stationNoAnswerScope(scope stationrelay.Scope) voicewire.CallbackNoAnswerScope {
	return voicewire.CallbackNoAnswerScope{
		Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, SwitchCore: scope.Core, AdapterBoot: scope.Generation,
	}
}

func runNoAnswerStation(ctx context.Context, out io.Writer) error {
	return runNoAnswerWitness(ctx, out, stationNoAnswerStationUID, "station", voicewire.CallbackNoAnswerStationName, stationNoAnswerScope,
		stationrelay.CapturePhysicalNoAnswerStation,
		func(scope stationrelay.Scope, receipt voicewire.CallbackNoAnswerStation) bool {
			return receipt.Valid() && receipt.CallbackNoAnswerScope == stationNoAnswerScope(scope)
		}, voicewire.SubmitCallbackNoAnswerStation)
}

func runNoAnswerRecipient(ctx context.Context, out io.Writer) error {
	return runNoAnswerWitness(ctx, out, stationNoAnswerRecipientUID, "recipient", voicewire.CallbackNoAnswerRecipientName,
		func(scope stationrelay.PhysicalNoAnswerRecipientScope) voicewire.CallbackNoAnswerScope {
			return scope.CallbackNoAnswerScope
		},
		stationrelay.CapturePhysicalNoAnswerRecipient,
		func(scope stationrelay.PhysicalNoAnswerRecipientScope, receipt voicewire.CallbackNoAnswerRecipient) bool {
			return receipt.Valid() && receipt.CallbackNoAnswerScope == scope.CallbackNoAnswerScope &&
				receipt.Station == scope.Station && receipt.Recipient == scope.Recipient && receipt.ReadinessNonce == scope.ReadinessNonce &&
				receipt.OriginalDeadline.Equal(scope.OriginalDeadline) && receipt.ReadyUntil.Equal(scope.ReadyUntil)
		}, voicewire.SubmitCallbackNoAnswerRecipient)
}

func runGatedNoAnswerRecipient(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != stationNoAnswerRecipientUID || os.Getegid() != stationWitnessInputGroup || os.Getenv(stationExecutorRingingEnv) != "1" {
		return errors.New("gated no-answer witness requires its protected identity")
	}
	input, err := openStationWitnessDirectory(stationNoAnswerScopePath)
	if err != nil {
		return err
	}
	defer unix.Close(input)
	var plan stationrelay.PhysicalNoAnswerPlan
	body, err := readStationWitnessInput(input, "prewarm.json", 2048)
	if err != nil || !decodeNoAnswerFile(body, &plan) || !plan.Valid() || !plan.OriginalDeadline.After(time.Now()) ||
		time.Until(plan.OriginalDeadline) > time.Minute {
		return errors.New("gated no-answer witness plan is invalid")
	}
	password, err := readStationWitnessInput(input, "esl-password", 64)
	if err != nil || !observerPassword.Match(password) {
		return errors.New("gated no-answer witness requires its protected ESL input")
	}
	spool, err := openNoAnswerSpool()
	if err != nil {
		return err
	}
	defer unix.Close(spool)
	if _, err := readNoAnswerSpool(spool); !errors.Is(err, unix.ENOENT) {
		return errors.New("gated no-answer witness already has a durable receipt or invalid spool")
	}
	client, err := noAnswerWorkerClient(voicewire.CallbackNoAnswerRecipientName)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	stream, err := stationrelay.PreparePhysicalNoAnswerRecipient(ctx, plan.SwitchCore, string(password))
	if err != nil {
		return err
	}
	defer stream.Close()
	if err := claimNoAnswerGateSpool(spool, body); err != nil {
		return err
	}
	scope, receipt, err := stationrelay.ObservePhysicalNoAnswerGate(ctx, plan, stream, func() {
		fmt.Fprintln(out, "PHYSICAL_NO_ANSWER_WITNESS_PREWARMED", plan.Attempt, plan.Runtime, plan.OperatorNonce, "recipient")
	}, func() {
		fmt.Fprintln(out, "PHYSICAL_NO_ANSWER_WITNESS_READY", plan.Attempt, plan.Runtime, plan.OperatorNonce, "recipient")
	})
	if err != nil || !receipt.Valid() || receipt.CallbackNoAnswerScope != scope.CallbackNoAnswerScope || receipt.Station != scope.Station ||
		receipt.Recipient != scope.Recipient || receipt.ReadinessNonce != scope.ReadinessNonce ||
		!receipt.OriginalDeadline.Equal(scope.OriginalDeadline) || !receipt.ReadyUntil.Equal(scope.ReadyUntil) {
		return errors.New("gated witness did not establish the original recipient outcome")
	}
	if err := publishNoAnswerSpool(spool, noAnswerWitnessRecord[voicewire.CallbackNoAnswerRecipient]{Nonce: plan.OperatorNonce, Receipt: receipt}); err != nil {
		return err
	}
	return submitNoAnswerWitnessWithClient(ctx, out, client, "recipient", scope.CallbackNoAnswerScope, plan.OperatorNonce,
		receipt, voicewire.SubmitCallbackNoAnswerRecipient)
}

func claimNoAnswerGateSpool(dir int, body []byte) error {
	fd, err := unix.Openat(dir, "gate.started", unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0400)
	if err != nil {
		return errors.New("gated no-answer witness spool was already claimed")
	}
	file := os.NewFile(uintptr(fd), "no-answer gate claim")
	_, writeErr := file.Write(body)
	syncErr := file.Sync()
	closeErr := file.Close()
	return errors.Join(writeErr, syncErr, closeErr, unix.Fsync(dir))
}

func runNoAnswerWitness[P any, R any](ctx context.Context, out io.Writer, uid int, actor, purpose string,
	getScope func(P) voicewire.CallbackNoAnswerScope,
	capture func(context.Context, P, string, func()) (R, error), matches func(P, R) bool,
	submit func(context.Context, *http.Client, R) (voicewire.CallbackNoAnswerReceipt, error)) error {
	if os.Geteuid() != uid || os.Getegid() != stationWitnessInputGroup || os.Getenv("V2_CALLBACK_STATION_PHYSICAL_RINGING") != "1" {
		return errors.New("physical no-answer witness requires its enabled protected identity")
	}
	input, err := openStationWitnessDirectory(stationNoAnswerScopePath)
	if err != nil {
		return err
	}
	defer unix.Close(input)
	body, err := readStationWitnessInput(input, "scope.json", 2048)
	var plan noAnswerWitnessPlan[P]
	if err != nil || !decodeNoAnswerFile(body, &plan) || !voicewire.IsUUID(plan.Nonce) || !getScope(plan.Scope).Valid() {
		return errors.New("invalid physical no-answer witness scope")
	}
	return reportNoAnswerWitness(ctx, out, input, actor, purpose, plan, getScope(plan.Scope), capture, matches, submit)
}

func reportNoAnswerWitness[P any, R any](ctx context.Context, out io.Writer, input int, actor, purpose string,
	plan noAnswerWitnessPlan[P], scope voicewire.CallbackNoAnswerScope,
	capture func(context.Context, P, string, func()) (R, error), matches func(P, R) bool,
	submit func(context.Context, *http.Client, R) (voicewire.CallbackNoAnswerReceipt, error)) error {
	spool, err := openNoAnswerSpool()
	if err != nil {
		return err
	}
	defer unix.Close(spool)
	var record noAnswerWitnessRecord[R]
	body, err := readNoAnswerSpool(spool)
	if errors.Is(err, unix.ENOENT) {
		password, readErr := readStationWitnessInput(input, "esl-password", 64)
		if readErr != nil || !observerPassword.Match(password) {
			return errors.New("physical no-answer witness requires its protected ESL input")
		}
		record.Nonce = plan.Nonce
		record.Receipt, err = capture(ctx, plan.Scope, string(password), func() {
			fmt.Fprintln(out, "PHYSICAL_NO_ANSWER_WITNESS_READY", scope.Attempt, scope.Runtime, plan.Nonce, actor)
		})
		if err != nil || !matches(plan.Scope, record.Receipt) {
			return errors.New("physical no-answer witness did not establish the exact terminal")
		}
		if err := publishNoAnswerSpool(spool, record); err != nil {
			return err
		}
	} else if err != nil || !decodeNoAnswerFile(body, &record) || record.Nonce != plan.Nonce || !matches(plan.Scope, record.Receipt) {
		return errors.New("physical no-answer witness could not replay the exact durable receipt")
	}
	return submitNoAnswerWitness(ctx, out, actor, purpose, scope, plan.Nonce, record.Receipt, submit)
}

func submitNoAnswerWitness[R any](ctx context.Context, out io.Writer, actor, purpose string, scope voicewire.CallbackNoAnswerScope, nonce string, receipt R,
	submit func(context.Context, *http.Client, R) (voicewire.CallbackNoAnswerReceipt, error)) error {
	client, err := noAnswerWorkerClient(purpose)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	return submitNoAnswerWitnessWithClient(ctx, out, client, actor, scope, nonce, receipt, submit)
}

func submitNoAnswerWitnessWithClient[R any](ctx context.Context, out io.Writer, client *http.Client, actor string,
	scope voicewire.CallbackNoAnswerScope, nonce string, receipt R,
	submit func(context.Context, *http.Client, R) (voicewire.CallbackNoAnswerReceipt, error)) error {
	ack, err := submit(ctx, client, receipt)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, "PHYSICAL_NO_ANSWER_WITNESS_COMMITTED", scope.Attempt, scope.Runtime, nonce, actor, ack.Outcome, ack.Digest)
	return err
}

const (
	stationNoAnswerStationUID   = 65554
	stationNoAnswerRecipientUID = 65555
	stationNoAnswerApplyUID     = 65556
	stationNoAnswerScopePath    = "/station-no-answer-scope/input"
	stationNoAnswerTLSPath      = "/station-no-answer-tls/input"
	stationNoAnswerSpoolPath    = "/station-no-answer-spool/private"
	stationNoAnswerReceiptLimit = 4096
)

type noAnswerApplyPlan struct {
	Input     voicewire.CallbackNoAnswerApply `json:"input"`
	NotBefore time.Time                       `json:"notBefore"`
	ExpiresAt time.Time                       `json:"expiresAt"`
}

func noAnswerWorkerClient(purpose string) (*http.Client, error) {
	dir, err := openStationWitnessDirectory(stationNoAnswerTLSPath)
	if err != nil {
		return nil, err
	}
	defer unix.Close(dir)
	identity, roots, err := stationWitnessTLS(dir, purpose)
	if err != nil {
		return nil, err
	}
	return voicewire.ConfiguredCallbackWorkerClient(identity, roots, purpose)
}

func runNoAnswerApply(ctx context.Context, out io.Writer) error {
	if os.Geteuid() != stationNoAnswerApplyUID || os.Getegid() != stationWitnessInputGroup ||
		os.Getenv("V2_CALLBACK_STATION_PHYSICAL_RINGING") != "1" {
		return errors.New("physical no-answer application requires its enabled protected identity")
	}
	dir, err := openStationWitnessDirectory(stationNoAnswerScopePath)
	if err != nil {
		return err
	}
	body, err := readStationWitnessInput(dir, "scope.json", 2048)
	unix.Close(dir)
	var plan noAnswerApplyPlan
	if err != nil || !decodeNoAnswerFile(body, &plan) {
		return errors.New("invalid physical no-answer application plan")
	}
	now := time.Now()
	_, _, valid := plan.Input.Digests()
	if !valid || !terminalCustodyClock(plan.NotBefore) || !terminalCustodyClock(plan.ExpiresAt) ||
		!plan.ExpiresAt.After(now) || !plan.ExpiresAt.After(plan.NotBefore) || plan.ExpiresAt.Sub(now) > time.Minute {
		return errors.New("physical no-answer application plan is outside its window")
	}
	ctx, cancel := context.WithDeadline(ctx, now.Add(plan.ExpiresAt.Sub(now)))
	defer cancel()
	timer := time.NewTimer(plan.NotBefore.Sub(now))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	client, err := noAnswerWorkerClient(voicewire.CallbackNoAnswerApplyName)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	receipt, err := voicewire.SubmitCallbackNoAnswerApply(ctx, client, plan.Input)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(receipt)
}

func decodeNoAnswerFile(body []byte, value any) bool {
	if json.Unmarshal(body, value) != nil {
		return false
	}
	canonical, err := json.Marshal(value)
	return err == nil && bytes.Equal(body, canonical)
}

func openNoAnswerSpool() (int, error) {
	dir, err := unix.Open(stationNoAnswerSpoolPath, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var stat unix.Stat_t
	if unix.Fstat(dir, &stat) != nil || stat.Uid != uint32(os.Geteuid()) || stat.Mode&07777 != 0700 ||
		unix.Flock(dir, unix.LOCK_EX|unix.LOCK_NB) != nil {
		unix.Close(dir)
		return -1, errors.New("invalid private no-answer spool")
	}
	return dir, nil
}

func readNoAnswerSpool(dir int) ([]byte, error) {
	fd, err := unix.Openat(dir, "receipt.json", unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), "no-answer receipt")
	defer file.Close()
	var stat unix.Stat_t
	if unix.Fstat(fd, &stat) != nil || stat.Mode != unix.S_IFREG|0400 || stat.Uid != uint32(os.Geteuid()) ||
		stat.Nlink != 1 || stat.Size < 1 || stat.Size > stationNoAnswerReceiptLimit {
		return nil, errors.New("invalid durable no-answer receipt")
	}
	body, err := io.ReadAll(io.LimitReader(file, stationNoAnswerReceiptLimit+1))
	if err != nil || int64(len(body)) != stat.Size {
		return nil, errors.New("could not read the exact durable no-answer receipt")
	}
	return body, unix.Fsync(dir)
}

func publishNoAnswerSpool(dir int, receipt any) error {
	bytes, err := json.Marshal(receipt)
	if err != nil || len(bytes) > stationNoAnswerReceiptLimit {
		return errors.New("invalid no-answer receipt for publication")
	}
	pending := "receipt-" + rand.Text() + ".part"
	fd, err := unix.Openat(dir, pending, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0400)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), "pending no-answer receipt")
	defer unix.Unlinkat(dir, pending, 0)
	_, writeErr := file.Write(bytes)
	syncErr := file.Sync()
	closeErr := file.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	if err := unix.Renameat2(dir, pending, dir, "receipt.json", unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return unix.Fsync(dir)
}
