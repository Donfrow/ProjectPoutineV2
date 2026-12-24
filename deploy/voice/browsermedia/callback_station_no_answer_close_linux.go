package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	callbackStationNoAnswerFrameLimit = 1024
	callbackStationNoAnswerBYELimit   = 750 * time.Millisecond
)

type callbackStationNoAnswerClose struct {
	Tenant                 string    `json:"tenant"`
	Runtime                string    `json:"runtime"`
	Attempt                string    `json:"attempt"`
	SwitchCore             string    `json:"switchCore"`
	AdapterBoot            string    `json:"adapterBoot"`
	BrowserNonce           string    `json:"browserNonce"`
	RecipientReceiptDigest string    `json:"recipientReceiptDigest"`
	CloseUntil             time.Time `json:"closeUntil"`
}

func callbackStationNoAnswerMode(value string, plan callbackStationPlan) (bool, error) {
	if value == "" && plan.SwitchCore == "" {
		return false, nil
	}
	if value == "1" && plan.ConnectedLease && voicewire.IsUUID(plan.SwitchCore) {
		return true, nil
	}
	return false, errors.New("invalid protected callback browser no-answer mode")
}

func readCallbackStationNoAnswerClose(input io.Reader, plan callbackStationPlan) (callbackStationNoAnswerClose, error) {
	var command callbackStationNoAnswerClose
	body, err := io.ReadAll(io.LimitReader(input, callbackStationNoAnswerFrameLimit+1))
	if err != nil || len(body) == 0 || len(body) > callbackStationNoAnswerFrameLimit || body[len(body)-1] != '\n' ||
		!wirejson.Decode(body[:len(body)-1], &command) {
		return command, errors.New("invalid protected callback browser close frame")
	}
	canonical, err := json.Marshal(command)
	if err != nil || !bytes.Equal(body, append(canonical, '\n')) {
		return command, errors.New("noncanonical protected callback browser close frame")
	}
	if command.Tenant != plan.Tenant || command.Runtime != plan.Runtime || command.Attempt != plan.Attempt || command.SwitchCore != plan.SwitchCore ||
		command.AdapterBoot != plan.AdapterBoot || command.BrowserNonce != plan.Nonce || !callbackStationToken(command.RecipientReceiptDigest) ||
		!callbackStationClock(command.CloseUntil) || command.CloseUntil.After(plan.Deadline) {
		return command, errors.New("protected callback browser close scope is invalid")
	}
	return command, nil
}

type callbackStationOwnedDialog interface {
	AwaitRemoteBye(context.Context) error
	TerminateConfirmed(context.Context) error
}

func runCallbackStationNoAnswerClose(ctx context.Context, dialog callbackStationOwnedDialog, input io.Reader, output io.Writer,
	plan callbackStationPlan, peerReady func() bool) error {
	wait, stop := context.WithCancel(ctx)
	defer stop()
	frames := make(chan callbackStationNoAnswerClose, 1)
	go func() {
		defer stop()
		command, err := readCallbackStationNoAnswerClose(input, plan)
		if err == nil {
			frames <- command
		}
	}()
	// Keep all dialog I/O in this goroutine. Successful remote teardown is
	// distinct from acknowledgment of this endpoint's requested close.
	if err := dialog.AwaitRemoteBye(wait); !errors.Is(err, context.Canceled) {
		return errors.New("protected callback browser lost the original dialog before authorized close")
	}
	var command callbackStationNoAnswerClose
	select {
	case command = <-frames:
	default:
		return errors.New("protected callback browser did not receive its exact close frame")
	}
	now := time.Now()
	remaining := command.CloseUntil.Sub(now)
	if ctx.Err() != nil || remaining <= 0 || !peerReady() {
		return errors.New("protected callback browser close authorization expired or lost its original owner")
	}
	confirm, cancel := context.WithDeadline(ctx, now.Add(min(remaining, callbackStationNoAnswerBYELimit)))
	defer cancel()
	if err := dialog.TerminateConfirmed(confirm); err != nil || confirm.Err() != nil || !command.CloseUntil.After(time.Now()) {
		return errors.New("protected callback browser did not verify its exact SIP BYE acknowledgment")
	}
	_, err := fmt.Fprintf(output, "STATION_BROWSER_NO_ANSWER_CLOSE_CONFIRMED %s %s %s\n", plan.Attempt, plan.Nonce, command.RecipientReceiptDigest)
	return err
}
