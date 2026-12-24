//go:build linux && securepauseqa

package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/voicemailreturn"
)

// Only run inside the private switch pod. The recipient is a newly bound SIP
// socket in this network namespace, never the sender address from a message.
func TestNativeVoicemailReturnQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_SECURE_PAUSE_QA") != "1" {
		t.Skip("requires disposable switch")
	}
	password := os.Getenv("V2_VOICE_SECURE_PAUSE_QA_PASSWORD")
	if !eslValidPassword(password) || os.Geteuid() != 65532 {
		t.Fatal("invalid disposable switch identity")
	}
	for _, mode := range []string{"no-answer", "late-answer", "station-timeout", "answered"} {
		if !t.Run(mode, func(t *testing.T) {
			qualifyVoicemailReturn(t, password, mode)
		}) {
			return
		}
	}
	t.Log("VOICEMAIL_RETURN_RECIPIENT_FIRST_VERIFIED")
}

func qualifyVoicemailReturn(t *testing.T, password, mode string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	t.Cleanup(cancel)
	qaWait(t, ctx, 1100*time.Millisecond) // two sessions per second on this switch
	q := &qaCallbackTrial{t: t, ctx: ctx, password: password,
		recipient: qaOpenCallbackRecipientWithReader(t, 0, 5060, nil),
		events:    qaCallbackNativeEvents(t, ctx, password)}
	attempt, leg := qaCallbackUUID(t), qaCallbackUUID(t)
	a := voicemailreturn.Assignment{Tenant: qaCallbackUUID(t), Interaction: qaCallbackUUID(t),
		Archive: qaCallbackUUID(t), Queue: qaCallbackUUID(t), Agent: qaCallbackUUID(t),
		Session: qaCallbackUUID(t), Acceptance: qaCallbackUUID(t)}
	archive := voicemailreturn.Archive{Assignment: a, Finalized: true, Assigned: true, ActiveSession: true,
		Expires: time.Now().Add(time.Minute), Recipient: qaCallbackUUID(t)}
	owner := voicemailreturn.Owner{Directory: t.TempDir(), Now: time.Now,
		Resolve: func(voicemailreturn.Assignment) (voicemailreturn.Archive, error) { return archive, nil }}
	pair := voicemailreturn.Pair{Attempt: attempt, RecipientLeg: leg}
	claim, err := owner.Claim(a, pair)
	if err != nil || claim.Recipient != archive.Recipient || claim.Pair != pair {
		t.Fatal("missing exact recipient dial permit")
	}
	if _, err := owner.Claim(a, pair); err == nil {
		t.Fatal("replayed voicemail acceptance authorized another dial")
	}
	observe := func(state, agentLeg string) {
		t.Helper()
		if err := owner.Observe(a, pair, state, agentLeg); err != nil {
			t.Fatalf("could not record native %s", state)
		}
		if entry, err := owner.Status(a, pair); err != nil || entry.State != state || entry.AgentLeg != agentLeg {
			t.Fatalf("unconfirmed native %s", state)
		}
	}
	q.request.Attempt, q.request.Recipient = attempt, leg
	q.request.Agent = qaCallbackUUID(t) // absent station for the no-answer case
	const marker = "v2-voicemail-return"
	dial := fmt.Sprintf("originate {origination_uuid=%s,sip_invite_call_id=%s,sip_h_X-Poutine-Callback-Attempt=%s,"+
		"poutine_callback_attempt=%s,poutine_voice_observer=%s,ignore_early_media=true,"+
		"originate_timeout=2,leg_timeout=2,park_timeout=6:ALLOTTED_TIMEOUT,hangup_after_bridge=true,"+
		"absolute_codec_string=PCMU}sofia/voice-switch/sip:recipient@127.0.0.1:%d &park()",
		leg, leg, attempt, attempt, marker, q.recipient.port())
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	result := make(chan string, 1)
	if !time.Now().Before(claim.Deadline) {
		t.Fatal("expired voicemail permit")
	}
	go func() {
		reply, err := boundedESLAPI(conn, reader, dial)
		if err != nil {
			reply = ""
		}
		result <- reply
	}()
	invite := q.recipient.await(t, ctx, "INVITE")
	if invite.callID != leg || invite.attempt != attempt {
		t.Fatal("wrong recipient attempt")
	}
	q.recipient.reply(t, invite, 180)
	exact := func(e qaCallbackNative) bool {
		return e.leg == leg && e.attempt == attempt && e.direction == "outbound" && e.marker == marker
	}
	if mode == "no-answer" || mode == "late-answer" {
		abort := q.recipient.await(t, ctx, "CANCEL")
		q.recipient.reply(t, abort, 200)
		if mode == "late-answer" {
			q.recipient.reply(t, invite, 200)
			q.recipient.await(t, ctx, "ACK")
			q.recipient.reply(t, q.recipient.await(t, ctx, "BYE"), 200)
		} else {
			q.recipient.reply(t, invite, 487)
			q.recipient.await(t, ctx, "ACK")
		}
		if !strings.HasPrefix(<-result, "-ERR") || abort.at.Sub(invite.at) > 4*time.Second {
			t.Fatal("recipient dial did not terminate within budget")
		}
		terminal := q.await("recipient no-answer terminal", func(e qaCallbackNative) bool { return exact(e) && e.kind == "CHANNEL_HANGUP_COMPLETE" })
		q.assertDialCount(1)
		q.assertDrained()
		q.request.Core = terminal.core
		q.assertNoBridge()
		for _, e := range q.seen {
			if (mode == "no-answer" && e.kind == "CHANNEL_ANSWER") || e.marker == eslStationID || e.kind == "CHANNEL_BRIDGE" {
				t.Fatal("cancelled return admitted an unexpected answer, station or bridge")
			}
		}
		observe("no-answer", "")
		return
	}
	media := q.recipient.media(t, ctx, invite, 99)
	q.recipient.reply(t, invite, 200)
	q.recipient.await(t, ctx, "ACK")
	if <-result != "+OK "+leg {
		t.Fatal("native dial not acknowledged for exact recipient")
	}
	answer := q.await("recipient answer", func(e qaCallbackNative) bool { return exact(e) && e.kind == "CHANNEL_ANSWER" })
	parked := q.await("recipient park", func(e qaCallbackNative) bool { return exact(e) && e.core == answer.core && e.kind == "CHANNEL_PARK" })
	// The Agent cannot attach until the recipient has answered and parked.
	observe("waiting", "")
	if !strings.HasPrefix(q.api("uuid_broadcast "+leg+" playback::"+workflowTone+" aleg"), "+OK") {
		t.Fatal("recipient wait treatment rejected")
	}
	cue, stopCue := context.WithTimeout(ctx, time.Second)
	defer stopCue()
	if !qaHearVoicemailCue(media.rtp, media.peer, cue) {
		t.Fatal("recipient did not hear waiting tone before Agent arrival")
	}
	if mode == "station-timeout" {
		wait, err := owner.Status(a, pair)
		if err != nil || wait.State != "waiting" {
			t.Fatal("missing pending station")
		}
		for time.Until(wait.Deadline) > time.Second {
			qaWait(t, ctx, 800*time.Millisecond)
			if !strings.HasPrefix(q.api("uuid_broadcast "+leg+" playback::"+workflowTone+" aleg"), "+OK") {
				t.Fatal("waiting treatment stopped early")
			}
		}
		qaWait(t, ctx, time.Until(wait.Deadline))
		if owner.Observe(a, pair, "joining", qaCallbackUUID(t)) == nil {
			t.Fatal("admitted late station")
		}
		q.endBridgeRecipient()
		end := q.await("unpaired recipient terminal", func(e qaCallbackNative) bool {
			return exact(e) && e.core == answer.core && e.kind == "CHANNEL_HANGUP_COMPLETE"
		})
		if end.at.Sub(answer.at) > 6*time.Second {
			t.Fatal("recipient exceeded teardown bound")
		}
		q.request.Core = answer.core
		q.assertDialCount(1)
		q.assertDrained()
		q.assertNoBridge()
		observe("drained", "")
		return
	}
	qaWait(t, ctx, time.Second)
	code, digest := qaStationCode(t)
	station := qaOpenTransferLeg(t, ctx, localsip.Station, code, 61)
	agent := q.await("accepted station", func(e qaCallbackNative) bool {
		return e.parked("voice-switch", "7004", eslStationID) && e.core == answer.core && e.digest == digest
	})
	q.request.Agent = agent.leg
	until := answer.at.Add(5 * time.Second)
	if agent.leg == leg || agent.at.Before(parked.at) || !time.Now().Before(until) {
		t.Fatal("station outside recipient wait")
	}
	observe("joining", agent.leg)
	qaBridgeTransferLegs(t, ctx, password, leg, agent.leg, marker)
	bridge := q.await("exact voicemail return bridge", func(e qaCallbackNative) bool {
		return e.bridge(parked.qaNativeTransferEvent, agent.qaNativeTransferEvent)
	})
	if !bridge.at.Before(until) || bridge.at.Before(agent.at) {
		t.Fatal("bridge outside recipient wait")
	}
	observe("connected", agent.leg)
	qaVerifyTransferMedia(t, ctx, media, station)
	if err := station.sip.TerminateConfirmed(ctx); err != nil {
		t.Fatal(err)
	}
	q.endBridgeRecipient()
	q.await("recipient terminal", func(e qaCallbackNative) bool {
		return exact(e) && e.core == answer.core && e.kind == "CHANNEL_HANGUP_COMPLETE"
	})
	q.await("station terminal", func(e qaCallbackNative) bool {
		return e.leg == agent.leg && e.core == answer.core && e.kind == "CHANNEL_HANGUP_COMPLETE"
	})
	q.assertDialCount(1)
	q.assertDrained()
	observe("drained", agent.leg)
}
