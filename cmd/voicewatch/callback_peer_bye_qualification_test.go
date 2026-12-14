package main

import (
	"context"
	"os"
	"testing"
	"time"
)

func TestNativeCallbackPeerByeQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_PEER_BYE_QA") != "1" {
		t.Skip("requires the disposable callback peer BYE switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !t.Run("matched peer BYE wins before native commitment", func(t *testing.T) {
		q := qaBuildCallbackTrial(t, ctx, password, 5078, 5072)
		media := q.answerBridgeRecipient()
		if reply := q.api("poutine_callback_guard bridge " + q.request.Attempt + " peer-block"); reply != "+OK bridge-queued" {
			t.Fatalf("peer barrier bridge was not queued: %s", reply)
		}
		q.awaitGuardStatus("bridge-peer-waiting")
		if err := q.agent.sip.TerminateConfirmed(q.ctx); err != nil {
			t.Fatal(err)
		}
		q.awaitBridgeTerminal(q.request.Agent)
		q.awaitGuardStatus("bridge-peer-waiting")
		if reply := q.api("poutine_callback_guard release " + q.request.Attempt); reply != "+OK bridge-released" {
			t.Fatalf("native peer barrier did not release: %s", reply)
		}
		q.awaitGuardStatus("bridge-denied-terminal")
		q.verifyBridgeSilence(media)
		q.assertNoBridge()
		q.verifyNoBridgeMetadata()
		q.endBridgeRecipient()
		q.assertDialCount(1)
		q.assertDrained()
		t.Log("the Agent's own BYE received a matched 200 and terminated its native leg before release; zero bridge events or peer PCMU")
	}) {
		return
	}
	qaWait(t, ctx, 1100*time.Millisecond)
	t.Run("matched peer BYE tears down one confirmed bridge", func(t *testing.T) {
		q := qaBuildCallbackTrial(t, ctx, password, 5078, 5072)
		media := q.answerBridgeRecipient()
		if reply := q.api("poutine_callback_guard bridge " + q.request.Attempt + " ready"); reply != "+OK bridge-queued" {
			t.Fatalf("native bridge was not queued: %s", reply)
		}
		q.awaitGuardStatus("bridge-committed")
		q.verifyCommittedBridge(media)
		if err := q.agent.sip.TerminateConfirmed(q.ctx); err != nil {
			t.Fatal(err)
		}
		q.awaitBridgeTerminal(q.request.Agent)
		bye := q.recipient.await(t, q.ctx, "BYE")
		q.recipient.reply(t, bye, 200)
		q.hangupRecipient()
		q.assertDialCount(1)
		q.assertDrained()
		q.countExactBridgeCommit()
		t.Log("one exact commitment and two-way PCMU preceded the matched Agent BYE and native recipient teardown")
	})
}
