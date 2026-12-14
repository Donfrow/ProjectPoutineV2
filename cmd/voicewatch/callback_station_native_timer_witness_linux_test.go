//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/callbackstationqa"
)

func TestNativeCallbackStationTimerWitnessQualification(t *testing.T) {
	if os.Getenv("V2_VOICE_CALLBACK_STATION_TIMER_WITNESS_QA") != "1" {
		t.Skip("requires the disposable protected callback timer witness switch")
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
		{"signed and raw recipient evidence with separately witnessed Agent terminal", qualifyNoAnswerWitnessExact},
		{"native report drop leaves no typed recipient evidence", qualifyNoAnswerWitnessDroppedReport},
		{"closing the witness before recipient terminal defeats an otherwise valid signed result", qualifyNoAnswerWitnessLostRecipient},
		{"closing the witness after recipient does not synthesize an Agent terminal", qualifyNoAnswerWitnessLostStation},
	} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario.name, func(t *testing.T) {
			trial := openProtectedRecipientTrial(t, ctx, password, 8*time.Second)
			scenario.run(trial)
			trial.closeStation()
			trial.assertDrained()
		}) {
			return
		}
	}
}

func qualifyNoAnswerWitnessExact(trial *protectedRecipientTrial) {
	witness := openTrackedNoAnswerWitness(trial)
	scope, park, token := stationNoAnswerWitnessConfig(trial)
	broken := token
	broken.MAC = "not-a-native-MAC"
	if wrong, err := callbackstationqa.OpenNoAnswerWitness(trial.ctx, scope, park, broken); err == nil || wrong != nil {
		if wrong != nil {
			_ = wrong.Close()
		}
		trial.t.Fatal("malformed timer read token opened an independent native subscription")
	}
	wrongScope := scope
	wrongScope.Recipient = scope.Station
	if wrong, err := callbackstationqa.OpenNoAnswerWitness(trial.ctx, wrongScope, park, token); err == nil || wrong != nil {
		if wrong != nil {
			_ = wrong.Close()
		}
		trial.t.Fatal("ambiguous protected legs opened a timer witness")
	}
	wrongToken := token
	wrongMAC, err := hex.DecodeString(token.MAC)
	if err != nil || len(wrongMAC) != 32 {
		trial.t.Fatal("fixture did not provide a canonical native read MAC")
	}
	wrongMAC[0] ^= 1
	wrongToken.MAC = hex.EncodeToString(wrongMAC)
	untrusted, err := callbackstationqa.OpenNoAnswerWitness(trial.ctx, scope, park, wrongToken)
	if err != nil || untrusted == nil {
		trial.t.Fatal("invalid-signature control did not establish its independent raw event stream")
	}
	defer untrusted.Close()

	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	terminal := ringing.completeCancellation(false)
	verifyNoAnswerWitnessRecipient(trial, witness, ringing, terminal)
	denyNoAnswerWitnessRecipient(trial, untrusted)
	if trial.api("uuid_exists "+trial.request.Agent) != "true" {
		trial.t.Fatal("typed recipient evidence unexpectedly closed the independently owned Agent")
	}
	station := closeAndObserveNoAnswerStation(trial)
	verifyNoAnswerWitnessStation(trial, witness, station)
	trial.t.Log("independent typed recipient evidence matched the signed timer and raw native terminal, and the Agent terminal matched its own raw event")
}

func qualifyNoAnswerWitnessDroppedReport(trial *protectedRecipientTrial) {
	witness := openTrackedNoAnswerWitness(trial)
	ringing := startStationTimerTrialWithReportControl(trial, 3, 5, 0, true, true)
	terminal := ringing.completeCancellation(false)
	if terminal.cause != "NO_ANSWER" || terminal.sequence <= ringing.progress.sequence {
		trial.t.Fatal("drop-proof control did not retain the actual raw native recipient timeout")
	}
	requireStationTimerUnconfirmed(trial, ringing.read)
	denyNoAnswerWitnessRecipient(trial, witness)
	station := closeAndObserveNoAnswerStation(trial)
	verifyNoAnswerWitnessStation(trial, witness, station)
	trial.t.Log("genuine raw recipient timeout without published native attestation produced no typed fact")
}

func qualifyNoAnswerWitnessLostRecipient(trial *protectedRecipientTrial) {
	witness := openTrackedNoAnswerWitness(trial)
	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	if err := witness.Close(); err != nil {
		trial.t.Fatal("could not close the independent witness before recipient terminal")
	}
	terminal := ringing.completeCancellation(false)
	requireStationNativeTimerFact(ringing, terminal)
	denyNoAnswerWitnessRecipient(trial, witness)
	_ = closeAndObserveNoAnswerStation(trial)
	denyNoAnswerWitnessStation(trial, witness)
	trial.t.Log("native signed reporting and a separate ESL subscriber confirmed the timeout, while the closed witness returned no typed substitute")
}

func qualifyNoAnswerWitnessLostStation(trial *protectedRecipientTrial) {
	witness := openTrackedNoAnswerWitness(trial)
	ringing := startStationTimerTrial(trial, 3, 5, 0, true)
	terminal := ringing.completeCancellation(false)
	verifyNoAnswerWitnessRecipient(trial, witness, ringing, terminal)
	if err := witness.Close(); err != nil {
		trial.t.Fatal("could not close the independent witness before Agent terminal")
	}
	_ = closeAndObserveNoAnswerStation(trial)
	denyNoAnswerWitnessStation(trial, witness)
	trial.t.Log("typed recipient evidence did not supply a substitute for a subsequently unobserved Agent terminal")
}

func stationNoAnswerWitnessConfig(trial *protectedRecipientTrial) (callbackstationqa.BridgeScope, callbackstationqa.NativeFact, callbackstationqa.NoAnswerReadToken) {
	trial.t.Helper()
	var digest [32]byte
	if n, err := hex.Decode(digest[:], []byte(trial.permit.digest)); err != nil || n != len(digest) {
		trial.t.Fatal("exact protected station digest was unavailable for timer witness")
	}
	read := nativeStationTimerRead(trial)
	fields := strings.Fields(read.signed(trial.station.key))
	if len(fields) != 10 || len(fields[9]) != 64 {
		trial.t.Fatal("could not extract the exact pre-signed read-only timer token")
	}
	scope := callbackstationqa.BridgeScope{
		Generation: trial.permit.generation, Attempt: trial.request.Attempt, Station: trial.request.Agent,
		Recipient: trial.request.Recipient, Digest: digest, Deadline: trial.request.Deadline,
	}
	park := callbackstationqa.NativeFact{Sequence: int64(trial.agentPark.sequence), At: trial.status.commit.UTC()}
	return scope, park, callbackstationqa.NoAnswerReadToken{Boot: read.boot, Runtime: read.runtime, MAC: fields[9]}
}

func openTrackedNoAnswerWitness(trial *protectedRecipientTrial) *callbackstationqa.NoAnswerWitness {
	trial.t.Helper()
	scope, park, token := stationNoAnswerWitnessConfig(trial)
	witness, err := callbackstationqa.OpenNoAnswerWitness(trial.ctx, scope, park, token)
	if err != nil || witness == nil {
		trial.t.Fatalf("could not subscribe the independent timer witness before recipient dispatch: %v", err)
	}
	trial.t.Cleanup(func() { _ = witness.Close() })
	return witness
}

func verifyNoAnswerWitnessRecipient(trial *protectedRecipientTrial, witness *callbackstationqa.NoAnswerWitness, ringing stationRingingTimerTrial, raw qaCallbackNative) {
	trial.t.Helper()
	signed, _ := requireStationNativeTimerFact(ringing, raw)
	fact, err := witness.AwaitRecipient(trial.ctx)
	if err != nil || fact.Terminal.Sequence != int64(raw.sequence) || !fact.Terminal.At.Equal(raw.at) ||
		fact.TimerUTCMicros != signed.timer.UnixMicro() || fact.TimerUTCMicros >= trial.request.Deadline.UnixMicro() {
		trial.t.Fatalf("typed recipient witness did not match independent raw and signed timer evidence: %+v, %v", fact, err)
	}
}

func closeAndObserveNoAnswerStation(trial *protectedRecipientTrial) qaCallbackNative {
	trial.t.Helper()
	trial.closeStation()
	return trial.await("independent Agent HangupComplete after protected SIP BYE", func(event qaCallbackNative) bool {
		return event.kind == "CHANNEL_HANGUP_COMPLETE" && event.leg == trial.request.Agent && event.core == trial.request.Core &&
			event.context == "voice-callback-station" && event.direction == "inbound"
	})
}

func verifyNoAnswerWitnessStation(trial *protectedRecipientTrial, witness *callbackstationqa.NoAnswerWitness, raw qaCallbackNative) {
	trial.t.Helper()
	fact, err := witness.AwaitStation(trial.ctx)
	if err != nil || fact.Sequence != int64(raw.sequence) || !fact.At.Equal(raw.at) || raw.sequence <= trial.agentPark.sequence {
		trial.t.Fatalf("separate Agent no-answer witness did not match its own native terminal: %+v, %v", fact, err)
	}
}

func denyNoAnswerWitnessRecipient(trial *protectedRecipientTrial, witness *callbackstationqa.NoAnswerWitness) {
	trial.t.Helper()
	ctx, cancel := context.WithTimeout(trial.ctx, 2*time.Second)
	defer cancel()
	if fact, err := witness.AwaitRecipient(ctx); err == nil || fact != (callbackstationqa.NoAnswerFact{}) {
		trial.t.Fatalf("without independent native corroboration a typed recipient fact was returned: %+v, %v", fact, err)
	}
}

func denyNoAnswerWitnessStation(trial *protectedRecipientTrial, witness *callbackstationqa.NoAnswerWitness) {
	trial.t.Helper()
	ctx, cancel := context.WithTimeout(trial.ctx, time.Second)
	defer cancel()
	if fact, err := witness.AwaitStation(ctx); err == nil || fact != (callbackstationqa.NativeFact{}) {
		trial.t.Fatalf("an unobserved Agent terminal was returned: %+v, %v", fact, err)
	}
}
