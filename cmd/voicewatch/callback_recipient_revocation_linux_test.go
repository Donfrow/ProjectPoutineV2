//go:build linux && amd64

package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func TestNativeCallbackRecipientRevocation(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_RECIPIENT_REVOKE_QA") != "1" {
		t.Skip("requires the disposable shared native admission guard")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	defer cancel()
	for index, scenario := range []string{"accept and bridge", "Agent BYE before admission", "explicit revocation", "expiry before admission", "committed admission reply lost"} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario, func(t *testing.T) {
			q := qaBuildCallbackTrialWithRecipient(t, ctx, password, 5078, 5072, qaKernelTimestampReader)
			start := time.Now()
			if scenario == "expiry before admission" {
				q.request.Deadline = start.Add(1300 * time.Millisecond).Round(0)
			}
			permit := qaNewRecipientPermit(q.request.Attempt, q.request.Recipient, start, q.request.Deadline)
			q.recipient.permit = permit
			q.armGuard("ready-admit")
			beforeSend := time.Now()
			want := "accepted"
			admissionCommand := ""
			permit.authorize = func(request qaCallbackSIPRequest, arrival qaCallbackArrival) string {
				qaCheckReceiveClock(t, start, arrival)
				if !arrival.at.Before(permit.cutoff.Add(-qaReceiveClockTolerance)) {
					t.Fatal("the controlled INVITE did not arrive comfortably before cutoff")
				}
				admissionCommand = q.nativeAdmissionCommand(request, arrival.at)
				switch scenario {
				case "accept and bridge":
					changed := request
					changed.wireHash[0] ^= 1
					if reply := q.api(q.nativeAdmissionCommand(changed, arrival.at)); reply != "-ERR recipient-denied-identity" {
						t.Fatalf("native guard accepted a changed wire digest: %s", reply)
					}
					if reply := q.api(q.nativeAdmissionCommand(request, beforeSend)); reply != "-ERR recipient-denied-expired" {
						t.Fatalf("native guard accepted a receive timestamp before send: %s", reply)
					}
					if reply := q.api("poutine_callback_guard check-bridge " + q.request.Attempt); reply != "-ERR bridge-denied" {
						t.Fatalf("bridge check bypassed recipient admission: %s", reply)
					}
					if reply := q.api("poutine_callback_guard bridge " + q.request.Attempt + " ready"); reply != "-ERR bridge-denied" {
						t.Fatalf("native bridge request bypassed admission: %s", reply)
					}
				case "Agent BYE before admission":
					if err := q.agent.sip.TerminateConfirmed(q.ctx); err != nil {
						t.Fatal(err)
					}
					q.awaitBridgeTerminal(q.request.Agent)
					if !time.Now().Before(permit.due) {
						t.Fatal("Agent terminal control ran after the cutoff")
					}
					want = "-ERR recipient-denied-terminal"
				case "explicit revocation":
					if reply := q.api("poutine_callback_guard cancel " + q.request.Attempt); reply != "+OK cancelled" {
						t.Fatalf("explicit revocation failed: %s", reply)
					}
					want = "-ERR recipient-denied-terminal"
				case "expiry before admission":
					qaWait(t, q.ctx, time.Until(permit.due)+25*time.Millisecond)
					want = "-ERR recipient-denied-expired"
				case "committed admission reply lost":
					q.discardNativeAdmissionReply(admissionCommand)
					want = "native-admission-unknown"
					if reply := q.api(admissionCommand); reply != "-ERR recipient-denied-used" {
						t.Fatalf("an ambiguous admission could be granted again: %s", reply)
					}
					if reply := q.api("poutine_callback_guard bridge " + q.request.Attempt + " ready"); !strings.HasPrefix(reply, "-ERR") {
						t.Fatalf("native admission alone bridged an unanswered recipient: %s", reply)
					}
					return want
				}
				if reply := q.tryNativeAdmission(admissionCommand); reply == "+OK recipient-admitted" {
					return "accepted"
				} else {
					return reply
				}
			}
			if scenario == "accept and bridge" {
				unsent := qaCallbackSIPRequest{qaCallbackTransaction: qaCallbackTransaction{
					callID: q.request.Recipient, branch: "z9hG4bK-unsent", seq: 1}}
				unsent.wireHash[0] = 1
				if reply := q.api(q.nativeAdmissionCommand(unsent, time.Now())); reply != "-ERR recipient-denied-unsent" {
					t.Fatalf("native guard accepted an admission without a send: %s", reply)
				}
			}
			worker := qaStartCallbackWorker(t, q.ctx, q.directory, q.request, "dispatch")
			if scenario == "accept and bridge" {
				invite := q.invite()
				if reply := q.api(admissionCommand); reply != "-ERR recipient-denied-used" {
					t.Fatalf("exact native admission replay returned another grant: %s", reply)
				}
				media := q.recipient.media(t, q.ctx, invite, 99)
				q.recipient.reply(t, invite, 200)
				q.recipient.await(t, q.ctx, "ACK")
				q.await("native recipient park", func(event qaCallbackNative) bool {
					return event.kind == "CHANNEL_PARK" && q.nativeRecipient(event)
				})
				if err := worker.Wait(); err != nil {
					t.Fatal(err)
				}
				if reply := q.api("poutine_callback_guard bridge " + q.request.Attempt + " ready"); reply != "+OK bridge-queued" {
					t.Fatalf("could not queue the admitted bridge: %s", reply)
				}
				q.awaitGuardStatus("bridge-committed")
				q.verifyCommittedBridge(media)
				if err := q.agent.sip.TerminateConfirmed(q.ctx); err != nil {
					t.Fatal(err)
				}
				bye := q.recipient.await(t, q.ctx, "BYE")
				q.recipient.reply(t, bye, 200)
				q.hangupRecipient()
				q.countExactBridgeCommit()
				q.assertDialCount(1)
			} else {
				q.recipient.observe(t, 1550*time.Millisecond)
				status := "+OK recipient-revoked"
				if scenario == "committed admission reply lost" {
					status = "+OK recipient-admitted"
				} else if scenario == "expiry before admission" {
					status = "+OK recipient-pending"
				}
				if reply := q.api("poutine_callback_guard recipient-status " + q.request.Attempt); reply != status {
					t.Fatalf("unexpected native admission record: got %s, want %s", reply, status)
				}
				q.finishRecipientRejection(worker, scenario == "Agent BYE before admission")
			}
			if len(permit.decisions) == 0 || permit.decisions[0].reason != want {
				t.Fatalf("native admission did not produce %s: %+v", want, permit.decisions)
			}
			q.assertDrained()
			t.Logf("native initial recipient decision: %s", want)
		}) {
			return
		}
	}
}

func (q *qaCallbackTrial) tryNativeAdmission(command string) string {
	conn, reader, err := qaESL(q.ctx, q.password)
	if err != nil {
		return "native-admission-unknown"
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(250 * time.Millisecond)); err != nil {
		return "native-admission-unknown"
	}
	reply, err := boundedESLAPI(conn, reader, command)
	if err != nil {
		return "native-admission-unknown"
	}
	return reply
}

func (q *qaCallbackTrial) nativeAdmissionCommand(request qaCallbackSIPRequest, at time.Time) string {
	return fmt.Sprintf("poutine_callback_guard recipient-admit %s %s %s %s %d %d %s", q.request.Attempt,
		q.request.Core, request.callID, request.branch, request.seq, at.UnixMicro(), hex.EncodeToString(request.wireHash[:]))
}

func (q *qaCallbackTrial) discardNativeAdmissionReply(command string) {
	q.t.Helper()
	conn, _, err := qaESL(q.ctx, q.password)
	if err != nil {
		q.t.Fatal(err)
	}
	defer conn.Close()
	if _, err := io.WriteString(conn, "api "+command+"\n\n"); err != nil {
		q.t.Fatal(err)
	}
	until := time.Now().Add(time.Second)
	for time.Now().Before(until) {
		if q.api("poutine_callback_guard recipient-status "+q.request.Attempt) == "+OK recipient-admitted" {
			q.t.Log("independent native status confirmed admission while the endpoint left its reply unread")
			return
		}
		qaWait(q.t, q.ctx, 10*time.Millisecond)
	}
	q.t.Fatal("native admission did not commit in the lost result case")
}
