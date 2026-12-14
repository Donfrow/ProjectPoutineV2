//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestNativeCallbackStationAdmissionWindow(t *testing.T) {
	if os.Getenv("V2_CALLBACK_STATION_ADMISSION_WINDOW_QA") != "1" {
		t.Skip("requires the disposable protected station and recipient profiles")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("missing disposable ESL identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), qaCallbackTestLimit)
	defer cancel()
	for index, scenario := range []struct {
		name string
		mode string
		run  func(*protectedRecipientTrial)
	}{
		{"window requires signed ARM opt-in", "ready", denyStationAdmissionWindowWithoutOptIn},
		{"exact shorter native admission and zero bridge", "ready-windowed", qualifyEarlierStationAdmission},
		{"native queued send crosses shorter window without INVITE", "ready-windowed-hold-send", denyStationAdmissionWindowAfterNativeQueue},
		{"timely kernel INVITE cannot be admitted after shorter window", "ready-windowed", denyStationAdmissionWindowAfterWireArrival},
	} {
		if index > 0 {
			qaWait(t, ctx, 1100*time.Millisecond)
		}
		if !t.Run(scenario.name, func(t *testing.T) {
			trialCtx, stop := context.WithTimeout(ctx, 12*time.Second)
			t.Cleanup(stop)
			trial := openModeProtectedRecipientTrial(t, trialCtx, password, 8*time.Second, scenario.mode, nil)
			scenario.run(trial)
			trial.closeStation()
			trial.assertDrained()
			trial.assertNoBridge()
		}) {
			return
		}
	}
}

func signedStationAdmissionWindow(q *protectedRecipientTrial, boot string, permit stationPermitWitness, effective time.Time, recipient string) string {
	arguments := strings.Join([]string{"join-admission-window", boot, q.station.runtime, permit.generation, permit.attempt,
		permit.digest, strconv.FormatInt(permit.cutoff.UnixMicro(), 10), strconv.FormatInt(effective.UnixMicro(), 10), recipient}, " ")
	mac := hmac.New(sha256.New, q.station.key)
	_, _ = mac.Write([]byte("station-v2 " + arguments))
	return "poutine_station_guard " + arguments + " " + hex.EncodeToString(mac.Sum(nil))
}

func stationAdmissionWindowCutoff(q *protectedRecipientTrial, duration time.Duration) time.Time {
	q.t.Helper()
	effective := time.Now().Add(duration).Truncate(time.Microsecond)
	if !effective.Add(time.Second).Before(q.permit.cutoff) {
		q.t.Fatal("fixture could not isolate shorter recipient authority from the original station deadline")
	}
	return effective
}

func requireStationAdmissionWindowReply(q *protectedRecipientTrial, command, want string) {
	q.t.Helper()
	if reply := q.api(command); reply != want {
		q.t.Fatalf("unexpected native admission-window result %q, want %q", reply, want)
	}
}

func requireStationWindowStillCommitted(q *protectedRecipientTrial, effective time.Time) {
	q.t.Helper()
	if now := time.Now(); now.Before(effective) || !now.Before(q.permit.cutoff) {
		q.t.Fatal("fixture did not isolate shorter expiry inside the original station window")
	}
	status := q.station.awaitState(q.t, q.permit, "committed", 250*time.Millisecond)
	if status != q.status || !time.Now().Before(q.permit.cutoff) || q.api("uuid_exists "+q.request.Agent) != "true" {
		q.t.Fatal("shorter recipient expiry disturbed the original parked station")
	}
}

func denyStationAdmissionWindowWithoutOptIn(q *protectedRecipientTrial) {
	effective := stationAdmissionWindowCutoff(q, 2*time.Second)
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, q.station.boot, q.permit, effective, q.request.Recipient), "-ERR station-identity")
	q.assertNoSend(q.originate())
}

func qualifyEarlierStationAdmission(q *protectedRecipientTrial) {
	effective := stationAdmissionWindowCutoff(q, 2300*time.Millisecond)
	for _, verb := range []string{"join", "join-bridge"} {
		requireStationAdmissionWindowReply(q, signedStationJoin(q.station, verb, q.station.boot, q.permit, q.request.Recipient), "-ERR station-identity")
	}
	wrongOriginal := q.permit
	wrongOriginal.cutoff = wrongOriginal.cutoff.Add(time.Microsecond)
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, q.station.boot, wrongOriginal, effective, q.request.Recipient), "-ERR station-identity")
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, qaCallbackUUID(q.t), q.permit, effective, q.request.Recipient), "-ERR station-auth")
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, q.station.boot, q.permit, q.permit.cutoff.Add(time.Microsecond), q.request.Recipient), "-ERR station-auth")
	expired := time.Now().Add(-25 * time.Millisecond)
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, q.station.boot, q.permit, expired, q.request.Recipient), "-ERR station-expired")
	requireStationWindowStillCommitted(q, expired)
	command := signedStationAdmissionWindow(q, q.station.boot, q.permit, effective, q.request.Recipient)
	tampered := strings.Replace(command, " "+strconv.FormatInt(effective.UnixMicro(), 10)+" ",
		" "+strconv.FormatInt(effective.Add(time.Microsecond).UnixMicro(), 10)+" ", 1)
	requireStationAdmissionWindowReply(q, tampered, "-ERR station-auth")
	requireStationAdmissionWindowReply(q, command, "+OK station-ok")
	requireStationAdmissionWindowReply(q, command, "-ERR station-used")
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, q.station.boot, q.permit, effective, qaCallbackUUID(q.t)), "-ERR station-used")
	q.assertBridgeDenied()
	q.admitRecipient(q.request.Deadline, nil)
	decision := q.recipient.permit.decisions[0]
	if !decision.arrival.at.Before(effective) || !decision.at.Before(effective) {
		q.t.Fatal("recipient establishment did not use timely wire receipt and native admission")
	}
	q.assertBridgeDenied()
	q.killBridgeLeg(q.request.Recipient)
	q.recipient.reply(q.t, q.recipient.await(q.t, q.ctx, "BYE"), 200)
	q.hangupRecipient()
	q.assertOriginate(q.originate(), "-ERR ")
	q.assertDialCount(1)
}

func denyStationAdmissionWindowAfterNativeQueue(q *protectedRecipientTrial) {
	effective := stationAdmissionWindowCutoff(q, 1550*time.Millisecond)
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, q.station.boot, q.permit, effective, q.request.Recipient), "+OK station-ok")
	originate := q.originate()
	q.awaitGuardStatus("waiting-window")
	if !time.Now().Before(effective) {
		q.t.Fatal("queued test send did not reach the native pre-send hold before the earlier deadline")
	}
	q.awaitGuardStatus("denied-expired")
	requireStationWindowStillCommitted(q, effective)
	q.assertNoSend(originate)
	q.assertBridgeDenied()
	q.t.Log("native send entered while the shorter window was live and crossed its cutoff with zero wire INVITEs")
}

func denyStationAdmissionWindowAfterWireArrival(q *protectedRecipientTrial) {
	effective := stationAdmissionWindowCutoff(q, 1600*time.Millisecond)
	requireStationAdmissionWindowReply(q, signedStationAdmissionWindow(q, q.station.boot, q.permit, effective, q.request.Recipient), "+OK station-ok")
	var submitted bool
	permit := q.recipientPermit(func(command string, arrival qaCallbackArrival) string {
		if !arrival.at.Before(effective.Add(-qaReceiveClockTolerance)) || !arrival.readAt.Before(effective) {
			q.t.Fatal("recipient did not observe real kernel receipt before its shorter window")
		}
		qaWait(q.t, q.ctx, time.Until(effective)+25*time.Millisecond)
		requireStationWindowStillCommitted(q, effective)
		submitted = true
		return q.tryNativeAdmission(command)
	})
	originate := q.originate()
	q.recipient.observe(q.t, time.Until(effective)+250*time.Millisecond)
	if !submitted || permit.accepted || len(permit.decisions) == 0 || permit.decisions[0].reason != "-ERR recipient-denied-expired" ||
		permit.decisions[0].at.Before(effective) || !permit.decisions[0].at.Before(q.permit.cutoff) || len(q.recipient.inviteArrivals) == 0 ||
		len(q.recipient.requests) != 0 || len(q.recipient.replies) != 0 {
		q.t.Fatalf("timely wire INVITE did not reach an actual shorter-cutoff admission denial: %+v", permit.decisions)
	}
	if q.api("uuid_exists "+q.request.Recipient) == "true" {
		q.killBridgeLeg(q.request.Recipient)
	}
	q.hangupRecipient()
	q.assertOriginate(originate, "-ERR ")
	q.assertDialCount(0)
	q.assertBridgeDenied()
	for _, event := range q.seen {
		if q.nativeRecipient(event) {
			switch event.kind {
			case "CHANNEL_PROGRESS", "CHANNEL_PROGRESS_MEDIA", "CHANNEL_ANSWER", "CHANNEL_PARK":
				q.t.Fatalf("expired native admission produced unexpected recipient %s", event.kind)
			}
		}
	}
	q.t.Log("kernel arrival preceded the effective cutoff and trusted native admission later denied while the original station remained parked")
}
