//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
)

const (
	protectedRecipientPort       = 5078
	protectedRecipientSwitchPort = 5072
	protectedRecipientProfile    = "voice-callback-guard"
)

type protectedRecipientTrial struct {
	*qaCallbackTrial
	station        *stationQualification
	permit         stationPermitWitness
	status         stationGuardStatus
	dialog         *localsip.Dialog
	agentRTP       *net.UDPConn
	agentMediaPort int
	parkSequence   uint64
	awaitRemoteBYE bool
	dialogClosed   bool
	stationClosed  bool
}

func TestNativeCallbackStationComposedSIP(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_RECIPIENT_QA") != "1" {
		t.Skip("requires the exact composed V2 loopback profiles in a disposable switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(t.Context(), qaCallbackTestLimit)
	defer cancel()
	if !t.Run("unsolicited Station and recipient profile INVITEs fail closed", func(t *testing.T) {
		station := newStationQualification(t, ctx)
		for _, dial := range []struct{ port, extension int }{{stationQualificationPort, 7004}, {protectedRecipientSwitchPort, 7006}} {
			request := newStationDialog(t, dial.port, "")
			request.target = fmt.Sprintf("sip:%d@127.0.0.1:%d", dial.extension, dial.port)
			request.to = "<" + request.target + ">"
			station.writeSIP(t, request, request.invite())
			reply := station.final(t, request, "INVITE", request.branch, 1, 1200*time.Millisecond)
			silentRecipient := dial.port == protectedRecipientSwitchPort && reply.code == 0
			if !silentRecipient && (reply.code < 400 || reply.code > 699 || reply.body != "") {
				t.Fatalf("unsolicited private UDP port %d did not fail closed without SDP (SIP %d)", dial.port, reply.code)
			}
			if silentRecipient {
				t.Log("unsolicited recipient profile produced no SIP reply in the observation window")
			} else {
				t.Logf("unsolicited private UDP port %d returned matched SIP %d without SDP", dial.port, reply.code)
				station.writeSIP(t, request, request.request("ACK", request.target, request.branch, reply.to, 1, "", ""))
			}
			station.assertNoAnswerEvents(t, strings.Repeat("f", 64), 100*time.Millisecond)
			station.assertNoRTP(t)
		}
		if channels := strings.TrimSpace(station.api(t, "show channels count")); channels != "0 total." {
			t.Fatal("unsolicited private SIP left a native channel")
		}
	}) {
		return
	}
	// Leave a full rate interval between unsolicited traffic and the two
	// authorized legs that the installed FreeSWITCH rate gate permits.
	qaWait(t, ctx, 1100*time.Millisecond)
	t.Run("signed Station permit and exact outgoing recipient profile", func(t *testing.T) {
		trial := openProtectedRecipientTrial(t, ctx, password, 6*time.Second)
		trial.admit()
		trial.closeStation()
		trial.assertDrained()
		trial.assertNoBridge()
	})
}

func TestNativeCallbackStationRecipientQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_RECIPIENT_QA") != "1" {
		t.Skip("requires both protected V2 loopback profiles in the disposable switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(t.Context(), qaCallbackTestLimit)
	defer cancel()

	for index, scenario := range []struct {
		name string
		ttl  time.Duration
		run  func(*protectedRecipientTrial)
	}{
		{"wrong signed scope and legacy marker bypass", 6 * time.Second, (*protectedRecipientTrial).rejectWrongStation},
		{"one exact admission and no bridge", 6 * time.Second, (*protectedRecipientTrial).admit},
		{"signed revoke before send", 6 * time.Second, (*protectedRecipientTrial).revokeBeforeSend},
		{"signed revoke after wire arrival before admission", 6 * time.Second, (*protectedRecipientTrial).revokeAfterSend},
		{"native Agent BYE after wire arrival before admission", 6 * time.Second, (*protectedRecipientTrial).agentByeAfterSend},
		{"signed retirement after wire arrival before admission", 6 * time.Second, (*protectedRecipientTrial).retireAfterSend},
		{"original deadline elapsed before admission", 1800 * time.Millisecond, (*protectedRecipientTrial).expireAfterSend},
		{"lost admission response stays fenced", 6 * time.Second, (*protectedRecipientTrial).loseAdmissionReply},
	} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario.name, func(t *testing.T) {
			trial := openProtectedRecipientTrial(t, ctx, password, scenario.ttl)
			scenario.run(trial)
			trial.closeStation()
			trial.assertDrained()
			trial.assertNoBridge()
		}) {
			return
		}
	}
}

func openProtectedRecipientTrial(t *testing.T, parent context.Context, password string, ttl time.Duration) *protectedRecipientTrial {
	t.Helper()
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	t.Cleanup(cancel)
	return openPreparedProtectedRecipientTrial(t, ctx, password, ttl, nil)
}

func openPreparedProtectedRecipientTrial(t *testing.T, ctx context.Context, password string, ttl time.Duration,
	beforeArm func(*stationQualification, string, string) stationPermitWitness) *protectedRecipientTrial {
	t.Helper()
	return openModeProtectedRecipientTrial(t, ctx, password, ttl, "ready", beforeArm)
}

func openModeProtectedRecipientTrial(t *testing.T, ctx context.Context, password string, ttl time.Duration, mode string,
	beforeArm func(*stationQualification, string, string) stationPermitWitness) *protectedRecipientTrial {
	t.Helper()
	station := openStationControl(t, ctx)
	base := &qaCallbackTrial{t: t, ctx: ctx, password: password,
		events:    qaCallbackNativeEvents(t, ctx, password),
		recipient: qaOpenCallbackRecipientWithReader(t, protectedRecipientPort, protectedRecipientSwitchPort, qaKernelTimestampReader)}
	generation := stationPermitWitness{generation: qaCallbackUUID(t)}
	recipient := qaCallbackUUID(t)
	var permit stationPermitWitness
	if beforeArm != nil {
		permit = beforeArm(station, generation.generation, recipient)
	}

	station.requireOK(t, station.control(t, "open", station.boot, generation, "-"))
	t.Cleanup(func() { station.requireOK(t, station.control(t, "retire", station.boot, generation, "-")) })
	rtp, err := net.ListenUDP("udp4", stationLoopback(stationWitnessRTPPort))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rtp.Close() })
	if beforeArm == nil {
		permit = station.arm(t, generation.generation, ttl, mode)
	} else {
		station.requireOK(t, station.control(t, "arm", station.boot, permit, mode))
	}
	if reply := station.api(t, signedStationRecipientJoin(station, station.boot, permit, recipient)); !strings.HasPrefix(reply, "-ERR ") {
		t.Fatalf("station join succeeded before the native Answer and Park: %s", reply)
	}
	dialog, err := localsip.NewProtectedStationDialog(permit.generation, permit.attempt, permit.raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		dialog.Cleanup(ctx)
		if err := dialog.CloseProtectedStation(); err != nil {
			t.Error(err)
		}
	})
	peerPort, err := dialog.Establish(ctx, stationWitnessRTPPort)
	if err != nil {
		t.Fatalf("establish protected Agent station: %v", err)
	}
	status := station.awaitState(t, permit, "committed", time.Second)
	if status.channel == "" || status.commit.IsZero() || !status.commit.Before(permit.cutoff) {
		t.Fatal("shared client did not reach a timely protected commitment")
	}
	station.requirePositiveEvents(t, permit, status)
	base.request = qaCallbackRequest{Attempt: permit.attempt, Core: station.boot, Agent: status.channel,
		Recipient: recipient, Port: protectedRecipientPort, Deadline: permit.cutoff}
	for _, want := range []string{"CHANNEL_ANSWER", "CHANNEL_PARK"} {
		event := base.await(want+" for the exact protected station", func(event qaCallbackNative) bool {
			return event.kind == want && event.core == station.boot && event.leg == status.channel &&
				event.context == "voice-callback-station" && event.direction == "inbound"
		})
		if want == "CHANNEL_ANSWER" {
			base.agentAnswer = event
		} else {
			base.agentPark = event
		}
	}
	return &protectedRecipientTrial{qaCallbackTrial: base, station: station, permit: permit, status: status, dialog: dialog,
		agentRTP: rtp, agentMediaPort: peerPort}
}

func signedStationRecipientJoin(station *stationQualification, boot string, permit stationPermitWitness, recipient string) string {
	return signedStationJoin(station, "join", boot, permit, recipient)
}

func signedStationJoin(station *stationQualification, verb, boot string, permit stationPermitWitness, recipient string) string {
	args := strings.Join([]string{verb, boot, station.runtime, permit.generation, permit.attempt, permit.digest,
		strconv.FormatInt(permit.cutoff.UnixMicro(), 10), recipient}, " ")
	mac := hmac.New(sha256.New, station.key)
	_, _ = mac.Write([]byte("station-v2 " + args))
	return "poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))
}

func (q *protectedRecipientTrial) join() {
	q.joinMode("join")
}

func (q *protectedRecipientTrial) joinMode(verb string) {
	q.t.Helper()
	command := signedStationJoin(q.station, verb, q.station.boot, q.permit, q.request.Recipient)
	if reply := q.api(command); reply != "+OK station-ok" {
		q.t.Fatalf("exact committed station join failed: %s", reply)
	}
	if reply := q.api(command); reply != "-ERR station-used" {
		q.t.Fatalf("exact joined station registered a second native recipient permit: %s", reply)
	}
	changed := signedStationJoin(q.station, verb, q.station.boot, q.permit, qaCallbackUUID(q.t))
	if reply := q.api(changed); !strings.HasPrefix(reply, "-ERR ") {
		q.t.Fatalf("joined station switched to a different recipient: %s", reply)
	}
}

func (q *protectedRecipientTrial) rejectWrongStation() {
	q.t.Helper()
	wrongCutoff, wrongGeneration, wrongAttempt, wrongDigest := q.permit, q.permit, q.permit, q.permit
	wrongCutoff.cutoff = wrongCutoff.cutoff.Add(time.Microsecond)
	wrongGeneration.generation = qaCallbackUUID(q.t)
	wrongAttempt.attempt = qaCallbackUUID(q.t)
	wrongDigest.digest = strings.Repeat("a", sha256.Size*2)
	for _, candidate := range []stationPermitWitness{wrongCutoff, wrongGeneration, wrongAttempt, wrongDigest} {
		if reply := q.api(signedStationRecipientJoin(q.station, q.station.boot, candidate, q.request.Recipient)); !strings.HasPrefix(reply, "-ERR ") {
			q.t.Fatalf("station join accepted changed signed scope: %s", reply)
		}
	}
	if reply := q.api(signedStationRecipientJoin(q.station, qaCallbackUUID(q.t), q.permit, q.request.Recipient)); !strings.HasPrefix(reply, "-ERR ") {
		q.t.Fatalf("station join accepted a different boot: %s", reply)
	}

	// Set old qualification markers on this exact protected leg. The legacy
	// callback arm must still reject it because the native station is protected.
	for _, variable := range []string{
		"poutine_voice_observer " + eslStationID, qaCallbackMarker + " " + q.request.Attempt,
	} {
		if reply := q.api("uuid_setvar " + q.request.Agent + " " + variable); reply != "+OK" {
			q.t.Fatalf("could not configure negative legacy marker control: %s", reply)
		}
	}
	command := fmt.Sprintf("poutine_callback_guard arm %s %s %s %d ready-admit", q.request.Agent, q.request.Attempt,
		q.request.Recipient, q.request.Deadline.UnixMicro())
	if reply := q.api(command); reply != "-ERR protected-station" {
		q.t.Fatalf("legacy marker path did not deny the protected station: %s", reply)
	}
	q.assertNoSend(q.originate())
}

type protectedRecipientOriginate struct {
	reply string
	err   error
}

func (q *protectedRecipientTrial) originate() <-chan protectedRecipientOriginate {
	return q.originateWithParkCutoff(q.request.Deadline)
}

func (q *protectedRecipientTrial) originateWithParkCutoff(parkCutoff time.Time) <-chan protectedRecipientOriginate {
	q.t.Helper()
	conn, reader, err := qaESL(q.ctx, q.password)
	if err != nil {
		q.t.Fatal(err)
	}
	q.t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		q.t.Fatal(err)
	}
	command := qaCallbackOriginateCommand(q.request, protectedRecipientProfile, parkCutoff.Unix())
	result := make(chan protectedRecipientOriginate, 1)
	go func() {
		defer conn.Close()
		reply, err := boundedESLAPI(conn, reader, command)
		result <- protectedRecipientOriginate{reply: reply, err: err}
	}()
	return result
}

func (q *protectedRecipientTrial) assertOriginate(result <-chan protectedRecipientOriginate, want string) {
	q.t.Helper()
	select {
	case outcome := <-result:
		if outcome.err != nil || !strings.HasPrefix(outcome.reply, want) {
			q.t.Fatalf("guarded originate got %q (%v), want %q", outcome.reply, outcome.err, want)
		}
	case <-q.ctx.Done():
		q.t.Fatal("guarded originate did not terminate")
	}
}

func (q *protectedRecipientTrial) assertNoSend(result <-chan protectedRecipientOriginate) {
	q.t.Helper()
	q.assertOriginate(result, "-ERR ")
	q.assertDialCount(0)
	if len(q.recipient.inviteArrivals) != 0 {
		q.t.Fatal("denied before-send case emitted a wire INVITE")
	}
}

func (q *protectedRecipientTrial) assertBridgeDenied() {
	q.t.Helper()
	for _, command := range []string{
		"poutine_callback_guard check-bridge " + q.request.Attempt,
		"poutine_callback_guard bridge " + q.request.Attempt + " ready",
	} {
		if reply := q.api(command); reply != "-ERR bridge-denied" {
			q.t.Fatalf("protected admission permitted bridge preparation or media: %s", reply)
		}
	}
}

func (q *protectedRecipientTrial) recipientPermit(authorize func(string, qaCallbackArrival) string) *qaRecipientPermit {
	q.t.Helper()
	start := time.Now()
	permit := qaNewRecipientPermit(q.request.Attempt, q.request.Recipient, start, q.request.Deadline)
	permit.authorize = func(request qaCallbackSIPRequest, arrival qaCallbackArrival) string {
		qaCheckReceiveClock(q.t, start, arrival)
		if !arrival.at.Before(permit.cutoff.Add(-qaReceiveClockTolerance)) {
			q.t.Fatal("controlled wire INVITE did not arrive before the original cutoff")
		}
		return authorize(q.nativeAdmissionCommand(request, arrival.at), arrival)
	}
	q.recipient.permit = permit
	return permit
}

func (q *protectedRecipientTrial) admit() {
	q.t.Helper()
	q.join()
	q.assertBridgeDenied()
	q.admitRecipient(q.request.Deadline, nil)
	q.assertBridgeDenied()
	q.killBridgeLeg(q.request.Recipient)
	q.recipient.reply(q.t, q.recipient.await(q.t, q.ctx, "BYE"), 200)
	q.hangupRecipient()
	q.assertOriginate(q.originate(), "-ERR ")
	q.assertDialCount(1)
	permit := q.recipient.permit
	if !permit.accepted || len(permit.decisions) != 1 {
		q.t.Fatal("native sender replay reached a second recipient decision")
	}
	if err := q.recipient.rtp.SetReadDeadline(time.Now().Add(75 * time.Millisecond)); err != nil {
		q.t.Fatal(err)
	}
	var frame [2048]byte
	if _, _, err := q.recipient.rtp.ReadFromUDP(frame[:]); !errors.Is(err, os.ErrDeadlineExceeded) {
		q.t.Fatalf("protected admission exposed RTP without a guarded bridge: %v", err)
	}
}

func (q *protectedRecipientTrial) admitRecipient(parkCutoff time.Time, beforeAnswer func(qaCallbackSIPRequest)) {
	q.t.Helper()
	permit := q.recipientPermit(func(command string, _ qaCallbackArrival) string {
		if reply := q.tryNativeAdmission(command); reply != "+OK recipient-admitted" {
			return reply
		}
		if reply := q.api(command); reply != "-ERR recipient-denied-used" {
			q.t.Fatalf("exact admission replay returned another grant: %s", reply)
		}
		return "accepted"
	})
	result := q.originateWithParkCutoff(parkCutoff)
	invite := q.recipient.await(q.t, q.ctx, "INVITE")
	if invite.callID != q.request.Recipient || invite.attempt != q.request.Attempt || !permit.accepted || len(permit.decisions) != 1 {
		q.t.Fatal("recipient response lacked one exact native admission for the original SIP transaction")
	}
	decision := permit.decisions[0]
	if decision.reason != "accepted" || !decision.arrival.at.Equal(invite.at) || decision.at.Before(invite.at) ||
		!permit.stableClock(decision.at) || !permit.beforeCutoff(decision.at) {
		q.t.Fatalf("recipient admission did not match the exact kernel arrival and original cutoff: reason=%s arrival-to-decision=%s decision-to-cutoff=%s",
			decision.reason, decision.at.Sub(invite.at), q.request.Deadline.Sub(decision.at))
	}
	if beforeAnswer != nil {
		beforeAnswer(invite)
	}
	q.recipient.reply(q.t, invite, 200)
	q.recipient.await(q.t, q.ctx, "ACK")
	answer := q.await("exact admitted recipient Answer", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_ANSWER" && q.nativeRecipient(event)
	})
	park := q.await("exact admitted recipient Park", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_PARK" && q.nativeRecipient(event)
	})
	// FreeSWITCH stamps event dates from its cached runtime clock. Use native
	// sequence for channel order and the witness clock for receipt timing.
	if q.agentPark.sequence == 0 || answer.sequence <= q.agentPark.sequence || park.sequence <= answer.sequence ||
		answer.observedAt.Before(decision.at) || park.observedAt.Before(decision.at) || !permit.beforeCutoff(park.observedAt) {
		q.t.Fatalf("recipient events did not follow the exact admission: station-Park/recipient-Answer/recipient-Park sequences=%d/%d/%d "+
			"admission-to-Answer-receipt=%s admission-to-Park-receipt=%s Park-receipt-to-cutoff=%s",
			q.agentPark.sequence, answer.sequence, park.sequence, answer.observedAt.Sub(decision.at),
			park.observedAt.Sub(decision.at), q.request.Deadline.Sub(park.observedAt))
	}
	q.t.Logf("exact kernel arrival to native admission %s, admission to Park receipt %s, cached switch Answer offset from kernel arrival %s",
		decision.at.Sub(invite.at), park.observedAt.Sub(decision.at), answer.at.Sub(invite.at))
	q.parkSequence = park.sequence
	q.assertOriginate(result, "+OK "+q.request.Recipient)
}

func (q *protectedRecipientTrial) revoke() {
	q.t.Helper()
	q.station.requireOK(q.t, q.station.control(q.t, "revoke", q.station.boot, q.permit, "-"))
	q.awaitRemoteBYE = true
}

func (q *protectedRecipientTrial) revokeBeforeSend() {
	q.join()
	q.revoke()
	q.assertNoSend(q.originate())
}

func (q *protectedRecipientTrial) revokeAfterSend() {
	q.join()
	permit := q.recipientPermit(func(command string, _ qaCallbackArrival) string {
		q.revoke()
		return q.tryNativeAdmission(command)
	})
	q.rejectAdmission(permit, "-ERR recipient-denied-terminal")
}

func (q *protectedRecipientTrial) agentByeAfterSend() {
	q.join()
	permit := q.recipientPermit(func(command string, _ qaCallbackArrival) string {
		q.closeStation()
		if !time.Now().Before(q.request.Deadline) {
			q.t.Fatal("protected Agent BYE was not witnessed before the original cutoff")
		}
		return q.tryNativeAdmission(command)
	})
	q.rejectAdmission(permit, "-ERR recipient-denied-terminal")
}

func (q *protectedRecipientTrial) retireAfterSend() {
	q.join()
	permit := q.recipientPermit(func(command string, _ qaCallbackArrival) string {
		generation := stationPermitWitness{generation: q.permit.generation}
		q.station.requireOK(q.t, q.station.control(q.t, "retire", q.station.boot, generation, "-"))
		q.awaitRemoteBYE = true
		if !time.Now().Before(q.request.Deadline) {
			q.t.Fatal("signed station retirement did not complete before the original cutoff")
		}
		return q.tryNativeAdmission(command)
	})
	q.rejectAdmission(permit, "-ERR recipient-denied-terminal")
}

func (q *protectedRecipientTrial) expireAfterSend() {
	q.join()
	permit := q.recipientPermit(func(command string, _ qaCallbackArrival) string {
		qaWait(q.t, q.ctx, time.Until(q.request.Deadline)+25*time.Millisecond)
		return q.tryNativeAdmission(command)
	})
	q.rejectAdmission(permit, "-ERR recipient-denied-expired")
}

func (q *protectedRecipientTrial) loseAdmissionReply() {
	q.join()
	permit := q.recipientPermit(func(command string, _ qaCallbackArrival) string {
		q.discardNativeAdmissionReply(command)
		if reply := q.api(command); reply != "-ERR recipient-denied-used" {
			q.t.Fatalf("native admission reply loss reopened the one-shot permit: %s", reply)
		}
		return "native-admission-unknown"
	})
	q.rejectAdmission(permit, "native-admission-unknown")
}

func (q *protectedRecipientTrial) rejectAdmission(permit *qaRecipientPermit, want string) {
	q.t.Helper()
	result := q.originate()
	wait := 400 * time.Millisecond
	if want == "-ERR recipient-denied-expired" {
		wait += time.Until(q.request.Deadline)
	}
	q.recipient.observe(q.t, wait)
	if permit.accepted || len(permit.decisions) == 0 || permit.decisions[0].reason != want ||
		len(q.recipient.inviteArrivals) == 0 || len(q.recipient.requests) != 0 || len(q.recipient.replies) != 0 {
		q.t.Fatalf("rejected admission did not produce %q with zero established recipient state: %+v", want, permit.decisions)
	}
	if q.api("uuid_exists "+q.request.Recipient) == "true" {
		q.killBridgeLeg(q.request.Recipient)
	}
	q.hangupRecipient()
	q.assertOriginate(result, "-ERR ")
	q.assertDialCount(0)
	q.assertBridgeDenied()
	for _, event := range q.seen {
		if !q.nativeRecipient(event) {
			continue
		}
		switch event.kind {
		case "CHANNEL_PROGRESS", "CHANNEL_PROGRESS_MEDIA", "CHANNEL_ANSWER", "CHANNEL_PARK":
			q.t.Fatalf("denied protected recipient produced %s", event.kind)
		}
	}
}

func (q *protectedRecipientTrial) closeStationDialog() {
	q.terminateStationDialog(false)
}

func (q *protectedRecipientTrial) terminateStationDialog(allowCrossedBYE bool) {
	q.t.Helper()
	if q.dialogClosed {
		return
	}
	ctx, cancel := context.WithTimeout(q.ctx, 2*time.Second)
	defer cancel()
	var err error
	if q.awaitRemoteBYE {
		err = q.dialog.AwaitRemoteBye(ctx)
	} else if allowCrossedBYE {
		err = q.dialog.Terminate(ctx)
	} else {
		err = q.dialog.TerminateConfirmed(ctx)
	}
	if err != nil {
		q.t.Fatalf("protected Agent terminal SIP transaction failed: %v", err)
	}
	q.dialogClosed = true
}

func (q *protectedRecipientTrial) closeStation() {
	q.t.Helper()
	if q.stationClosed {
		return
	}
	q.closeStationDialog()
	q.station.requireTerminal(q.t, q.permit, q.status)
	until := time.Now().Add(1200 * time.Millisecond)
	for {
		event, ok := q.station.event(q.t, q.permit.raw, until)
		if !ok {
			q.t.Fatal("missing exact protected Agent native terminal")
		}
		if event.Channel != q.request.Agent {
			continue
		}
		if event.Name != "CHANNEL_HANGUP_COMPLETE" || event.Attempt != q.request.Attempt ||
			event.Generation != q.permit.generation {
			q.t.Fatal("protected station terminal did not match native attempt, generation and channel")
		}
		q.stationClosed = true
		return
	}
}
