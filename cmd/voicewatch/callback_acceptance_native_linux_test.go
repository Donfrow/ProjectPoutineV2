//go:build linux && amd64

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestNativeCallbackRecipientAcceptance(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_GUARD_QA") != "1" {
		t.Skip("requires the disposable patched callback switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	if !t.Run("recipient retransmission boundaries", TestCallbackRecipientAcceptanceReplay) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	defer cancel()
	for index, scenario := range []struct{ name, mode, verdict string }{
		{"timely exact admission with reciprocal media", "ready", "accepted"},
		{"native post-authorization pause produces a late datagram", "post-clock", "late-arrival"},
		{"early kernel receive held until after the acceptance deadline", "ready", "late-admission"},
		{"wrong exact permit drops a valid native datagram", "ready", "wrong-permit"},
	} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario.name, func(t *testing.T) {
			q := qaBuildCallbackTrialWithRecipient(t, ctx, password, 5078, 5072, qaKernelTimestampReader)
			start := time.Now()
			if scenario.verdict != "accepted" {
				q.request.Deadline = start.Add(1300 * time.Millisecond).Round(0)
			}
			permit := qaNewRecipientPermit(q.request.Attempt, q.request.Recipient, start, q.request.Deadline)
			q.recipient.permit = permit
			if scenario.verdict == "wrong-permit" {
				permit.attempt = qaCallbackUUID(t)
			}
			if scenario.verdict == "late-admission" {
				permit.beforeAdmission = func(arrival qaCallbackArrival) {
					permit.beforeAdmission = nil
					if !arrival.at.Before(permit.cutoff.Add(-qaReceiveClockTolerance)) {
						t.Fatal("the delayed-admission control did not first receive a timely native packet")
					}
					qaWait(t, ctx, time.Until(permit.due)+25*time.Millisecond)
				}
			}
			q.armGuard(scenario.mode)
			if scenario.verdict == "accepted" {
				q.success()
			} else {
				q.assertRecipientRejected(scenario.verdict)
			}
			q.assertDrained()
			if len(permit.decisions) == 0 || permit.decisions[0].reason != scenario.verdict {
				t.Fatalf("recipient did not make the expected %s decision: %+v", scenario.verdict, permit.decisions)
			}
			first := permit.decisions[0]
			qaCheckReceiveClock(t, start, first.arrival)
			t.Logf("recipient %s: kernel receive %s from cutoff, logical decision %s from cutoff", first.reason,
				first.arrival.at.Sub(permit.cutoff), first.at.Sub(permit.cutoff))
		}) {
			return
		}
	}
}

func (q *qaCallbackTrial) assertRecipientRejected(verdict string) {
	q.t.Helper()
	r := q.recipient
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	r.observe(q.t, time.Until(r.permit.due)+300*time.Millisecond)
	if verdict == "late-arrival" {
		q.awaitGuardStatus("sent-after-test-pause")
	}
	q.finishRecipientRejection(worker, false)
}

func (q *qaCallbackTrial) finishRecipientRejection(worker *exec.Cmd, agentEnded bool) {
	q.t.Helper()
	r := q.recipient
	if len(r.permit.decisions) == 0 {
		q.t.Fatal("negative case did not receive the native INVITE")
	}
	if value := q.api("uuid_exists " + q.request.Recipient); value == "true" {
		if reply := q.api("uuid_kill " + q.request.Recipient + " NORMAL_CLEARING"); reply != "+OK" {
			q.t.Fatalf("could not clear the rejected native recipient leg: %s", reply)
		}
	}
	q.hangupRecipient()
	if err := worker.Wait(); err != nil {
		q.t.Fatal(err)
	}
	q.waitWorker("dispatch")
	if !agentEnded {
		q.endAgent()
	}
	q.assertDialCount(0)
	q.assertNoBridge()
	if r.permit.accepted || len(r.requests) != 0 || len(r.replies) != 0 || r.invite.callID != "" {
		q.t.Fatal("denied recipient INVITE left SIP dialog or transaction state")
	}
	for _, event := range q.seen {
		if q.nativeRecipient(event) && (event.kind == "CHANNEL_PROGRESS" || event.kind == "CHANNEL_PROGRESS_MEDIA" || event.kind == "CHANNEL_ANSWER") {
			q.t.Fatalf("denied recipient INVITE progressed to %s", event.kind)
		}
	}
	if err := r.rtp.SetReadDeadline(time.Now().Add(75 * time.Millisecond)); err != nil {
		q.t.Fatal(err)
	}
	var media [2048]byte
	if _, _, err := r.rtp.ReadFromUDP(media[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
		q.t.Fatalf("denied recipient INVITE produced media or the witness failed: %v", err)
	}
	q.t.Log("observed native INVITE with zero recipient transactions, replies, progress, media or bridges")
}
