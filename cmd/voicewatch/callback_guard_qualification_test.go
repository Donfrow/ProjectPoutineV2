package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"
	"time"
)

func TestNativeCallbackGuardQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_GUARD_QA") != "1" {
		t.Skip("requires the disposable patched callback switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 72*time.Second)
	defer cancel()
	for index, scenario := range []struct {
		name string
		run  func(*qaCallbackTrial)
	}{
		{"matched Agent BYE revokes queued recipient INVITE", (*qaCallbackTrial).guardedAgentBye},
		{"deadline rejects queued recipient INVITE", (*qaCallbackTrial).guardedExpiry},
		{"unregistered leg cannot dial", (*qaCallbackTrial).guardedUnregistered},
		{"stock profile cannot dial protected recipient", (*qaCallbackTrial).guardedAlternate},
		{"positive released send and reciprocal media", (*qaCallbackTrial).guardedPositive},
		{"same SIP transaction retransmits and redirect cannot redial", (*qaCallbackTrial).guardedRedirect},
		{"guarded ring timeout and exact replay", func(q *qaCallbackTrial) { q.armGuard("ready"); q.noAnswer() }},
		{"guarded late answer and teardown", func(q *qaCallbackTrial) { q.armGuard("ready"); q.lateAnswer() }},
		{"guarded lost acknowledgement and restart", func(q *qaCallbackTrial) { q.armGuard("ready"); q.restart() }},
		{"post authorization pause demonstrates physical deadline gap", func(q *qaCallbackTrial) { q.guardedPostClock() }},
	} {
		if index > 0 {
			// Leave each case its own native session-rate window.
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario.name, func(t *testing.T) {
			trial := qaBuildCallbackTrial(t, ctx, password, 5078, 5072)
			scenario.run(trial)
			trial.assertDrained()
		}) {
			return
		}
	}
}

func (q *qaCallbackTrial) armGuard(mode string) {
	q.t.Helper()
	command := fmt.Sprintf("poutine_callback_guard arm %s %s %s %d %s", q.request.Agent, q.request.Attempt,
		q.request.Recipient, q.request.Deadline.UnixMicro(), mode)
	if reply := q.api(command); reply != "+OK armed" {
		q.t.Fatalf("guard failed to arm: %s", reply)
	}
	if reply := q.api(command); reply != "-ERR permit-unavailable" {
		q.t.Fatalf("guard accepted a repeated arm: %s", reply)
	}
}

func (q *qaCallbackTrial) awaitGuardStatus(want string) {
	q.t.Helper()
	until := time.Now().Add(2 * time.Second)
	for {
		reply := q.api("poutine_callback_guard status " + q.request.Attempt)
		if reply == "+OK "+want {
			return
		}
		if !time.Now().Before(until) {
			q.t.Fatalf("guard did not reach %s: %s", want, reply)
		}
		qaWait(q.t, q.ctx, 15*time.Millisecond)
	}
}

func (q *qaCallbackTrial) releaseGuard() {
	q.t.Helper()
	if reply := q.api("poutine_callback_guard release " + q.request.Attempt); reply != "+OK released" {
		q.t.Fatalf("native barrier did not release: %s", reply)
	}
}

func (q *qaCallbackTrial) guardedAgentBye() {
	q.armGuard("block")
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	q.awaitGuardStatus("waiting")
	q.endAgent()
	q.releaseGuard()
	q.awaitGuardStatus("denied-terminal")
	if err := worker.Wait(); err != nil {
		q.t.Fatal(err)
	}
	q.waitWorker("dispatch")
	q.assertDialCount(0)
	q.assertNoBridge()
	q.t.Log("released a queued native command after exact Agent terminal; no recipient transaction reached the socket")
}

func (q *qaCallbackTrial) guardedExpiry() {
	q.request.Deadline = time.Now().Add(1300 * time.Millisecond).Round(0)
	q.armGuard("block")
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	q.awaitGuardStatus("waiting")
	qaWait(q.t, q.ctx, time.Until(q.request.Deadline)+20*time.Millisecond)
	if q.api("uuid_exists "+q.request.Agent) != "true" {
		q.t.Fatal("Agent must still be live at deadline release")
	}
	q.releaseGuard()
	q.awaitGuardStatus("denied-expired")
	if err := worker.Wait(); err != nil {
		q.t.Fatal(err)
	}
	q.waitWorker("dispatch")
	q.endAgent()
	q.assertDialCount(0)
	q.assertNoBridge()
	q.t.Log("released a queued native command after the original cutoff with Agent live; no recipient transaction reached the socket")
}

func (q *qaCallbackTrial) guardedUnregistered() {
	q.waitWorker("dispatch")
	q.endAgent()
	q.assertDialCount(0)
	q.assertNoBridge()
}

func (q *qaCallbackTrial) guardedAlternate() {
	q.armGuard("ready")
	q.waitWorker("dispatch-alternate-guard")
	q.endAgent()
	q.assertDialCount(0)
	q.assertNoBridge()
}

func (q *qaCallbackTrial) guardedPositive() {
	q.armGuard("block")
	q.successAfterDispatch(func() {
		q.awaitGuardStatus("waiting")
		q.recipient.observe(q.t, 100*time.Millisecond)
		q.releaseGuard()
	})
}

func (q *qaCallbackTrial) guardedRedirect() {
	redirect, err := net.ListenUDP("udp4", qaLoopback(5079))
	if err != nil {
		q.t.Fatal(err)
	}
	defer redirect.Close()
	q.armGuard("ready")
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	invite := q.invite()
	// The pinned Sofia NTA enforces a 1s minimum for the first timer retry.
	q.recipient.observe(q.t, 1350*time.Millisecond)
	if unique, retransmits := q.recipient.dialCounts(); unique != 1 || retransmits == 0 {
		q.t.Fatalf("expected one transaction with an exact timer retransmit, got %d/%d", unique, retransmits)
	}
	q.recipient.reply(q.t, invite, 302)
	q.recipient.await(q.t, q.ctx, "ACK")
	q.hangupRecipient()
	if err := worker.Wait(); err != nil {
		q.t.Fatal(err)
	}
	q.waitWorker("dispatch")
	q.endAgent()
	q.assertDialCount(1)
	if err := redirect.SetReadDeadline(time.Now().Add(250 * time.Millisecond)); err != nil {
		q.t.Fatal(err)
	}
	var packet [2048]byte
	if _, _, err := redirect.ReadFromUDP(packet[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
		q.t.Fatalf("redirect reached the alternate recipient or witness failed: %v", err)
	}
	q.assertNoBridge()
}

func (q *qaCallbackTrial) guardedPostClock() qaCallbackSIPRequest {
	q.request.Deadline = time.Now().Add(1300 * time.Millisecond).Round(0)
	q.armGuard("post-clock")
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	invite := q.associatedInvite()
	if !invite.at.After(q.request.Deadline) {
		q.t.Fatal("negative control did not cross the physical deadline")
	}
	q.awaitGuardStatus("sent-after-test-pause")
	if q.api("poutine_callback_guard check-bridge "+q.request.Attempt) != "-ERR bridge-denied" {
		q.t.Fatal("negative timing control had bridge authority")
	}
	q.recipient.reply(q.t, invite, 487)
	q.recipient.await(q.t, q.ctx, "ACK")
	q.hangupRecipient()
	if err := worker.Wait(); err != nil {
		q.t.Fatal(err)
	}
	q.endAgent()
	q.assertDialCount(1)
	q.assertNoBridge()
	q.t.Logf("negative control observed one INVITE %s after cutoff following pre-cutoff authorization and a test-only scheduling pause", invite.at.Sub(q.request.Deadline).Round(time.Millisecond))
	return invite
}
