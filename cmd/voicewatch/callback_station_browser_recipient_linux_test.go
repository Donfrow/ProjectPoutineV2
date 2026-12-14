//go:build linux && amd64 && callbackstationqa

package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/callbackstationqa"
	"projectpoutinev2/internal/wirejson"
)

const stationBrowserRecipientFrameLimit = 2048

func TestCallbackStationBrowserRecipientChild(t *testing.T) {
	if os.Getenv("V2_CALLBACK_BROWSER_RECIPIENT_CHILD") != "1" {
		t.Skip("requires disposable callback recipient command pipes")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
	defer cancel()
	pipeCtx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	messages := make(chan callbackstationqa.RecipientMessage, 1)
	go readStationBrowserRecipientCommands(pipeCtx, messages, stop)

	scope := awaitStationBrowserRecipientCommand(t, pipeCtx, messages)
	scope.Deadline = scope.Deadline.UTC()
	now := time.Now()
	if scope != (callbackstationqa.RecipientMessage{Kind: "scope", Attempt: scope.Attempt, Recipient: scope.Recipient, Deadline: scope.Deadline}) ||
		!eslUUID(scope.Attempt) || !eslUUID(scope.Recipient) || scope.Attempt == scope.Recipient ||
		!scope.Deadline.Equal(scope.Deadline.Truncate(time.Microsecond)) ||
		!scope.Deadline.After(now) || scope.Deadline.After(now.Add(30*time.Second)) {
		t.Fatal("invalid disposable callback recipient scope")
	}

	permit := qaNewRecipientPermit(scope.Attempt, scope.Recipient, now, scope.Deadline)
	recipient := qaOpenCallbackRecipientWithReader(t, protectedRecipientPort, protectedRecipientSwitchPort, qaKernelTimestampReader)
	go func() {
		<-pipeCtx.Done()
		_ = recipient.sip.Close()
		_ = recipient.rtp.Close()
	}()
	emit := func(kind string) {
		t.Helper()
		sendStationBrowserRecipientMessage(t, callbackstationqa.RecipientMessage{
			Kind: kind, Attempt: scope.Attempt, Recipient: scope.Recipient, Deadline: scope.Deadline,
		})
	}
	setup, stopSetup := context.WithDeadline(pipeCtx, permit.due)
	defer stopSetup()
	emit("listening")
	invite := recipient.await(t, setup, "INVITE")
	if invite.at.IsZero() || invite.at.Before(permit.armedAt) || !invite.at.Before(permit.cutoff) ||
		invite.callID != scope.Recipient || invite.attempt != scope.Attempt || invite.wireHash == ([32]byte{}) ||
		len(recipient.inviteArrivals) != 1 {
		t.Fatal("recipient did not see one exact guarded wire INVITE before cutoff")
	}
	arrival := recipient.inviteArrivals[0]
	qaCheckReceiveClock(t, now, arrival)
	if !arrival.at.Equal(invite.at) || arrival.at.After(arrival.readAt) || !permit.stableClock(arrival.readAt) {
		t.Fatal("invalid kernel receive clock for guarded INVITE")
	}
	witness := callbackstationqa.RecipientMessage{
		Kind: "invite", Attempt: scope.Attempt, Recipient: scope.Recipient, Deadline: scope.Deadline,
		Branch: invite.branch, CSeq: invite.seq, ReceivedAt: invite.at, Digest: hex.EncodeToString(invite.wireHash[:]),
	}
	sendStationBrowserRecipientMessage(t, witness)
	admit := awaitStationBrowserRecipientCommand(t, setup, messages)
	admit.Deadline, admit.ReceivedAt = admit.Deadline.UTC(), admit.ReceivedAt.UTC()
	witness.Kind = "admit"
	port, err := qaCallbackOfferPort(invite.body)
	if err != nil {
		t.Fatal(err)
	}
	decisionAt := time.Now()
	if admit != witness || setup.Err() != nil || !permit.beforeCutoff(decisionAt) || !permit.stableClock(decisionAt) {
		t.Fatal("recipient did not receive exact, timely admission for its wire transaction")
	}
	permit.accepted = true
	recipient.permit = permit
	if os.Getenv("V2_CALLBACK_STATION_RECIPIENT_NO_ANSWER") == "1" || os.Getenv("V2_CALLBACK_BROWSER_RECIPIENT_CANCEL") == "1" {
		recipient.reply(t, invite, 180)
		emit("ringing")
		canceled := recipient.await(t, setup, "CANCEL")
		if canceled.callID != invite.callID || canceled.branch != invite.branch || canceled.seq != invite.seq ||
			canceled.target != invite.target || canceled.at.Before(invite.at) || !canceled.at.Before(scope.Deadline) {
			t.Fatal("protected recipient did not receive exact CANCEL for the admitted INVITE")
		}
		recipient.reply(t, canceled, 200)
		recipient.reply(t, invite, 487)
		ack := recipient.await(t, pipeCtx, "ACK")
		if ack.callID != invite.callID || ack.branch != invite.branch || ack.seq != invite.seq || recipient.inviteFinal != 487 {
			t.Fatal("protected recipient did not receive the matching 487 acknowledgment")
		}
		emit("cancelled")
		return
	}
	recipient.reply(t, invite, 200)
	recipient.await(t, setup, "ACK")
	emit("acked")

	peer := qaLoopback(port)
	media, stopMedia := context.WithCancel(pipeCtx)
	sending := make(chan struct{})
	go func() {
		defer close(sending)
		qaRecordingRTP(media, recipient.rtp, peer)
	}()
	defer func() { stopMedia(); <-sending }()
	hear, finishHear := context.WithTimeout(media, 5*time.Second)
	heard := qaHearVoicemailCue(recipient.rtp, peer, hear)
	finishHear()
	if !heard {
		t.Fatal("recipient did not receive 12 distinct 440 Hz Chrome PCMU frames")
	}
	emit("heard")

	bye := recipient.await(t, pipeCtx, "BYE")
	recipient.reply(t, bye, 200)
	emit("closed")
}

func readStationBrowserRecipientCommands(ctx context.Context, messages chan<- callbackstationqa.RecipientMessage, stop context.CancelCauseFunc) {
	reader := bufio.NewScanner(os.Stdin)
	reader.Buffer(make([]byte, stationBrowserRecipientFrameLimit), stationBrowserRecipientFrameLimit)
	for reader.Scan() {
		var message callbackstationqa.RecipientMessage
		if !wirejson.Decode(reader.Bytes(), &message) {
			stop(errors.New("invalid disposable recipient command"))
			return
		}
		select {
		case messages <- message:
		case <-ctx.Done():
			return
		default:
			stop(errors.New("overlapping disposable recipient commands"))
			return
		}
	}
	stop(errors.New("disposable recipient command pipe closed"))
}

func awaitStationBrowserRecipientCommand(t *testing.T, ctx context.Context, messages <-chan callbackstationqa.RecipientMessage) callbackstationqa.RecipientMessage {
	t.Helper()
	select {
	case command := <-messages:
		if ctx.Err() == nil {
			return command
		}
	case <-ctx.Done():
	}
	t.Fatalf("disposable recipient command was unavailable: %v", context.Cause(ctx))
	return callbackstationqa.RecipientMessage{}
}

func sendStationBrowserRecipientMessage(t *testing.T, message callbackstationqa.RecipientMessage) {
	t.Helper()
	body, err := json.Marshal(message)
	if err != nil || len(body)+1 >= stationBrowserRecipientFrameLimit {
		t.Fatal("could not encode bounded disposable recipient proof")
	}
	body = append(body, '\n')
	if written, err := os.Stdout.Write(body); err != nil || written != len(body) {
		t.Fatal("could not send disposable recipient proof")
	}
}
