//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNativeCallbackStationNoAnswerQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_NO_ANSWER_QA") != "1" {
		t.Skip("requires the disposable protected callback no-answer switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	// The shared native retirement runs in t.Cleanup, after testing cancels
	// t.Context. Keep its independently bounded ESL context alive until then.
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	t.Cleanup(cancel)
	trial := openProtectedRecipientTrial(t, ctx, password, 8*time.Second)
	trial.joinMode("join-bridge")
	trial.assertBridgeDenied()
	permit := trial.recipientPermit(func(command string, _ qaCallbackArrival) string {
		if reply := trial.tryNativeAdmission(command); reply != "+OK recipient-admitted" {
			return reply
		}
		if reply := trial.api(command); reply != "-ERR recipient-denied-used" {
			t.Fatalf("admission replay returned another native grant: %s", reply)
		}
		return "accepted"
	})
	command := stationNoAnswerOriginateCommand(t, trial.request, time.Now().Add(9*time.Second))
	result := startStationNoAnswerOriginate(t, trial, command)
	invite := trial.recipient.await(t, trial.ctx, "INVITE")
	if invite.callID != trial.request.Recipient || invite.attempt != trial.request.Attempt || invite.branch == "" || invite.at.IsZero() ||
		!permit.accepted || len(permit.decisions) != 1 || len(trial.recipient.inviteArrivals) != 1 {
		t.Fatal("unanswered endpoint did not receive the one exact kernel-stamped admitted INVITE")
	}
	decision := permit.decisions[0]
	if decision.reason != "accepted" || !decision.arrival.at.Equal(invite.at) || decision.at.Before(invite.at) ||
		!permit.stableClock(decision.at) || !permit.beforeCutoff(decision.at) {
		t.Fatal("unanswered endpoint admission did not bind the original kernel wire stamp and cutoff")
	}
	trial.awaitGuardStatus("sent")
	trial.recipient.reply(t, invite, 180)
	progress := trial.await("exact admitted recipient CHANNEL_PROGRESS", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_PROGRESS" && trial.nativeRecipient(event)
	})
	if progress.sequence <= trial.agentPark.sequence || progress.observedAt.Before(decision.at) || !permit.beforeCutoff(progress.observedAt) {
		t.Fatal("protected recipient progress did not follow the Agent Park and exact admission")
	}
	if !time.Now().Before(trial.request.Deadline) || trial.api("uuid_exists "+trial.request.Agent) != "true" ||
		trial.api("uuid_exists "+trial.request.Recipient) != "true" ||
		trial.api("poutine_callback_guard check-bridge "+trial.request.Attempt) != "+OK bridge-allowed" {
		t.Fatal("read-only bridge authorization was missing with both exact legs live while B rang")
	}

	stopped := trial.recipient.await(t, trial.ctx, "CANCEL")
	if stopped.callID != invite.callID || stopped.branch != invite.branch || stopped.seq != invite.seq ||
		stopped.target != invite.target || stopped.at.Before(invite.at.Add(2*time.Second)) || !stopped.at.Before(trial.request.Deadline) {
		t.Fatal("native timeout CANCEL did not match the original INVITE transaction while setup authority was live")
	}
	trial.recipient.reply(t, stopped, 200)
	trial.recipient.reply(t, invite, 487)
	ack := trial.recipient.await(t, trial.ctx, "ACK")
	if ack.callID != invite.callID || ack.branch != invite.branch || ack.seq != invite.seq ||
		trial.recipient.inviteFinal != 487 || len(trial.recipient.replies[stopped.qaCallbackTransaction]) == 0 ||
		len(trial.recipient.replies[invite.qaCallbackTransaction]) == 0 {
		t.Fatal("SIP CANCEL 200 and INVITE 487/ACK did not settle the exact unanswered transaction")
	}
	terminal := trial.hangupRecipient()
	if terminal.cause != "NO_ANSWER" || terminal.sequence <= progress.sequence || !permit.beforeCutoff(terminal.observedAt) {
		t.Fatalf("recipient terminal did not preserve exact NO_ANSWER after progress and before cutoff: %q, progress/terminal sequence %d/%d, terminal receipt to cutoff %s",
			terminal.cause, progress.sequence, terminal.sequence, trial.request.Deadline.Sub(terminal.observedAt))
	}
	trial.assertOriginate(result, "-ERR NO_ANSWER")
	assertStationNoAnswerUnbridged(t, trial)
	if !time.Now().Before(trial.request.Deadline) || trial.api("uuid_exists "+trial.request.Agent) != "true" {
		t.Fatal("B's NO_ANSWER did not keep protected Agent A occupied before the original cutoff")
	}
	trial.awaitGuardStatus("sent")
	trial.assertBridgeDenied()
	trial.assertOriginate(startStationNoAnswerOriginate(t, trial, command), "-ERR ")
	// The guarded destination must still deny a new, unmarked direct call
	// after the admitted recipient has ended and elevated state is absent.
	stock := fmt.Sprintf("originate {originate_timeout=1}sofia/%s/sip:recipient@127.0.0.1:%d &park()",
		protectedRecipientProfile, protectedRecipientPort)
	trial.assertOriginate(startStationNoAnswerOriginate(t, trial, stock), "-ERR ")
	trial.assertDialCount(1)
	if len(trial.recipient.inviteArrivals) != 1 || len(permit.decisions) != 1 || !time.Now().Before(trial.request.Deadline) ||
		trial.api("uuid_exists "+trial.request.Agent) != "true" {
		t.Fatal("post-terminal dispatch or port guard changed the original one-wire attempt or Agent hold")
	}
	assertStationNoAnswerUnbridged(t, trial)
	for _, socket := range []*net.UDPConn{trial.agentRTP, trial.recipient.rtp} {
		if err := socket.SetReadDeadline(time.Now().Add(75 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		var frame [2048]byte
		if _, _, err := socket.ReadFromUDP(frame[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("unanswered protected endpoints unexpectedly received RTP: %v", err)
		}
	}
	trial.closeStation()
	trial.assertDrained()
	assertStationNoAnswerUnbridged(t, trial)
	t.Logf("one admitted INVITE, 180 and native progress, exact CANCEL/200/487/ACK and native NO_ANSWER; no bridge or RTP; Agent terminated independently (CANCEL after %s)",
		stopped.at.Sub(invite.at).Round(time.Millisecond))
}

func stationNoAnswerOriginateCommand(t *testing.T, request qaCallbackRequest, parkUntil time.Time) string {
	t.Helper()
	base := qaCallbackOriginateCommand(request, protectedRecipientProfile, parkUntil.Unix())
	const defaultTimers = ",originate_timeout=3,leg_timeout=3,"
	if strings.Count(base, defaultTimers) != 1 {
		t.Fatal("guarded originate shape changed its native timeout controls")
	}
	// Separate the three-second overall timeout from the later per-leg
	// timeout so the original trial exercises global NO_ANSWER exclusively.
	return strings.Replace(base, defaultTimers, ",originate_timeout=3,leg_timeout=5,", 1)
}

func startStationNoAnswerOriginate(t *testing.T, trial *protectedRecipientTrial, command string) <-chan protectedRecipientOriginate {
	t.Helper()
	conn, reader, err := qaESL(trial.ctx, trial.password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	deadline, _ := trial.ctx.Deadline()
	if err := conn.SetDeadline(minTimeLimit(deadline, time.Now().Add(6*time.Second))); err != nil {
		t.Fatal(err)
	}
	result := make(chan protectedRecipientOriginate, 1)
	go func() {
		defer conn.Close()
		reply, err := boundedESLAPI(conn, reader, command)
		result <- protectedRecipientOriginate{reply: reply, err: err}
	}()
	return result
}

func assertStationNoAnswerUnbridged(t *testing.T, trial *protectedRecipientTrial) {
	t.Helper()
	trial.assertNoBridge()
	for _, event := range trial.seen {
		if !trial.nativeRecipient(event) {
			continue
		}
		switch event.kind {
		case "CHANNEL_ANSWER", "CHANNEL_PARK", "CHANNEL_PROGRESS_MEDIA":
			t.Fatalf("unanswered protected recipient reached %s", event.kind)
		}
	}
}
