//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/callbackstationqa"
)

const nativeRingingCancelUnconfirmed = "-ERR station-cancel-unconfirmed"

type ringingCancelNativeRequest struct {
	read    stationNativeTimerRead
	request string
	cutoff  time.Time
}

func TestNativeCallbackStationRingingCancelQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_RINGING_CANCEL_QA") != "1" {
		t.Skip("requires the disposable native protected Ringing Cancel switch")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	t.Cleanup(cancel)
	for index, scenario := range []struct {
		name string
		run  func(*protectedRecipientTrial, ringingCancelNativeRequest)
	}{
		{"signed first Ringing Cancel and separately corroborated exact terminal", qualifyNativeRingingCancelExact},
		{"manual matching cause has no exact native Cancel latch", qualifyNativeRingingCancelManual},
		{"global timer owns terminal before the signed Cancel", qualifyNativeRingingCancelTimerFirst},
		{"native recipient Answer owns the leg before signed Cancel", qualifyNativeRingingCancelAnswerFirst},
	} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario.name, func(t *testing.T) {
			trial := openProtectedRecipientTrial(t, ctx, password, 10*time.Second)
			request := ringingCancelNativeRequest{nativeStationTimerRead(trial), qaCallbackUUID(t), trial.request.Deadline}
			scenario.run(trial, request)
			trial.closeStation()
			trial.assertDrained()
			trial.assertNoBridge()
		}) {
			return
		}
	}
}

func (request ringingCancelNativeRequest) command(verb string, key []byte) string {
	args := strings.Join([]string{verb, request.read.boot, request.read.runtime, request.read.generation, request.read.attempt,
		request.read.digest, request.read.station, request.read.recipient, request.request, strconv.FormatInt(request.cutoff.UnixMicro(), 10)}, " ")
	mac := hmac.New(sha256.New, key)
	_, _ = io.WriteString(mac, "station-v2 "+args)
	return "poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))
}

func (request ringingCancelNativeRequest) openWitness(trial *protectedRecipientTrial) *callbackstationqa.CancelUnbridgedWitness {
	trial.t.Helper()
	scope, park, token := stationNoAnswerWitnessConfig(trial)
	fields := strings.Fields(request.command("cancel-unbridged-status", trial.station.key))
	if len(fields) != 12 || len(fields[11]) != 64 {
		trial.t.Fatal("could not isolate the exact signed native Cancel read token")
	}
	token.MAC = fields[11]
	witness, err := callbackstationqa.OpenCancelUnbridgedWitness(trial.ctx, scope, park, request.request, token)
	if err != nil || witness == nil {
		trial.t.Fatalf("could not open independent native Cancel witness before dispatch: %v", err)
	}
	trial.t.Cleanup(func() { _ = witness.Close() })
	return witness
}

func qualifyNativeRingingCancelExact(trial *protectedRecipientTrial, request ringingCancelNativeRequest) {
	witness := request.openWitness(trial)
	ringing := startStationTimerTrial(trial, 6, 8, 0, true)
	if err := witness.AwaitProgress(trial.ctx); err != nil {
		trial.t.Fatalf("native Cancel was not preceded by the exact independent ringing witness: %v", err)
	}
	if reply := trial.api(request.command("cancel-unbridged-status", trial.station.key)); reply != nativeRingingCancelUnconfirmed {
		trial.t.Fatalf("native Cancel proof existed before its actual cancellation: %q", reply)
	}
	wrongMAC := append([]byte(nil), trial.station.key...)
	wrongMAC[0] ^= 1
	if reply := trial.api(request.command("cancel-unbridged", wrongMAC)); reply != "-ERR station-auth" {
		trial.t.Fatalf("native Cancel accepted an invalid action signature: %q", reply)
	}
	changed := request
	changed.cutoff = request.cutoff.Add(time.Microsecond)
	denyExactRingingCancel(trial, changed)
	changed = request
	changed.read.recipient = qaCallbackUUID(trial.t)
	denyExactRingingCancel(trial, changed)
	if trial.api("uuid_exists "+trial.request.Agent) != "true" || trial.api("uuid_exists "+trial.request.Recipient) != "true" {
		trial.t.Fatal("denied native Cancel changed an exact live ringing leg")
	}
	first := strings.Fields(trial.api(request.command("cancel-unbridged", trial.station.key)))
	if len(first) != 4 || first[0] != "+OK" || first[1] != "station-cancel-unbridged" || first[2] != request.request {
		trial.t.Fatal("native Cancel did not confirm the exact first signed action")
	}
	committed, err := strconv.ParseInt(first[3], 10, 64)
	if err != nil || committed <= ringing.invite.at.UnixMicro() || committed >= request.cutoff.UnixMicro() {
		trial.t.Fatal("native Cancel did not report a fresh commitment in the original ringing window")
	}
	terminal := ringing.completeCancellation(false)
	if terminal.cause != "ORIGINATOR_CANCEL" || terminal.sequence <= ringing.progress.sequence {
		trial.t.Fatalf("recipient terminal cause or order contradicted exact Cancel: %q %d", terminal.cause, terminal.sequence)
	}
	fact, err := witness.AwaitRecipient(trial.ctx)
	if err != nil || fact.Terminal.Sequence != int64(terminal.sequence) || !fact.Terminal.At.Equal(terminal.at) || fact.CancelUTCMicros != committed {
		trial.t.Fatalf("signed native Cancel did not match the independently observed recipient sequence and raw UTC: %+v, %v", fact, err)
	}
	denyExactRingingCancel(trial, request)
	changed = request
	changed.request = qaCallbackUUID(trial.t)
	denyExactRingingCancel(trial, changed)
	if reply := trial.api(changed.command("cancel-unbridged-status", trial.station.key)); reply != nativeRingingCancelUnconfirmed {
		trial.t.Fatalf("changed request obtained historical native Cancel proof: %q", reply)
	}
	if trial.api("uuid_exists "+trial.request.Agent) != "true" {
		trial.t.Fatal("recipient native Cancel closed the separately owned Agent leg")
	}
	agent := closeAndObserveNoAnswerStation(trial)
	observed, err := witness.AwaitStation(trial.ctx)
	if err != nil || observed.Sequence != int64(agent.sequence) || !observed.At.Equal(agent.at) {
		trial.t.Fatalf("native Cancel did not independently witness exact Agent terminal: %+v, %v", observed, err)
	}
	want := "+OK station-cancel-unbridged " + request.request + " " + strconv.FormatInt(committed, 10) + " " +
		strconv.FormatUint(terminal.sequence, 10) + " " + strconv.FormatInt(terminal.at.UnixMicro(), 10)
	if reply := trial.api(request.command("cancel-unbridged-status", trial.station.key)); reply != want {
		trial.t.Fatal("historical read changed native Cancel proof after exact Agent teardown")
	}
	trial.t.Log("one signed Ringing Cancel with exact SIP CANCEL/487/ACK and independent native recipient and Agent terminals")
}

func qualifyNativeRingingCancelManual(trial *protectedRecipientTrial, request ringingCancelNativeRequest) {
	witness := request.openWitness(trial)
	ringing := startStationTimerTrial(trial, 6, 8, 0, true)
	if err := witness.AwaitProgress(trial.ctx); err != nil {
		trial.t.Fatal(err)
	}
	if reply := trial.api("uuid_kill " + trial.request.Recipient + " ORIGINATOR_CANCEL"); !strings.HasPrefix(reply, "+OK") {
		trial.t.Fatalf("could not exercise identical stock native cause: %q", reply)
	}
	terminal := ringing.completeCancellation(false)
	if terminal.cause != "ORIGINATOR_CANCEL" {
		trial.t.Fatalf("manual control did not produce the same raw terminal cause: %q", terminal.cause)
	}
	denyRingingCancelWitness(trial, witness, request)
}

func qualifyNativeRingingCancelTimerFirst(trial *protectedRecipientTrial, request ringingCancelNativeRequest) {
	witness := request.openWitness(trial)
	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	if err := witness.AwaitProgress(trial.ctx); err != nil {
		trial.t.Fatal(err)
	}
	terminal := ringing.completeCancellation(false)
	requireStationNativeTimerFact(ringing, terminal)
	denyExactRingingCancel(trial, request)
	denyRingingCancelWitness(trial, witness, request)
}

func qualifyNativeRingingCancelAnswerFirst(trial *protectedRecipientTrial, request ringingCancelNativeRequest) {
	trial.joinMode("join-bridge")
	trial.admitRecipient(trial.request.Deadline, nil)
	denyExactRingingCancel(trial, request)
	if trial.api("uuid_exists "+trial.request.Agent) != "true" || trial.api("uuid_exists "+trial.request.Recipient) != "true" ||
		trial.api("poutine_callback_guard check-bridge "+trial.request.Attempt) != "+OK bridge-allowed" {
		trial.t.Fatal("losing signed Cancel altered the answered native pair")
	}
	trial.killBridgeLeg(trial.request.Recipient)
	trial.recipient.reply(trial.t, trial.recipient.await(trial.t, trial.ctx, "BYE"), 200)
	trial.hangupRecipient()
	if reply := trial.api(request.command("cancel-unbridged-status", trial.station.key)); reply != nativeRingingCancelUnconfirmed {
		trial.t.Fatalf("answered protected leg acquired a native Cancel latch: %q", reply)
	}
}

func denyExactRingingCancel(trial *protectedRecipientTrial, request ringingCancelNativeRequest) {
	trial.t.Helper()
	if reply := trial.api(request.command("cancel-unbridged", trial.station.key)); reply != nativeRingingCancelUnconfirmed {
		trial.t.Fatalf("denied native Cancel received unexpected response: %q", reply)
	}
}

func denyRingingCancelWitness(trial *protectedRecipientTrial, witness *callbackstationqa.CancelUnbridgedWitness, request ringingCancelNativeRequest) {
	trial.t.Helper()
	if reply := trial.api(request.command("cancel-unbridged-status", trial.station.key)); reply != nativeRingingCancelUnconfirmed {
		trial.t.Fatalf("nonwinning native path produced Cancel proof: %q", reply)
	}
	if fact, err := witness.AwaitRecipient(trial.ctx); err == nil || fact != (callbackstationqa.CancelUnbridgedFact{}) {
		trial.t.Fatalf("nonwinning native path produced a corroborated Cancel fact: %+v, %v", fact, err)
	}
}
