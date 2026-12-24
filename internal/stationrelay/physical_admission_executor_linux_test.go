package stationrelay

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestPhysicalAdmissionExecutor(t *testing.T) {
	for _, scenario := range []struct {
		name               string
		edit               func(*voicewire.CallbackPhysicalTransferResponse, []executorNativeTestStep, *atomic.Bool) []executorNativeTestStep
		wantJoined         bool
		wantOriginated     bool
		handoffUnavailable bool
	}{
		{name: "one exact guarded transcript", wantJoined: true, wantOriginated: true},
		{name: "dropped grant has no native requests", handoffUnavailable: true},
		{name: "redacted replay has no native requests", edit: func(grant *voicewire.CallbackPhysicalTransferResponse, _ []executorNativeTestStep, _ *atomic.Bool) []executorNativeTestStep {
			*grant = voicewire.CallbackPhysicalTransferResponse{Outcome: "replayed"}
			return nil
		}},
		{name: "changed readiness digest has no native requests", edit: func(grant *voicewire.CallbackPhysicalTransferResponse, _ []executorNativeTestStep, _ *atomic.Bool) []executorNativeTestStep {
			grant.ReadinessDigest = strings.Repeat("e", 64)
			return nil
		}},
		{name: "wrong committed station denies join", edit: func(_ *voicewire.CallbackPhysicalTransferResponse, steps []executorNativeTestStep, _ *atomic.Bool) []executorNativeTestStep {
			steps[1].reply = strings.Replace(steps[1].reply, "a7b02255-1159-479c-bcda-509707494ac2", "4703e557-737d-487d-a00e-b880c5551cd0", 1)
			return steps[:2]
		}},
		{name: "lost join response prevents originate", edit: func(_ *voicewire.CallbackPhysicalTransferResponse, steps []executorNativeTestStep, _ *atomic.Bool) []executorNativeTestStep {
			steps[2].reply = ""
			return steps[:3]
		}},
		{name: "effective clock closes during originate authentication", wantJoined: true, edit: func(_ *voicewire.CallbackPhysicalTransferResponse, steps []executorNativeTestStep, advance *atomic.Bool) []executorNativeTestStep {
			steps[3].afterAuth = func() { advance.Store(true) }
			steps[3].command = ""
			return steps
		}},
		{name: "lost originate reply never retries", wantJoined: true, edit: func(_ *voicewire.CallbackPhysicalTransferResponse, steps []executorNativeTestStep, _ *atomic.Bool) []executorNativeTestStep {
			steps[3].reply = ""
			return steps
		}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			provision, grant, creds, steps := physicalAdmissionTestPlan()
			var advance atomic.Bool
			if scenario.edit != nil {
				steps = scenario.edit(&grant, steps, &advance)
			}
			if scenario.handoffUnavailable {
				steps = nil
			}
			native := newExecutorNativeTest(t, creds.ESLPassword, steps...)
			var readyCount, handoffCount, joinedCount, originatedCount int
			err := executePhysicalAdmission(t.Context(), provision, creds, func() { readyCount++ }, func() { joinedCount++ }, func() {
				originatedCount++
			}, func(_ context.Context, scope voicewire.CallbackPhysicalTransferScope) (voicewire.CallbackPhysicalTransferResponse, error) {
				handoffCount++
				if scope != provision.CallbackPhysicalTransferScope || readyCount != 1 {
					t.Error("native actor did not announce its prepared scope before handoff")
				}
				if scenario.handoffUnavailable {
					return voicewire.CallbackPhysicalTransferResponse{}, errors.New("test dropped grant")
				}
				return grant, nil
			}, native.dial, func() time.Time {
				if advance.Load() {
					return time.Now().Add(2 * time.Second)
				}
				return time.Now()
			})
			if (err == nil) != scenario.wantOriginated || handoffCount != 1 || readyCount != 1 ||
				(joinedCount == 1) != scenario.wantJoined || (originatedCount == 1) != scenario.wantOriginated ||
				native.dials.Load() != int64(len(steps)) {
				t.Fatalf("unexpected one-shot order: handoff=%d ready=%d joined=%d originated=%d native=%d/%d err=%v",
					handoffCount, readyCount, joinedCount, originatedCount, native.dials.Load(), len(steps), err)
			}
		})
	}
}

func TestPhysicalNoAnswerAdmissionExecutor(t *testing.T) {
	for _, scenario := range []struct {
		name         string
		deny         bool
		late         bool
		shortWrite   bool
		lateAuth     bool
		grantTooLong bool
	}{
		{name: "exact subscribed gate then one full write without reply"},
		{name: "witness denial", deny: true},
		{name: "witness consumes ringing margin", late: true},
		{name: "authentication consumes ringing margin", lateAuth: true},
		{name: "short originate write is not retried", shortWrite: true},
		{name: "grant exceeds Ready cutoff", grantTooLong: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			p, grant, creds, steps := physicalAdmissionTestPlan()
			p.PhysicalBridge = true
			readyUntil := p.IssuedAt.Add(voicewire.CallbackStationBrowserReadyLimit)
			join := strings.Join([]string{"station-v2 join-admission-window-physical", p.SwitchCore, p.Runtime, p.AdapterBoot,
				p.Attempt, p.StationTokenDigest, strconv.FormatInt(p.Deadline.UnixMicro(), 10),
				strconv.FormatInt(grant.ExecuteUntil.UnixMicro(), 10), p.Recipient, p.ReadinessNonce}, " ")
			steps[2].command = "api poutine_station_guard " + strings.TrimPrefix(join, "station-v2 ") + " " + physicalAdmissionTestMAC(creds, join)
			steps[3].reply = ""
			var advance atomic.Bool
			var ready, joined, gated, sent, writes int
			if scenario.deny || scenario.late {
				steps = steps[:3]
			}
			if scenario.lateAuth || scenario.shortWrite {
				steps[3].command = ""
			}
			if scenario.lateAuth {
				steps[3].afterAuth = func() { advance.Store(true) }
			}
			if scenario.grantTooLong {
				invalid := readyUntil.Add(time.Microsecond)
				grant.ExecuteUntil = &invalid
				steps = nil
			}
			native := newExecutorNativeTest(t, creds.ESLPassword, steps...)
			dial := func(ctx context.Context) (net.Conn, error) {
				conn, err := native.dial(ctx)
				if err == nil && native.dials.Load() == 4 && scenario.shortWrite {
					return shortPhysicalOriginateConn{Conn: conn, count: &writes}, nil
				}
				return conn, err
			}
			gate := func(ctx context.Context, scope PhysicalNoAnswerRecipientScope) error {
				gated++
				message := strings.Join([]string{"station-v2 physical-no-answer", p.SwitchCore, p.Runtime, p.AdapterBoot,
					p.Attempt, p.StationTokenDigest, grant.Station, p.Recipient, p.ReadinessNonce}, " ")
				want := PhysicalNoAnswerRecipientScope{
					CallbackNoAnswerScope: voicewire.CallbackNoAnswerScope{Tenant: p.Tenant, Runtime: p.Runtime,
						Attempt: p.Attempt, SwitchCore: p.SwitchCore, AdapterBoot: p.AdapterBoot},
					Station: grant.Station, Recipient: p.Recipient, ReadinessNonce: p.ReadinessNonce,
					OriginalDeadline: p.Deadline, ReadyUntil: readyUntil, TokenDigest: p.StationTokenDigest,
					ReadMAC: physicalAdmissionTestMAC(creds, message),
				}
				cutoff, bounded := ctx.Deadline()
				if scope != want || joined != 1 || native.dials.Load() != 3 || !bounded ||
					cutoff.After(readyUntil.Add(-physicalNoAnswerMinimumReady)) {
					t.Error("no-answer witness did not receive the exact bounded scope before forwarding")
				}
				if scenario.deny {
					return errors.New("fixture witness rejected")
				}
				if scenario.late {
					advance.Store(true)
				}
				return nil
			}
			err := executePhysicalNoAnswerAdmission(t.Context(), p, creds, readyUntil, gate,
				func() { ready++ }, func() { joined++ }, func() { sent++ },
				func(context.Context, voicewire.CallbackPhysicalTransferScope) (voicewire.CallbackPhysicalTransferResponse, error) {
					return grant, nil
				}, dial, func() time.Time {
					if advance.Load() {
						return readyUntil.Add(-physicalNoAnswerMinimumReady)
					}
					return time.Now()
				})
			wantSent := !scenario.deny && !scenario.late && !scenario.shortWrite && !scenario.lateAuth && !scenario.grantTooLong
			if ready != 1 || (joined == 1) == scenario.grantTooLong || (gated == 1) == scenario.grantTooLong ||
				(sent == 1) != wantSent || (err == nil) != wantSent || native.dials.Load() != int64(len(steps)) ||
				(writes == 1) != scenario.shortWrite {
				t.Fatalf("unexpected no-answer sequence: ready=%d joined=%d gated=%d sent=%d dials=%d writes=%d err=%v",
					ready, joined, gated, sent, native.dials.Load(), writes, err)
			}
		})
	}
}

type shortPhysicalOriginateConn struct {
	net.Conn
	count *int
}

func (conn shortPhysicalOriginateConn) Write(body []byte) (int, error) {
	if strings.HasPrefix(string(body), "api originate ") {
		(*conn.count)++
		return len(body) - 1, nil
	}
	return conn.Conn.Write(body)
}

func physicalAdmissionTestMAC(creds PhysicalAdmissionCredentials, message string) string {
	mac := hmac.New(sha256.New, creds.SigningKey[:])
	_, _ = mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil))
}

func physicalAdmissionTestPlan() (PhysicalAdmissionProvision, voicewire.CallbackPhysicalTransferResponse, PhysicalAdmissionCredentials, []executorNativeTestStep) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	original, effective := now.Add(5*time.Second), now.Add(900*time.Millisecond)
	p := PhysicalAdmissionProvision{
		CallbackPhysicalTransferScope: voicewire.CallbackPhysicalTransferScope{
			Tenant: "deb15dac-9ce4-414a-acf7-800ba0511a4f", Attempt: "cd7a495c-4160-48d2-8baf-6e636549c2d5",
			Runtime: "6f6f517a-7f63-4c27-b91f-0243380b403d", Request: "5c645d1d-8793-42ee-ac63-93e2095774ec",
			Recipient: "f5b8b498-a99e-4bdd-ad67-20f75517c02d", ReadinessNonce: "1f7e4b00-f1b7-4f60-a5d1-487aa5a95654",
			PlanDigest: strings.Repeat("d", 64), Challenge: "b1ba1b3b-21f3-4378-9ca4-e79812bc83b1", Deadline: original,
		},
		SwitchCore: "f591899a-5da3-43bc-b001-20b70137dc22", AdapterBoot: "75ac6be2-cd26-4fb3-a316-18cd206abcf0",
		StationTokenDigest: strings.Repeat("a", 64), ReadinessDigest: strings.Repeat("b", 64), IssuedAt: now.Add(-2 * time.Second),
	}
	grant := voicewire.CallbackPhysicalTransferResponse{
		Outcome: "stored", Tenant: p.Tenant, Attempt: p.Attempt, Runtime: p.Runtime, Request: p.Request,
		EligibilityID: "450f15b7-3ef2-4a3c-a3c7-b1fa8fca3502", SwitchCore: p.SwitchCore, AdapterBoot: p.AdapterBoot,
		Station: "a7b02255-1159-479c-bcda-509707494ac2", Recipient: p.Recipient, CustodyDigest: strings.Repeat("c", 64),
		ReadinessNonce: p.ReadinessNonce, ReadinessDigest: p.ReadinessDigest, OriginalDeadline: &original, ExecuteUntil: &effective,
	}
	creds := PhysicalAdmissionCredentials{ESLPassword: strings.Repeat("5", 64), SigningKey: sha256.Sum256([]byte("fixture only key"))}
	sign := func(command string) string {
		return "api poutine_station_guard " + command + " " + physicalAdmissionTestMAC(creds, "station-v2 "+command)
	}
	station := strings.Join([]string{p.SwitchCore, p.Runtime, p.AdapterBoot, p.Attempt, p.StationTokenDigest}, " ")
	steps := []executorNativeTestStep{
		{command: "api global_getvar core_uuid", reply: p.SwitchCore},
		{command: sign("status " + station + " 0 -"), reply: fmt.Sprintf("+OK station-status committed %s %d", grant.Station, now.Add(-time.Second).UnixMicro())},
		{command: sign("join-admission-window " + station + " " + strconv.FormatInt(original.UnixMicro(), 10) +
			" " + strconv.FormatInt(effective.UnixMicro(), 10) + " " + p.Recipient), reply: "+OK station-ok"},
		{command: "api originate {origination_uuid=" + p.Recipient + ",sip_invite_call_id=" + p.Recipient +
			",sip_h_X-Poutine-Callback-Attempt=" + p.Attempt + ",poutine_callback_attempt=" + p.Attempt +
			",poutine_voice_observer=v2-callback-recipient,ignore_early_media=true,originate_timeout=3,leg_timeout=3,hangup_after_bridge=true," +
			"absolute_codec_string=PCMU,poutine_callback_cutoff=" + strconv.FormatInt(original.Unix(), 10) +
			"}sofia/voice-callback-guard/sip:recipient@127.0.0.1:5078 7006 XML voice-callback-qualification", reply: "+OK " + p.Recipient},
	}
	return p, grant, creds, steps
}
