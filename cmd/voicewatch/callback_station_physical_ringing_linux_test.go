//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

func TestNativePhysicalCallbackRinging(t *testing.T) {
	if os.Getenv("V2_CALLBACK_DISPOSABLE_PHYSICAL_RINGING") != "1" {
		t.Skip("requires a disposable deny-all physical ringing switch")
	}
	marker, err := os.ReadFile("/voice-runtime/fresh-claim-retire-fixture")
	if err != nil || string(marker) != "disposable-terminal-claim" || os.Geteuid() != 65532 || os.Getegid() != 65532 {
		t.Fatal("unrecognized isolated physical ringing fixture")
	}
	password := os.Getenv("V2_VOICE_CALLBACK_QA_PASSWORD")
	admissionKey := readFixtureNativeHex(t, "/voice-runtime/station-recipient-admission-key")
	for _, tc := range []struct {
		name         string
		readyWindow  time.Duration
		sipCode      int
		proveTimeout bool
		stockTiming  bool
		dispatchRoom time.Duration
	}{
		{name: "exact 180 and native first winner", readyWindow: 4500 * time.Millisecond, sipCode: 180, proveTimeout: true},
		{name: "exact 180 with stock fallback timeouts", readyWindow: 4500 * time.Millisecond, sipCode: 180, proveTimeout: true, stockTiming: true},
		{name: "installed-length recipient runway with stock fallback", readyWindow: 4500 * time.Millisecond, sipCode: 180,
			proveTimeout: true, stockTiming: true, dispatchRoom: 2974 * time.Millisecond},
		{name: "true ringing without enough Ready time", readyWindow: 2100 * time.Millisecond, sipCode: 180},
		{name: "183 is outside the ringing proof", readyWindow: 4500 * time.Millisecond, sipCode: 183},
	} {
		if !t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
			t.Cleanup(cancel)
			readyAt := time.Now().UTC().Truncate(time.Microsecond)
			ready := readyAt.Add(tc.readyWindow)
			fixtureTenant := qaCallbackUUID(t)
			var claimIssuedAt time.Time
			signedMode := "ready-windowed-receipt-park-bridge-ringing-" + strconv.FormatInt(ready.UnixMicro(), 10)
			type stationCapture struct {
				receipt voicewire.CallbackNoAnswerStation
				err     error
			}
			stationProofs := make(chan stationCapture, 1)
			q := openModeProtectedRecipientTrial(t, ctx, password, 8*time.Second, signedMode,
				func(station *stationQualification, generation, _ string) stationPermitWitness {
					permit := newStationPermitWitness(t, generation)
					issued := time.Now().UTC().Truncate(time.Microsecond)
					claimIssuedAt = issued
					permit.cutoff = issued.Add(8 * time.Second)
					if !tc.proveTimeout {
						return permit
					}
					fields := strings.Fields(station.controlCommand("status", station.boot, permit, "-"))
					scope := stationrelay.Scope{Tenant: fixtureTenant, Attempt: permit.attempt, Runtime: station.runtime,
						Core: station.boot, Generation: generation, Digest: permit.digest, StatusMAC: fields[len(fields)-1],
						IssuedAt: issued, Deadline: permit.cutoff}
					listening := make(chan struct{})
					go func() {
						receipt, err := stationrelay.CapturePhysicalNoAnswerStation(ctx, scope, password, func() { close(listening) })
						stationProofs <- stationCapture{receipt, err}
					}()
					select {
					case <-listening:
					case failure := <-stationProofs:
						t.Fatal("could not prepare independent Agent witness:", failure.err)
					case <-ctx.Done():
						t.Fatal("independent Agent witness did not become ready")
					}
					// The local fixture creates a claim timestamp immediately
					// before ARM. Allow the native cached event clock to advance
					// before the test SIP stack can emit its first Station event.
					qaWait(t, ctx, 60*time.Millisecond)
					return permit
				})
			if tc.dispatchRoom != 0 {
				qaWait(t, q.ctx, max(0, time.Until(ready.Add(-tc.dispatchRoom))))
			}
			effective := stationAdmissionWindowCutoff(q, 900*time.Millisecond).UTC()
			permit := q.permit
			lease := qaCallbackUUID(t)
			identity := []string{q.station.boot, q.station.runtime, permit.generation, permit.attempt, permit.digest}
			join := append([]string{"join-admission-window-physical"}, identity...)
			join = append(join, strconv.FormatInt(permit.cutoff.UnixMicro(), 10), strconv.FormatInt(effective.UnixMicro(), 10), q.request.Recipient, lease)
			grantAt := time.Now().UTC().Truncate(time.Microsecond)
			requireStationAdmissionWindowReply(q, physicalRingingTestCommand(q, join), "+OK station-ok")
			read := append([]string{"physical-no-answer"}, identity...)
			read = append(read, q.request.Agent, q.request.Recipient, lease)
			proof := physicalRingingTestCommand(q, read)
			const unknown = "-ERR station-physical-no-answer-unconfirmed"
			requireStationAdmissionWindowReply(q, proof, unknown)
			type recipientCapture struct {
				evidence voicewire.CallbackNoAnswerRecipient
				err      error
			}
			recipientProof := make(chan recipientCapture, 1)
			listening := make(chan struct{})
			parts := strings.Fields(proof)
			recipientScope := stationrelay.PhysicalNoAnswerRecipientScope{
				CallbackNoAnswerScope: voicewire.CallbackNoAnswerScope{Tenant: fixtureTenant, Attempt: permit.attempt,
					Runtime: q.station.runtime, SwitchCore: q.station.boot, AdapterBoot: permit.generation},
				Station: q.request.Agent, Recipient: q.request.Recipient, ReadinessNonce: lease,
				OriginalDeadline: permit.cutoff.UTC(), ReadyUntil: ready, TokenDigest: permit.digest, ReadMAC: parts[len(parts)-1],
			}
			go func() {
				receipt, err := stationrelay.CapturePhysicalNoAnswerRecipient(ctx, recipientScope, password, func() { close(listening) })
				recipientProof <- recipientCapture{receipt, err}
			}()
			select {
			case <-listening:
			case failed := <-recipientProof:
				t.Fatal("production recipient witness did not become ready:", failed.err)
			case <-ctx.Done():
				t.Fatal("production recipient witness did not start")
			}

			outbound := qaCallbackOriginateCommand(q.request, protectedRecipientProfile, q.request.Deadline.Unix())
			if !tc.stockTiming {
				outbound = strings.Replace(outbound, ",originate_timeout=3,leg_timeout=3,", ",originate_timeout=4,leg_timeout=5,", 1)
			}
			originate := startStationNoAnswerOriginate(t, q, outbound)
			invite := q.recipient.await(t, q.ctx, "INVITE")
			if tc.dispatchRoom != 0 {
				if room := ready.Sub(invite.at); room > tc.dispatchRoom || room < tc.dispatchRoom-150*time.Millisecond {
					t.Fatalf("physical INVITE did not match the installed-like remaining Ready window: %s", room)
				}
			}
			plan := recipientProvenancePlan{SwitchCore: q.station.boot, Runtime: q.station.runtime,
				AdapterBoot: permit.generation, Attempt: permit.attempt, CapabilityDigest: permit.digest,
				Station: q.request.Agent, Recipient: q.request.Recipient, OriginalDeadline: permit.cutoff.UTC(), EffectiveDeadline: effective}
			requireStationAdmissionWindowReply(q, plan.command(admissionKey, "recipient-admit-receipt", invite.branch,
				strconv.FormatUint(invite.seq, 10), strconv.FormatInt(invite.at.UnixNano(), 10), hex.EncodeToString(invite.wireHash[:])), "+OK recipient-admitted")
			q.recipient.reply(t, invite, tc.sipCode)
			var progress qaCallbackNative
			if tc.sipCode == 180 {
				progress = q.await("protected physical recipient progress", func(event qaCallbackNative) bool {
					return event.kind == "CHANNEL_PROGRESS" && q.nativeRecipient(event)
				})
			}
			stopped := q.recipient.await(t, q.ctx, "CANCEL")
			if stopped.callID != invite.callID || stopped.branch != invite.branch || stopped.seq != invite.seq {
				t.Fatal("unauthorized SIP cancellation did not match the exact protected INVITE")
			}
			q.recipient.reply(t, stopped, 200)
			q.recipient.reply(t, invite, 487)
			ack := q.recipient.await(t, q.ctx, "ACK")
			if ack.callID != invite.callID || ack.branch != invite.branch || ack.seq != invite.seq {
				t.Fatal("terminal ACK did not match the original physical recipient transaction")
			}
			terminal := q.hangupRecipient()
			q.assertOriginate(originate, "-ERR ")
			if !tc.proveTimeout {
				requireStationAdmissionWindowReply(q, proof, unknown)
			} else {
				if terminal.cause != "NO_ANSWER" || progress.sequence <= q.agentPark.sequence ||
					terminal.sequence <= progress.sequence || !terminal.observedAt.Before(ready) {
					t.Fatalf("exact protected recipient terminal failed the Ready window: cause=%s remaining=%s", terminal.cause, ready.Sub(terminal.observedAt))
				}
				verifyPhysicalRingingTestProof(q, proof, invite, terminal, ready)
				wrongLease := append([]string(nil), read...)
				wrongLease[len(wrongLease)-1] = qaCallbackUUID(t)
				requireStationAdmissionWindowReply(q, physicalRingingTestCommand(q, wrongLease), unknown)
			}
			var nativeRecipient voicewire.CallbackNoAnswerRecipient
			select {
			case got := <-recipientProof:
				if tc.proveTimeout {
					if got.err != nil || !got.evidence.Valid() || got.evidence.Branch != invite.branch ||
						got.evidence.CSeq != uint32(invite.seq) || got.evidence.Terminal.Sequence != terminal.sequence ||
						got.evidence.Progress.Sequence != progress.sequence {
						t.Fatalf("production recipient witness did not match raw native evidence: %v", got.err)
					}
					nativeRecipient = got.evidence
				} else if got.err == nil {
					t.Fatal("production recipient witness accepted an unconfirmed case")
				}
			case <-ctx.Done():
				t.Fatal("production recipient witness did not settle")
			}
			q.closeStation()
			q.assertDrained()
			q.assertNoBridge()
			if tc.proveTimeout {
				select {
				case captured := <-stationProofs:
					a := captured.receipt
					if captured.err != nil || !a.Valid() || a.SwitchCore != q.station.boot || a.AdapterBoot != permit.generation ||
						a.Attempt != permit.attempt || a.Park.Leg != q.request.Agent || a.Terminal.Leg != q.request.Agent ||
						a.Park.Sequence != q.agentPark.sequence || a.Terminal.Sequence <= terminal.sequence {
						t.Fatalf("independent native Agent terminal did not match original Station: %v", captured.err)
					}
					if tc.dispatchRoom != 0 && os.Getenv("V2_CALLBACK_DISPOSABLE_PHYSICAL_RINGING_EXPORT") == "1" {
						payload := struct {
							Station           voicewire.CallbackNoAnswerStation   `json:"station"`
							Recipient         voicewire.CallbackNoAnswerRecipient `json:"recipient"`
							ReadyAt           time.Time                           `json:"readyAt"`
							ClaimIssuedAt     time.Time                           `json:"claimIssuedAt"`
							GrantAt           time.Time                           `json:"grantAt"`
							AdmissionDeadline time.Time                           `json:"admissionDeadline"`
						}{a, nativeRecipient, readyAt, claimIssuedAt, grantAt, effective}
						body, err := json.Marshal(payload)
						if err != nil {
							t.Fatal(err)
						}
						fmt.Printf("PHYSICAL_NO_ANSWER_EVIDENCE %s\n", body)
					}
				case <-ctx.Done():
					t.Fatal("independent native Agent terminal did not arrive")
				}
				verifyPhysicalRingingTestProof(q, proof, invite, terminal, ready)
			}
		}) {
			return
		}
	}
}

func physicalRingingTestCommand(q *protectedRecipientTrial, fields []string) string {
	body := strings.Join(fields, " ")
	mac := hmac.New(sha256.New, q.station.key)
	_, _ = mac.Write([]byte("station-v2 " + body))
	return "poutine_station_guard " + body + " " + hex.EncodeToString(mac.Sum(nil))
}

func verifyPhysicalRingingTestProof(q *protectedRecipientTrial, command string, invite qaCallbackSIPRequest,
	terminal qaCallbackNative, ready time.Time) {
	q.t.Helper()
	response := readPhysicalRingingTestProof(q, command)
	// Native reporting publishes the stock event before retaining its sequence.
	for attempts := 0; response == "-ERR station-physical-no-answer-unconfirmed" && attempts < 10; attempts++ {
		qaWait(q.t, q.ctx, 10*time.Millisecond)
		response = readPhysicalRingingTestProof(q, command)
	}
	reply := strings.Fields(response)
	if len(reply) != 10 || reply[0] != "+OK" || reply[1] != "station-physical-no-answer" ||
		reply[8] != invite.branch || reply[9] != strconv.FormatUint(invite.seq, 10) {
		q.t.Fatalf("unexpected physical ring proof: %q, recipient terminal %s after INVITE with %s to Ready",
			reply, terminal.observedAt.Sub(invite.at), ready.Sub(terminal.observedAt))
	}
	var progressUTC, progressMono, timerUTC, timerMono, endUTC int64
	var endSeq uint64
	n, err := fmt.Sscan(strings.Join(reply[2:8], " "), &progressUTC, &progressMono, &timerUTC, &timerMono, &endSeq, &endUTC)
	if err != nil || n != 6 || progressUTC < invite.at.UnixMicro() || progressMono <= 0 ||
		timerUTC >= ready.UnixMicro() || timerMono-progressMono < 2_000_000 ||
		timerUTC-progressUTC < 1_998_000 || endSeq != terminal.sequence || endUTC != terminal.at.UnixMicro() {
		q.t.Fatalf("physical timer did not match the ordered two-clock proof and the independently observed native B event: %v", reply)
	}
	q.t.Logf("genuine SIP 180 to native timer %s, native terminal before Ready by %s, raw terminal minus timer %s",
		time.Duration(timerMono-progressMono)*time.Microsecond, ready.Sub(terminal.observedAt),
		time.Duration(endUTC-timerUTC)*time.Microsecond)
}

func readPhysicalRingingTestProof(q *protectedRecipientTrial, command string) string {
	q.t.Helper()
	conn, reader, err := qaESL(q.ctx, q.password)
	if err != nil {
		q.t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(time.Second)); err != nil {
		q.t.Fatal(err)
	}
	body := "api " + command + "\n\n"
	if n, err := io.WriteString(conn, body); err != nil || n != len(body) {
		q.t.Fatal("could not send fixed physical readback request")
	}
	frame, err := readESLFrame(reader)
	if err != nil || frame.contentType != "api/response" || len(frame.body) > 512 {
		q.t.Fatal("could not read bounded physical evidence")
	}
	return strings.TrimSuffix(string(frame.body), "\n")
}
