//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	stationTimerUnconfirmed  = "-ERR station-no-answer-unconfirmed"
	stationTimerUnauthorized = "-ERR station-auth"
)

type stationNativeTimerRead struct {
	boot, runtime, generation, attempt, digest, station, recipient string
}

type stationNativeTimerFact struct {
	timer, nativeAt time.Time
	sequence        uint64
}

type stationRingingTimerTrial struct {
	*protectedRecipientTrial
	read     stationNativeTimerRead
	invite   qaCallbackSIPRequest
	progress qaCallbackNative
	result   <-chan protectedRecipientOriginate
}

func TestNativeCallbackStationTimerProvenanceQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_TIMER_PROVENANCE_QA") != "1" {
		t.Skip("requires the disposable protected callback native timer provenance switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	t.Cleanup(cancel)
	for index, scenario := range []struct {
		name string
		run  func(*protectedRecipientTrial)
	}{
		{"global timer produces signed exact native event and fails independent witness loss", qualifyStationTimerPositive},
		{"native reporting rejection retains the actual terminal without attestation", qualifyStationTimerReportRejected},
		{"timer wins and late SIP answer cannot commit native Answer", qualifyStationTimerLateAnswer},
		{"recipient Answer wins before global timer", qualifyStationTimerAnswerWon},
		{"manual NO_ANSWER cannot attest global timer", qualifyStationTimerManualCause},
		{"per-leg timeout cannot attest global timer", qualifyStationTimerPerLeg},
		{"progress timeout without ringing cannot attest global timer", qualifyStationTimerProgressTimeout},
		{"Agent terminal before recipient timer cannot attest global timer", qualifyStationTimerAgentBye},
		{"signed revocation before recipient timer cannot attest global timer", qualifyStationTimerRevoke},
	} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario.name, func(t *testing.T) {
			trial := openProtectedRecipientTrial(t, ctx, password, 8*time.Second)
			scenario.run(trial)
			trial.closeStation()
			trial.assertDrained()
			trial.assertNoBridge()
		}) {
			return
		}
	}
}

func nativeStationTimerRead(trial *protectedRecipientTrial) stationNativeTimerRead {
	return stationNativeTimerRead{trial.request.Core, trial.station.runtime, trial.permit.generation, trial.request.Attempt,
		trial.permit.digest, trial.request.Agent, trial.request.Recipient}
}

func (read stationNativeTimerRead) signed(key []byte) string {
	args := strings.Join([]string{"no-answer", read.boot, read.runtime, read.generation, read.attempt, read.digest,
		read.station, read.recipient}, " ")
	mac := hmac.New(sha256.New, key)
	_, _ = io.WriteString(mac, "station-v2 "+args)
	return "poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))
}

func (read stationNativeTimerRead) status(trial *protectedRecipientTrial) string {
	return trial.api(read.signed(trial.station.key))
}

func requireStationTimerUnconfirmed(trial *protectedRecipientTrial, read stationNativeTimerRead) {
	trial.t.Helper()
	if reply := read.status(trial); reply != stationTimerUnconfirmed {
		trial.t.Fatalf("native no-answer timer should remain unconfirmed: %q", reply)
	}
}

func startStationTimerTrial(trial *protectedRecipientTrial, global, leg, progressTimeout int, ring bool) stationRingingTimerTrial {
	return startStationTimerTrialWithReportControl(trial, global, leg, progressTimeout, ring, false)
}

func startStationTimerTrialWithReportControl(trial *protectedRecipientTrial, global, leg, progressTimeout int, ring, dropProof bool) stationRingingTimerTrial {
	trial.t.Helper()
	trial.joinMode("join-bridge")
	trial.assertBridgeDenied()
	read := nativeStationTimerRead(trial)
	requireStationTimerUnconfirmed(trial, read)
	permit := trial.recipientPermit(func(command string, _ qaCallbackArrival) string {
		if reply := trial.tryNativeAdmission(command); reply != "+OK recipient-admitted" {
			return reply
		}
		return "accepted"
	})
	command := stationNoAnswerOriginateCommand(trial.t, trial.request, time.Now().Add(9*time.Second))
	const shape = ",originate_timeout=3,leg_timeout=5,"
	if strings.Count(command, shape) != 1 {
		trial.t.Fatal("native timer fixture lost the exact separate originate controls")
	}
	timers := ",originate_timeout=" + strconv.Itoa(global) + ",leg_timeout=" + strconv.Itoa(leg) + ","
	if progressTimeout > 0 {
		timers += "progress_timeout=" + strconv.Itoa(progressTimeout) + ","
	}
	if dropProof {
		timers += "poutine_station_no_answer_drop_proof=true,"
	}
	command = strings.Replace(command, shape, timers, 1)
	result := startStationNoAnswerOriginate(trial.t, trial, command)
	invite := trial.recipient.await(trial.t, trial.ctx, "INVITE")
	if invite.callID != trial.request.Recipient || invite.attempt != trial.request.Attempt || invite.at.IsZero() ||
		!permit.accepted || len(permit.decisions) != 1 || len(trial.recipient.inviteArrivals) != 1 ||
		!permit.decisions[0].arrival.at.Equal(invite.at) || !permit.beforeCutoff(permit.decisions[0].at) {
		trial.t.Fatal("native timer did not receive one exact admitted kernel-stamped recipient INVITE")
	}
	trial.awaitGuardStatus("sent")
	var progress qaCallbackNative
	if ring {
		trial.recipient.reply(trial.t, invite, 180)
		progress = trial.await("exact admitted recipient progress before timer", func(e qaCallbackNative) bool {
			return e.kind == "CHANNEL_PROGRESS" && trial.nativeRecipient(e)
		})
		if progress.sequence <= trial.agentPark.sequence || progress.observedAt.Before(permit.decisions[0].at) ||
			!permit.beforeCutoff(progress.observedAt) || trial.api("poutine_callback_guard check-bridge "+trial.request.Attempt) != "+OK bridge-allowed" {
			trial.t.Fatal("exact ringing recipient was not eligible before timer or competing terminal")
		}
	} else {
		sendStationTimerTrying(trial, invite)
	}
	return stationRingingTimerTrial{trial, read, invite, progress, result}
}

func qualifyStationTimerReportRejected(trial *protectedRecipientTrial) {
	ringing := startStationTimerTrialWithReportControl(trial, 3, 5, 0, true, true)
	terminal := ringing.completeCancellation(false)
	if terminal.cause != "NO_ANSWER" || terminal.sequence <= ringing.progress.sequence ||
		!terminal.observedAt.Before(trial.request.Deadline) || trial.api("uuid_exists "+trial.request.Agent) != "true" {
		trial.t.Fatal("reporting rejection did not retain the actual timer and protect the live Agent")
	}
	requireStationTimerUnconfirmed(trial, ringing.read)
	trial.closeStation()
	requireStationTimerUnconfirmed(trial, ringing.read)
	trial.t.Log("native NO_ANSWER terminal remained observable while exact timer attestation was withheld")
}

func sendStationTimerTrying(trial *protectedRecipientTrial, invite qaCallbackSIPRequest) {
	trial.t.Helper()
	// SIP CANCEL requires a provisional response. A bare 100 enables the
	// transaction without satisfying the native progress/ringing deadline.
	response := []byte(fmt.Sprintf("SIP/2.0 100 Trying\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\nContent-Length: 0\r\n\r\n",
		invite.via, invite.from, invite.to, invite.callID, invite.rawCSeq))
	if err := trial.recipient.sip.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		trial.t.Fatal("could not bound the non-ringing SIP response")
	}
	if _, err := trial.recipient.sip.WriteToUDP(response, qaLoopback(trial.recipient.switchPort)); err != nil {
		trial.t.Fatal("could not send the exact non-ringing SIP response")
	}
	trial.recipient.replies[invite.qaCallbackTransaction] = response
}

func (trial stationRingingTimerTrial) completeCancellation(lateAnswer bool) qaCallbackNative {
	trial.t.Helper()
	cancel := trial.recipient.await(trial.t, trial.ctx, "CANCEL")
	if cancel.callID != trial.invite.callID || cancel.branch != trial.invite.branch || cancel.seq != trial.invite.seq {
		trial.t.Fatal("native timer did not cancel the original exact recipient INVITE")
	}
	trial.recipient.reply(trial.t, cancel, 200)
	status := 487
	if lateAnswer {
		status = 200
	}
	trial.recipient.reply(trial.t, trial.invite, status)
	ack := trial.recipient.await(trial.t, trial.ctx, "ACK")
	if ack.callID != trial.invite.callID || ack.seq != trial.invite.seq || (!lateAnswer && ack.branch != trial.invite.branch) ||
		trial.recipient.inviteFinal != status {
		trial.t.Fatal("canceled recipient's final response was not acknowledged on the exact transaction")
	}
	if lateAnswer {
		bye := trial.recipient.await(trial.t, trial.ctx, "BYE")
		if bye.callID != trial.invite.callID || bye.seq <= trial.invite.seq {
			trial.t.Fatal("late native BYE did not address the exact original recipient dialog")
		}
		trial.recipient.reply(trial.t, bye, 200)
	}
	terminal := trial.hangupRecipient()
	trial.assertOriginate(trial.result, "-ERR ")
	trial.assertDialCount(1)
	trial.assertBridgeDenied()
	assertStationNoAnswerUnbridged(trial.t, trial.protectedRecipientTrial)
	return terminal
}

func qualifyStationTimerPositive(trial *protectedRecipientTrial) {
	// Lose an independently authenticated event subscriber before native
	// timeout. A signed read may still attest what FreeSWITCH published, but
	// this disconnected consumer must not qualify a received terminal event.
	lost, reader, err := qaESL(trial.ctx, trial.password)
	if err != nil {
		trial.t.Fatal(err)
	}
	defer lost.Close()
	if err := eslCommand(lost, reader, "event json CHANNEL_HANGUP_COMPLETE\n\n"); err != nil {
		trial.t.Fatal("could not open independent timeout witness stream")
	}
	if err := lost.Close(); err != nil {
		trial.t.Fatal(err)
	}
	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	requireStationTimerUnconfirmed(trial, ringing.read)
	terminal := ringing.completeCancellation(false)
	fact, reply := requireStationNativeTimerFact(ringing, terminal)
	if _, err := readESLFrame(reader); err == nil || stationTimerMatchesTerminal(ringing, fact, qaCallbackNative{}) {
		trial.t.Fatal("disconnected independent timeout witness supplied fabricated terminal evidence")
	}
	if replay := ringing.read.status(trial); replay != reply {
		trial.t.Fatalf("exact native timer attestation replay changed: %q", replay)
	}
	denyChangedStationNativeTimer(trial, ringing.read)
	if trial.api("uuid_exists "+trial.request.Agent) != "true" || !time.Now().Before(trial.request.Deadline) {
		trial.t.Fatal("native timer attestation did not preserve the separately owned Agent leg and original setup time")
	}
	trial.closeStation()
	if replay := ringing.read.status(trial); replay != reply {
		trial.t.Fatal("independent Agent BYE changed the already attested recipient terminal")
	}
	trial.t.Log("the exact configured global timer and actual native terminal event produced a replayable signed diagnostic")
}

func qualifyStationTimerLateAnswer(trial *protectedRecipientTrial) {
	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	terminal := ringing.completeCancellation(true)
	requireStationNativeTimerFact(ringing, terminal)
	if trial.api("uuid_exists "+trial.request.Agent) != "true" {
		trial.t.Fatal("late recipient SIP 200 ended the protected Agent's separate leg")
	}
	trial.t.Log("late SIP 200 was acknowledged and cleared without a native Answer, Park, or Bridge")
}

func qualifyStationTimerAnswerWon(trial *protectedRecipientTrial) {
	trial.joinMode("join-bridge")
	trial.admitRecipient(trial.request.Deadline, nil)
	read := nativeStationTimerRead(trial)
	requireStationTimerUnconfirmed(trial, read)
	trial.killBridgeLeg(trial.request.Recipient)
	trial.recipient.reply(trial.t, trial.recipient.await(trial.t, trial.ctx, "BYE"), 200)
	terminal := trial.hangupRecipient()
	if terminal.sequence <= trial.parkSequence || terminal.cause == "NO_ANSWER" {
		trial.t.Fatal("answered recipient did not preserve independent post-Park terminal evidence")
	}
	requireStationTimerUnconfirmed(trial, read)
}

func qualifyStationTimerManualCause(trial *protectedRecipientTrial) {
	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	if reply := trial.api("uuid_kill " + trial.request.Recipient + " NO_ANSWER"); !strings.HasPrefix(reply, "+OK") {
		trial.t.Fatalf("could not issue the stock manual NO_ANSWER control: %q", reply)
	}
	terminal := ringing.completeCancellation(false)
	if terminal.cause != "NO_ANSWER" {
		trial.t.Fatalf("manual control did not exercise identical native cause text: %q", terminal.cause)
	}
	requireStationTimerUnconfirmed(trial, ringing.read)
}

func qualifyStationTimerPerLeg(trial *protectedRecipientTrial) {
	ringing := startStationTimerTrial(trial, 5, 2, 0, true)
	terminal := ringing.completeCancellation(false)
	if terminal.cause != "ALLOTTED_TIMEOUT" {
		trial.t.Fatalf("per-leg control did not exercise ALLOTTED_TIMEOUT: %q", terminal.cause)
	}
	requireStationTimerUnconfirmed(trial, ringing.read)
}

func qualifyStationTimerProgressTimeout(trial *protectedRecipientTrial) {
	ringing := startStationTimerTrial(trial, 5, 6, 2, false)
	terminal := ringing.completeCancellation(false)
	if !terminal.observedAt.Before(ringing.invite.at.Add(4 * time.Second)) {
		trial.t.Fatalf("control did not exercise progress timeout before the independent five-second global timer: %s", terminal.observedAt.Sub(ringing.invite.at))
	}
	for _, event := range trial.seen {
		if event.kind == "CHANNEL_PROGRESS" && trial.nativeRecipient(event) {
			trial.t.Fatal("progress timeout control unexpectedly created native ringing")
		}
	}
	requireStationTimerUnconfirmed(trial, ringing.read)
}

func qualifyStationTimerAgentBye(trial *protectedRecipientTrial) {
	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	trial.closeStation()
	ringing.completeCancellation(false)
	requireStationTimerUnconfirmed(trial, ringing.read)
}

func qualifyStationTimerRevoke(trial *protectedRecipientTrial) {
	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	if reply := trial.station.control(trial.t, "revoke", trial.station.boot, trial.permit, "-"); reply != "+OK station-after-commit" {
		trial.t.Fatalf("exact signed revocation did not fence the live ringing recipient: %q", reply)
	}
	trial.awaitRemoteBYE = true
	trial.closeStation()
	ringing.completeCancellation(false)
	requireStationTimerUnconfirmed(trial, ringing.read)
}

func requireStationNativeTimerFact(trial stationRingingTimerTrial, terminal qaCallbackNative) (stationNativeTimerFact, string) {
	trial.t.Helper()
	// Native reporting commits just after submitting HangupComplete; ESL can
	// deliver the event before the read-only native result becomes available.
	until := time.Now().Add(350 * time.Millisecond)
	for {
		reply := trial.read.status(trial.protectedRecipientTrial)
		if reply != stationTimerUnconfirmed || !time.Now().Before(until) {
			fact, valid := parseStationNativeTimerFact(reply)
			if !valid || !stationTimerMatchesTerminal(trial, fact, terminal) {
				trial.t.Fatalf("signed timer evidence did not cross-match native NO_ANSWER: %q, raw sequence=%d, timestamp=%s, cause=%q",
					reply, terminal.sequence, terminal.at.Format(time.RFC3339Nano), terminal.cause)
			}
			return fact, reply
		}
		qaWait(trial.t, trial.ctx, 15*time.Millisecond)
	}
}

func parseStationNativeTimerFact(reply string) (stationNativeTimerFact, bool) {
	fields := strings.Split(reply, " ")
	if len(fields) != 5 || fields[0] != "+OK" || fields[1] != "station-no-answer" {
		return stationNativeTimerFact{}, false
	}
	var values [3]int64
	for index, value := range fields[2:] {
		positive, err := strconv.ParseInt(value, 10, 64)
		if err != nil || positive <= 0 || strconv.FormatInt(positive, 10) != value {
			return stationNativeTimerFact{}, false
		}
		values[index] = positive
	}
	return stationNativeTimerFact{time.UnixMicro(values[0]), time.UnixMicro(values[2]), uint64(values[1])}, true
}

func stationTimerMatchesTerminal(trial stationRingingTimerTrial, fact stationNativeTimerFact, terminal qaCallbackNative) bool {
	return terminal.kind == "CHANNEL_HANGUP_COMPLETE" && trial.nativeRecipient(terminal) && terminal.cause == "NO_ANSWER" &&
		trial.progress.sequence > trial.agentPark.sequence && terminal.sequence > trial.progress.sequence &&
		fact.sequence == terminal.sequence && fact.nativeAt.Equal(terminal.at) && fact.timer.After(trial.invite.at) &&
		fact.timer.Before(trial.request.Deadline) && !fact.timer.After(terminal.observedAt)
}

func denyChangedStationNativeTimer(trial *protectedRecipientTrial, read stationNativeTimerRead) {
	trial.t.Helper()
	wrong := qaCallbackUUID(trial.t)
	for _, mutate := range []func(*stationNativeTimerRead){
		func(r *stationNativeTimerRead) { r.boot = wrong },
		func(r *stationNativeTimerRead) { r.runtime = wrong },
		func(r *stationNativeTimerRead) { r.generation = wrong },
		func(r *stationNativeTimerRead) { r.attempt = wrong },
		func(r *stationNativeTimerRead) { r.digest = strings.Repeat("d", 64) },
		func(r *stationNativeTimerRead) { r.station, r.recipient = r.recipient, r.station },
	} {
		changed := read
		mutate(&changed)
		if reply := changed.status(trial); reply != stationTimerUnconfirmed && reply != stationTimerUnauthorized {
			trial.t.Fatalf("changed signed native timer read produced an unexpected response: %q", reply)
		}
	}
	wrongKey := append([]byte(nil), trial.station.key...)
	wrongKey[0] ^= 1
	badUUID := read
	badUUID.recipient = "-"
	for _, command := range []string{read.signed(wrongKey), badUUID.signed(trial.station.key)} {
		if reply := trial.api(command); reply != stationTimerUnauthorized {
			trial.t.Fatalf("bad signature or malformed native timer read was not rejected: %q", reply)
		}
	}
}
