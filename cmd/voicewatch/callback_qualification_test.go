package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/voicewire"
)

const (
	qaCallbackMarker    = "poutine_callback_attempt"
	qaCallbackCallee    = "v2-callback-recipient"
	qaCallbackTestLimit = 72 * time.Second
)

func TestNativeCallbackQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_QA") != "1" {
		t.Skip("requires a disposable V2 callback switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	defer cancel()
	for _, scenario := range []struct {
		name string
		run  func(*qaCallbackTrial)
	}{
		{"bridge only after recipient answer", (*qaCallbackTrial).success},
		{"Agent cancellation before origination", (*qaCallbackTrial).cancelled},
		{"recipient no answer", (*qaCallbackTrial).noAnswer},
		{"late recipient answer", (*qaCallbackTrial).lateAnswer},
		{"lost ack and observer restart", (*qaCallbackTrial).restart},
		{"unobserved dispatch stays fenced", (*qaCallbackTrial).unknown},
	} {
		if !t.Run(scenario.name, func(t *testing.T) {
			trial := qaBuildCallbackTrial(t, ctx, password, 0, 5060)
			scenario.run(trial)
			trial.assertDrained()
		}) {
			return
		}
	}
}

type qaCallbackNative struct {
	qaNativeTransferEvent
	attempt, bridgeCommit, bridgeCommitMicros, bridgeGrant string
	sequence                                               uint64
	observedAt                                             time.Time
}

type qaCallbackTrial struct {
	t           *testing.T
	ctx         context.Context
	password    string
	directory   string
	events      <-chan qaCallbackNative
	seen        []qaCallbackNative
	recipient   *qaCallbackRecipient
	agent       *qaTransferLeg
	agentAnswer qaCallbackNative
	agentPark   qaCallbackNative
	request     qaCallbackRequest
}

func qaBuildCallbackTrial(t *testing.T, parent context.Context, password string, recipientPort, switchPort int) *qaCallbackTrial {
	t.Helper()
	return qaBuildCallbackTrialWithRecipient(t, parent, password, recipientPort, switchPort, nil)
}

func qaBuildCallbackTrialWithRecipient(t *testing.T, parent context.Context, password string, recipientPort, switchPort int,
	openReader func(*net.UDPConn) (qaReadCallbackDatagram, error)) *qaCallbackTrial {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	t.Cleanup(cancel)
	trial := &qaCallbackTrial{t: t, ctx: ctx, password: password, directory: t.TempDir()}
	trial.events = qaCallbackNativeEvents(t, ctx, password)
	trial.recipient = qaOpenCallbackRecipientWithReader(t, recipientPort, switchPort, openReader)
	code, digest := qaStationCode(t)
	trial.agent = qaOpenTransferLeg(t, ctx, localsip.Station, code, 61)
	trial.agentPark = trial.await("Agent station park", func(e qaCallbackNative) bool {
		return e.parked("voice-switch", "7004", eslStationID) && e.digest == digest
	})
	for _, event := range trial.seen {
		if event.kind == "CHANNEL_ANSWER" && event.leg == trial.agentPark.leg &&
			event.core == trial.agentPark.core && event.direction == "inbound" && event.marker == eslStationID {
			trial.agentAnswer = event
			break
		}
	}
	if trial.agentAnswer.at.IsZero() || trial.agentPark.at.Before(trial.agentAnswer.at) {
		t.Fatal("Agent native answer and park did not match the established station dialog")
	}
	trial.request = qaCallbackRequest{
		Attempt: qaCallbackUUID(t), Core: trial.agentPark.core, Agent: trial.agentPark.leg,
		Recipient: qaCallbackUUID(t), Port: trial.recipient.port(), Deadline: time.Now().Add(6 * time.Second).Round(0),
	}
	if reply := trial.api("uuid_setvar " + trial.request.Agent + " " + qaCallbackMarker + " " + trial.request.Attempt); reply != "+OK" {
		t.Fatalf("native Agent attempt binding failed: %q", reply)
	}
	return trial
}

func qaCallbackUUID(t *testing.T) string {
	t.Helper()
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		t.Fatal(err)
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", bytes[:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:])
}

func qaCallbackNativeEvents(t *testing.T, ctx context.Context, password string) <-chan qaCallbackNative {
	t.Helper()
	conn, reader, err := qaESL(ctx, password)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	const subscription = "event json CHANNEL_ANSWER CHANNEL_PARK CHANNEL_PROGRESS CHANNEL_PROGRESS_MEDIA CHANNEL_BRIDGE CHANNEL_HANGUP CHANNEL_HANGUP_COMPLETE\n\n"
	if eslCommand(conn, reader, subscription) != nil || conn.SetDeadline(time.Time{}) != nil {
		t.Fatal("could not subscribe to disposable callback events")
	}
	events := make(chan qaCallbackNative, 64)
	go func() {
		defer close(events)
		for {
			frame, err := readESLFrame(reader)
			if err != nil || frame.contentType != "text/event-json" {
				return
			}
			fields, err := eslEventFields(frame.body)
			if err != nil {
				return
			}
			var callback struct {
				Attempt      string `json:"variable_poutine_callback_attempt"`
				BridgeCommit string `json:"Poutine-Callback-Bridge-Commit"`
				BridgeMicros string `json:"Poutine-Callback-Bridge-Commit-UTC-Usec"`
				BridgeGrant  string `json:"Poutine-Callback-Bridge-Grant"`
				Sequence     string `json:"Event-Sequence"`
			}
			at, err := strconv.ParseInt(fields["Event-Date-Timestamp"], 10, 64)
			if err != nil || at <= 0 || !eslUUID(fields["Core-UUID"]) || json.Unmarshal(frame.body, &callback) != nil {
				return
			}
			digest, _ := voicewire.StationDigest(fields[stationHeader])
			sequence, _ := strconv.ParseUint(callback.Sequence, 10, 64)
			event := qaCallbackNative{
				qaNativeTransferEvent: qaNativeTransferEvent{
					kind: fields["Event-Name"], core: fields["Core-UUID"], leg: fields["Unique-ID"],
					first: fields["Bridge-A-Unique-ID"], second: fields["Bridge-B-Unique-ID"],
					context: fields["Caller-Context"], destination: fields["Caller-Destination-Number"],
					marker: fields["variable_poutine_voice_observer"], direction: fields["Call-Direction"],
					cause: fields["Hangup-Cause"], digest: digest, at: time.UnixMicro(at),
				},
				attempt: callback.Attempt, bridgeCommit: callback.BridgeCommit, bridgeCommitMicros: callback.BridgeMicros, bridgeGrant: callback.BridgeGrant,
				sequence: sequence, observedAt: time.Now(),
			}
			select {
			case events <- event:
			case <-ctx.Done():
				return
			}
		}
	}()
	return events
}

func (q *qaCallbackTrial) await(label string, matches func(qaCallbackNative) bool) qaCallbackNative {
	q.t.Helper()
	return q.awaitFor(label, 5*time.Second, matches)
}

func (q *qaCallbackTrial) awaitFor(label string, budget time.Duration, matches func(qaCallbackNative) bool) qaCallbackNative {
	q.t.Helper()
	for _, event := range q.seen {
		if matches(event) {
			return event
		}
	}
	wait, cancel := context.WithTimeout(q.ctx, budget)
	defer cancel()
	for {
		select {
		case <-wait.Done():
			q.t.Fatalf("missing %s; observed %s", label, q.timeline())
		case event, ok := <-q.events:
			if !ok {
				q.t.Fatalf("native event stream ended before %s", label)
			}
			q.seen = append(q.seen, event)
			if matches(event) {
				return event
			}
		}
	}
}

func (q *qaCallbackTrial) timeline() string {
	var items []string
	for _, event := range q.seen {
		items = append(items, fmt.Sprintf("%s(%s,%s,%s,%s)", event.kind, event.leg, event.marker, event.attempt, event.cause))
	}
	return strings.Join(items, " ")
}

func (q *qaCallbackTrial) nativeRecipient(event qaCallbackNative) bool {
	return event.core == q.request.Core && event.leg == q.request.Recipient &&
		event.attempt == q.request.Attempt && event.marker == qaCallbackCallee && event.direction == "outbound"
}

func (q *qaCallbackTrial) api(command string) string {
	q.t.Helper()
	conn, reader, err := qaESL(q.ctx, q.password)
	if err != nil {
		q.t.Fatal(err)
	}
	defer conn.Close()
	reply, err := boundedESLAPI(conn, reader, command)
	if err != nil {
		q.t.Fatalf("disposable switch API command failed: %v", err)
	}
	return reply
}

func (q *qaCallbackTrial) waitWorker(action string) {
	q.t.Helper()
	if err := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, action).Wait(); err != nil {
		q.t.Fatalf("observer %s failed: %v", action, err)
	}
}

func (q *qaCallbackTrial) fence(state string) {
	q.t.Helper()
	fence, err := qaReadCallbackFence(q.directory, q.request.Attempt)
	if err != nil || fence.State != state || !fence.Request.matches(q.request) {
		q.t.Fatalf("missing exact durable %s fence: %v", state, err)
	}
}

func (q *qaCallbackTrial) invite() qaCallbackSIPRequest {
	q.t.Helper()
	invite := q.associatedInvite()
	if !invite.at.Before(q.request.Deadline) {
		q.t.Fatal("recipient SIP INVITE arrived at or after the callback cutoff")
	}
	return invite
}

func (q *qaCallbackTrial) associatedInvite() qaCallbackSIPRequest {
	q.t.Helper()
	invite := q.recipient.await(q.t, q.ctx, "INVITE")
	if invite.callID != q.request.Recipient || invite.attempt != q.request.Attempt ||
		invite.at.Before(q.agentPark.at) || invite.at.Before(q.agentAnswer.at) {
		q.t.Fatalf("recipient SIP INVITE did not match exact callback attempt after confirmed Agent park")
	}
	q.t.Logf("attempt=%s core=%s Agent=%s recipient=%s confirmed Agent answer to first recipient INVITE=%s",
		q.request.Attempt, q.request.Core, q.request.Agent, q.request.Recipient,
		invite.at.Sub(q.agentAnswer.at).Round(time.Millisecond))
	return invite
}

func (q *qaCallbackTrial) endAgent() {
	q.t.Helper()
	if err := q.agent.sip.Terminate(q.ctx); err != nil {
		q.t.Fatalf("Agent did not close its original SIP dialog: %v", err)
	}
	q.agent.cancel()
	q.await("exact Agent hangup", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_HANGUP_COMPLETE" && e.core == q.request.Core &&
			e.leg == q.request.Agent && e.marker == eslStationID && e.attempt == q.request.Attempt
	})
}

func (q *qaCallbackTrial) hangupRecipient() qaCallbackNative {
	q.t.Helper()
	return q.await("exact recipient hangup", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_HANGUP_COMPLETE" && q.nativeRecipient(e)
	})
}

func (q *qaCallbackTrial) assertDialCount(want int) {
	q.t.Helper()
	q.recipient.observe(q.t, 250*time.Millisecond)
	unique, retransmissions := q.recipient.dialCounts()
	if unique != want {
		q.t.Fatalf("recipient unique INVITE transactions=%d, want %d", unique, want)
	}
	q.t.Logf("recipient unique INVITE transactions=%d retransmissions=%d", unique, retransmissions)
}

func (q *qaCallbackTrial) assertDrained() {
	q.t.Helper()
	until := time.Now().Add(time.Second)
	for {
		result := q.api("show channels count")
		if strings.Contains(result, "0 total.") {
			break
		}
		if !time.Now().Before(until) {
			q.t.Fatalf("disposable switch did not drain: %q", result)
		}
		qaWait(q.t, q.ctx, 25*time.Millisecond)
	}
	for _, leg := range []string{q.request.Agent, q.request.Recipient} {
		if value := q.api("uuid_exists " + leg); value != "false" {
			q.t.Fatalf("disposable native leg still exists: %s", leg)
		}
	}
}

func (q *qaCallbackTrial) assertNoBridge() {
	q.t.Helper()
	for {
		select {
		case event, ok := <-q.events:
			if !ok {
				q.t.Fatal("native event stream closed before zero-bridge assertion")
			}
			q.seen = append(q.seen, event)
		default:
			for _, event := range q.seen {
				if event.kind == "CHANNEL_BRIDGE" && event.core == q.request.Core &&
					(event.first == q.request.Agent || event.second == q.request.Agent ||
						event.first == q.request.Recipient || event.second == q.request.Recipient) {
					q.t.Fatalf("callback bridged without authority: %s", q.timeline())
				}
			}
			return
		}
	}
}

func (q *qaCallbackTrial) bridge(answer, park qaCallbackNative) bool {
	q.t.Helper()
	if answer.kind != "CHANNEL_ANSWER" || !q.nativeRecipient(answer) ||
		park.kind != "CHANNEL_PARK" || !q.nativeRecipient(park) ||
		answer.at.Before(q.agentPark.at) || !answer.at.Before(q.request.Deadline) ||
		park.at.Before(answer.at) || !time.Now().Before(q.request.Deadline) {
		return false
	}
	conn, reader, err := qaESL(q.ctx, q.password)
	if err != nil {
		q.t.Fatal(err)
	}
	defer conn.Close()
	if conn.SetDeadline(minTimeLimit(time.Now().Add(time.Second), q.request.Deadline)) != nil {
		return false
	}
	get := func(command string) string {
		value, err := boundedESLAPI(conn, reader, command)
		if err != nil {
			q.t.Fatalf("disposable switch bridge verification failed: %v", err)
		}
		return value
	}
	if get("global_getvar core_uuid") != q.request.Core {
		return false
	}
	for _, leg := range []struct{ id, marker string }{
		{q.request.Agent, eslStationID}, {q.request.Recipient, qaCallbackCallee},
	} {
		if get("uuid_exists "+leg.id) != "true" ||
			get("uuid_getvar "+leg.id+" poutine_voice_observer") != leg.marker ||
			get("uuid_getvar "+leg.id+" "+qaCallbackMarker) != q.request.Attempt ||
			!qaCallbackAnswered(conn, reader, leg.id) ||
			eslUUID(get("uuid_getvar "+leg.id+" bridge_uuid")) {
			return false
		}
	}
	if q.recipient.switchPort == 5072 && get("poutine_callback_guard check-bridge "+q.request.Attempt) != "+OK bridge-allowed" {
		return false
	}
	return time.Now().Before(q.request.Deadline) &&
		strings.HasPrefix(get("uuid_bridge "+q.request.Agent+" "+q.request.Recipient), "+OK")
}

func (q *qaCallbackTrial) success() {
	q.successAfterDispatch(nil)
}

func (q *qaCallbackTrial) successAfterDispatch(afterDispatch func()) {
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	if afterDispatch != nil {
		afterDispatch()
	}
	invite := q.invite()
	q.waitWorker("dispatch")
	media := q.recipient.media(q.t, q.ctx, invite, 62)
	q.recipient.reply(q.t, invite, 183)
	q.await("recipient provisional media", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_PROGRESS_MEDIA" && q.nativeRecipient(e)
	})
	if q.bridge(qaCallbackNative{}, qaCallbackNative{}) {
		q.t.Fatal("a bridge proceeded without native recipient answer")
	}
	quietUntil := time.Now().Add(350 * time.Millisecond)
	atAgent, atRecipient := make(chan int, 1), make(chan int, 1)
	go func() { atAgent <- q.agent.receive(quietUntil, media.seed) }()
	go func() { atRecipient <- media.receive(quietUntil, q.agent.seed) }()
	if heardByAgent, heardByRecipient := <-atAgent, <-atRecipient; heardByAgent != 0 || heardByRecipient != 0 {
		q.t.Fatalf("peer RTP arrived before recipient answer: Agent=%d recipient=%d", heardByAgent, heardByRecipient)
	}
	q.assertNoBridge()
	q.recipient.reply(q.t, invite, 200)
	q.recipient.await(q.t, q.ctx, "ACK")
	answer := q.await("recipient native answer", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_ANSWER" && q.nativeRecipient(e)
	})
	park := q.await("recipient native park", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_PARK" && q.nativeRecipient(e)
	})
	if err := worker.Wait(); err != nil {
		q.t.Fatal(err)
	}
	q.fence("claimed")
	if !q.bridge(answer, park) {
		q.t.Fatal("native bridge was rejected for the verified answered Agent and recipient")
	}
	bridge := q.await("exact callback pair bridge", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_BRIDGE" && e.core == q.request.Core &&
			e.first == q.request.Agent && e.second == q.request.Recipient
	})
	if bridge.at.Before(answer.at) ||
		q.api("uuid_getvar "+q.request.Agent+" bridge_uuid") != q.request.Recipient ||
		q.api("uuid_getvar "+q.request.Recipient+" bridge_uuid") != q.request.Agent {
		q.t.Fatal("native bridge did not prove reciprocal linkage after recipient answer")
	}
	qaVerifyTransferMedia(q.t, q.ctx, q.agent, media)
	q.t.Logf("zero peer PCMU before answer, 12 distinct peer PCMU frames each way after exact bridge, answer to bridge=%s",
		bridge.at.Sub(answer.at).Round(time.Millisecond))
	q.endAgent()
	bye := q.recipient.await(q.t, q.ctx, "BYE")
	q.recipient.reply(q.t, bye, 200)
	q.hangupRecipient()
	q.waitWorker("dispatch")
	changed := q.request
	changed.Recipient = qaCallbackUUID(q.t)
	if err, ok := qaStartCallbackWorker(q.t, q.ctx, q.directory, changed, "dispatch").Wait().(*exec.ExitError); !ok || err.ExitCode() != 2 {
		q.t.Fatal("changed callback delivery was not rejected at its existing dispatch fence")
	}
	q.fence("claimed")
	q.assertDialCount(1)
}

func (q *qaCallbackTrial) cancelled() {
	q.endAgent()
	q.waitWorker("cancel")
	q.fence("cancelled")
	q.waitWorker("dispatch")
	remaining := time.Until(q.request.Deadline)
	if remaining > 0 {
		q.recipient.observe(q.t, remaining)
	}
	q.assertDialCount(0)
	q.assertNoBridge()
	q.t.Log("verified Agent BYE, durable cancellation, and zero recipient INVITEs through original deadline")
}

func (q *qaCallbackTrial) noAnswer() {
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	invite := q.invite()
	q.recipient.reply(q.t, invite, 180)
	cancel := q.recipient.await(q.t, q.ctx, "CANCEL")
	q.recipient.reply(q.t, cancel, 200)
	q.recipient.reply(q.t, invite, 487)
	q.recipient.await(q.t, q.ctx, "ACK")
	end := q.hangupRecipient()
	if end.cause != "NO_ANSWER" && end.cause != "ALLOTTED_TIMEOUT" {
		q.t.Fatalf("native unanswered recipient produced unexpected cause %s", end.cause)
	}
	if err := worker.Wait(); err != nil {
		q.t.Fatal(err)
	}
	q.endAgent()
	q.waitWorker("dispatch")
	q.assertDialCount(1)
	q.assertNoBridge()
	q.t.Logf("recipient rang then matched native CANCEL and SIP 487, cause=%s elapsed=%s",
		end.cause, end.at.Sub(invite.at).Round(time.Millisecond))
}

func (q *qaCallbackTrial) lateAnswer() {
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	invite := q.invite()
	q.recipient.media(q.t, q.ctx, invite, 63)
	q.recipient.reply(q.t, invite, 180)
	cancel := q.recipient.await(q.t, q.ctx, "CANCEL")
	q.recipient.reply(q.t, cancel, 200)
	q.recipient.reply(q.t, invite, 200)
	ack := q.recipient.await(q.t, q.ctx, "ACK")
	bye := q.recipient.await(q.t, q.ctx, "BYE")
	q.recipient.reply(q.t, bye, 200)
	q.hangupRecipient()
	if err := worker.Wait(); err != nil {
		q.t.Fatal(err)
	}
	q.assertNoBridge()
	var answer, park qaCallbackNative
	for _, event := range q.seen {
		if !q.nativeRecipient(event) {
			continue
		}
		switch event.kind {
		case "CHANNEL_ANSWER":
			answer = event
		case "CHANNEL_PARK":
			park = event
		}
	}
	if q.bridge(answer, park) {
		q.t.Fatal("late recipient answer authorized a callback bridge")
	}
	q.endAgent()
	q.waitWorker("dispatch")
	q.assertDialCount(1)
	q.assertNoBridge()
	q.t.Logf("late 200 after native CANCEL got matched ACK/BYE, CANCEL to ACK=%s",
		ack.at.Sub(cancel.at).Round(time.Millisecond))
}

func (q *qaCallbackTrial) restart() {
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "dispatch")
	invite := q.invite()
	q.recipient.reply(q.t, invite, 180)
	q.fence("claimed")
	if err := worker.Process.Kill(); err != nil {
		q.t.Fatalf("could not interrupt the unresolved observer command: %v", err)
	}
	if err := worker.Wait(); err == nil {
		q.t.Fatal("observer exited normally before the lost acknowledgement drill")
	}
	q.waitWorker("dispatch")
	q.fence("claimed")
	q.recipient.media(q.t, q.ctx, invite, 64)
	q.recipient.reply(q.t, invite, 200)
	q.recipient.await(q.t, q.ctx, "ACK")
	answer := q.await("recipient answer after observer restart", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_ANSWER" && q.nativeRecipient(e)
	})
	q.await("recipient park after observer restart", func(e qaCallbackNative) bool {
		return e.kind == "CHANNEL_PARK" && q.nativeRecipient(e)
	})
	bye := q.recipient.await(q.t, q.ctx, "BYE")
	q.recipient.reply(q.t, bye, 200)
	end := q.hangupRecipient()
	if end.at.Sub(answer.at) > 9*time.Second {
		q.t.Fatalf("recipient native hangup exceeded its cap: %s", end.at.Sub(answer.at))
	}
	q.endAgent()
	q.waitWorker("dispatch")
	q.assertDialCount(1)
	q.assertNoBridge()
	q.t.Logf("lost command acknowledgement reconciled by exact native answer, terminal and SIP dialog on original switch; recipient native cap elapsed=%s",
		end.at.Sub(answer.at).Round(time.Millisecond))
}

func (q *qaCallbackTrial) unknown() {
	worker := qaStartCallbackWorker(q.t, q.ctx, q.directory, q.request, "pause-before-write")
	for {
		if fence, err := qaReadCallbackFence(q.directory, q.request.Attempt); err == nil && fence.State == "claimed" {
			break
		}
		if !time.Now().Before(q.request.Deadline) {
			q.t.Fatal("observer did not commit its claim before the injected pause")
		}
		qaWait(q.t, q.ctx, 20*time.Millisecond)
	}
	if err := worker.Process.Kill(); err != nil {
		q.t.Fatalf("could not stop the observer before its native write: %v", err)
	}
	if err := worker.Wait(); err == nil {
		q.t.Fatal("paused observer exited normally")
	}
	q.waitWorker("dispatch")
	q.fence("claimed")
	if remaining := time.Until(q.request.Deadline); remaining > 0 {
		q.recipient.observe(q.t, remaining)
	}
	q.waitWorker("dispatch")
	q.fence("claimed")
	q.endAgent()
	q.assertDialCount(0)
	q.assertNoBridge()
	q.t.Log("independent recipient saw zero INVITEs; restarted observer retained the unresolved claim before and after deadline")
}
