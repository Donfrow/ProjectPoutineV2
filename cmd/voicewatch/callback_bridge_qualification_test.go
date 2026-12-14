package main

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
)

func TestNativeCallbackBridgeQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_BRIDGE_QA") != "1" {
		t.Skip("requires the disposable patched callback bridge switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 72*time.Second)
	defer cancel()
	for index, scenario := range []string{"Agent native termination", "recipient native termination", "explicit cancel", "deadline with both legs live", "valid pair and replay"} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario, func(t *testing.T) {
			q := qaBuildCallbackTrial(t, ctx, password, 5078, 5072)
			if scenario == "deadline with both legs live" {
				q.request.Deadline = time.Now().Add(2200 * time.Millisecond).Round(0)
			}
			media := q.answerBridgeRecipient()
			q.rejectStockBridge(q.request.Agent, q.request.Recipient)
			q.rejectStockBridge(q.request.Recipient, q.request.Agent)
			q.rejectStockBridge(q.request.Agent, callerUUIDForNegative())
			if scenario == "valid pair and replay" {
				q.verifyUnrelatedLiveStation()
			}
			q.verifyNoBridgeMetadata()
			q.assertNoBridge()
			if reply := q.api("poutine_callback_guard bridge " + q.request.Attempt + " block"); reply != "+OK bridge-queued" {
				t.Fatalf("native bridge was not queued: %s", reply)
			}
			q.awaitGuardStatus("bridge-waiting")
			q.rejectStockBridge(q.request.Agent, q.request.Recipient)
			q.assertNoBridge()
			q.verifyBridgeSilence(media)
			want := "bridge-denied-terminal"
			switch scenario {
			case "Agent native termination":
				q.killBridgeLeg(q.request.Agent)
				q.awaitBridgeTerminal(q.request.Agent)
			case "recipient native termination":
				q.killBridgeLeg(q.request.Recipient)
				q.awaitBridgeTerminal(q.request.Recipient)
			case "explicit cancel":
				if reply := q.api("poutine_callback_guard cancel " + q.request.Attempt); reply != "+OK cancelled" {
					t.Fatalf("native cancel failed: %s", reply)
				}
			case "deadline with both legs live":
				want = "bridge-denied-expired"
				qaWait(t, q.ctx, time.Until(q.request.Deadline)+20*time.Millisecond)
				for _, leg := range []string{q.request.Agent, q.request.Recipient} {
					if q.api("uuid_exists "+leg) != "true" {
						t.Fatal("both SIP legs must be live when the expired bridge is released")
					}
				}
			case "valid pair and replay":
				want = "bridge-committed"
			}
			if reply := q.api("poutine_callback_guard release " + q.request.Attempt); reply != "+OK bridge-released" {
				t.Fatalf("native bridge barrier did not release: %s", reply)
			}
			q.awaitGuardStatus(want)
			if reply := q.api("poutine_callback_guard bridge " + q.request.Attempt + " ready"); reply != "-ERR bridge-already-requested" {
				t.Fatalf("native bridge replay did not retain the attempt fence: %s", reply)
			}
			if want == "bridge-committed" {
				q.verifyCommittedBridge(media)
			} else {
				q.verifyBridgeSilence(media)
				q.assertNoBridge()
				q.verifyNoBridgeMetadata()
				t.Logf("%s produced zero native bridge events and zero reciprocal PCMU", want)
			}
			if scenario == "Agent native termination" {
				if err := q.agent.sip.AwaitRemoteBye(q.ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				q.endAgent()
			}
			q.endBridgeRecipient()
			q.assertDialCount(1)
			q.assertDrained()
			if want == "bridge-committed" {
				q.countExactBridgeCommit()
			}
		}) {
			return
		}
	}
}

func (q *qaCallbackTrial) verifyUnrelatedLiveStation() {
	q.t.Helper()
	qaWait(q.t, q.ctx, 1100*time.Millisecond)
	code, digest := qaStationCode(q.t)
	station := qaOpenTransferLeg(q.t, q.ctx, localsip.Station, code, 98)
	park := q.await("unrelated live station", func(e qaCallbackNative) bool {
		return e.parked("voice-switch", "7004", eslStationID) && e.core == q.request.Core && e.digest == digest
	})
	q.rejectStockBridge(park.leg, q.request.Recipient)
	q.rejectStockBridge(q.request.Agent, park.leg)
	if err := station.sip.Terminate(q.ctx); err != nil {
		q.t.Fatal(err)
	}
	station.cancel()
}

func (q *qaCallbackTrial) verifyNoBridgeMetadata() {
	q.t.Helper()
	for _, leg := range []string{q.request.Agent, q.request.Recipient} {
		if q.api("uuid_exists "+leg) == "true" && eslUUID(q.api("uuid_getvar "+leg+" bridge_uuid")) {
			q.t.Fatalf("uncommitted bridge left a peer UUID on %s", leg)
		}
	}
}

func (q *qaCallbackTrial) answerBridgeRecipient() *qaTransferLeg {
	q.t.Helper()
	q.armGuard("ready")
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	invite := q.invite()
	media := q.recipient.media(q.t, q.ctx, invite, 99)
	q.recipient.reply(q.t, invite, 200)
	q.recipient.await(q.t, q.ctx, "ACK")
	q.await("exact native recipient answer", func(e qaCallbackNative) bool { return e.kind == "CHANNEL_ANSWER" && q.nativeRecipient(e) })
	q.await("exact native recipient park", func(e qaCallbackNative) bool { return e.kind == "CHANNEL_PARK" && q.nativeRecipient(e) })
	if err := worker.Wait(); err != nil {
		q.t.Fatal(err)
	}
	return media
}

func (q *qaCallbackTrial) rejectStockBridge(a, b string) {
	q.t.Helper()
	if reply := q.api("uuid_bridge " + a + " " + b); !strings.HasPrefix(reply, "-ERR") {
		q.t.Fatalf("stock bridge accepted a protected leg: %s", reply)
	}
}

func (q *qaCallbackTrial) awaitBridgeTerminal(leg string) {
	q.t.Helper()
	q.await("exact native terminal transition", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_HANGUP" && e.core == q.request.Core && e.leg == leg && e.attempt == q.request.Attempt
	})
}

func (q *qaCallbackTrial) endBridgeRecipient() {
	q.t.Helper()
	if q.api("uuid_exists "+q.request.Recipient) == "true" {
		q.api("uuid_kill " + q.request.Recipient + " NORMAL_CLEARING")
	}
	bye := q.recipient.await(q.t, q.ctx, "BYE")
	q.recipient.reply(q.t, bye, 200)
}

func (q *qaCallbackTrial) killBridgeLeg(leg string) {
	q.t.Helper()
	if reply := q.api("uuid_kill " + leg + " NORMAL_CLEARING"); !strings.HasPrefix(reply, "+OK") {
		q.t.Fatalf("exact native terminal command was refused: %s", reply)
	}
}

func (q *qaCallbackTrial) verifyBridgeSilence(media *qaTransferLeg) {
	q.t.Helper()
	until := time.Now().Add(200 * time.Millisecond)
	agent, recipient := make(chan int, 1), make(chan int, 1)
	go func() { agent <- q.agent.receive(until, media.seed) }()
	go func() { recipient <- media.receive(until, q.agent.seed) }()
	if a, b := <-agent, <-recipient; a != 0 || b != 0 {
		q.t.Fatalf("unauthorized peer media reached a SIP endpoint: Agent %d, recipient %d", a, b)
	}
}

func (q *qaCallbackTrial) verifyCommittedBridge(media *qaTransferLeg) {
	q.t.Helper()
	event := q.await("exact native bridge commitment", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_BRIDGE" && e.core == q.request.Core && e.first == q.request.Agent && e.second == q.request.Recipient
	})
	micros, err := strconv.ParseInt(event.bridgeCommitMicros, 10, 64)
	if err != nil || micros <= 0 || micros >= q.request.Deadline.UnixMicro() || event.bridgeCommit != q.request.Attempt {
		q.t.Fatalf("native bridge event lacked the original permit and cutoff proof: %s/%d", event.bridgeCommit, micros)
	}
	qaVerifyTransferMedia(q.t, q.ctx, q.agent, media)
	q.t.Log("one exact native bridge commitment carried 12 distinct peer PCMU frames in each direction")
}

func (q *qaCallbackTrial) countExactBridgeCommit() {
	q.t.Helper()
	for {
		select {
		case event, ok := <-q.events:
			if !ok {
				q.t.Fatal("native stream closed before commit count")
			}
			q.seen = append(q.seen, event)
		default:
			count := 0
			for _, event := range q.seen {
				if event.kind == "CHANNEL_BRIDGE" && event.core == q.request.Core &&
					event.first == q.request.Agent && event.second == q.request.Recipient && event.bridgeCommit == q.request.Attempt {
					count++
				}
			}
			if count != 1 {
				q.t.Fatalf("native exact bridge commits = %d, want 1", count)
			}
			return
		}
	}
}
