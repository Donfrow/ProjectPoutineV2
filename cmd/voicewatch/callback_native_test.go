package main

import (
	"context"
	"errors"
	native "projectpoutinev2/internal/callbacknative"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestPrivateDialogExpiryAndEnd(t *testing.T) {
	t.Setenv("V2_CALLBACK_CONNECTED_V2", "false")
	original := time.Now().Add(30 * time.Second)
	if !privateDialogCutoff(native.Dispatch{Deadline: original}).Equal(original) {
		t.Fatal("legacy changed")
	}
	t.Setenv("V2_CALLBACK_CONNECTED_V2", "true")
	synctest.Test(t, func(t *testing.T) {
		d := native.Dispatch{Deadline: time.Now().Add(30 * time.Second)}
		if !privateDialogCutoff(d).Equal(d.Deadline.Add(15 * time.Minute)) {
			t.Fatal("bad hard stop")
		}
		time.Sleep(2 * time.Minute)
		if dispatchPrivate(t.Context(), d, testBoot, func(bool) bool { t.Fatal("reauthorized"); return true }, func(string) (string, error) { t.Fatal("redial"); return "", nil }, func() bool { return true }) {
			t.Fatal("late admission")
		}
		claim := privateEnd{testAttempt, testStation, testRecipient, witnessTestCore, time.Now().Add(5 * time.Second)}
		responses := []string{witnessTestCore, testBoot, testAttempt, testAttempt, "v2-callback-recipient", testStation, testRecipient}
		kills := 0
		api := func(command string) (string, error) {
			if len(responses) == 0 {
				if command != "uuid_kill "+testStation+" NORMAL_CLEARING" {
					t.Fatal(command)
				}
				kills++
				return "+OK", nil
			}
			v := responses[0]
			responses = responses[1:]
			return v, nil
		}
		claim.execute(t.Context(), testBoot, api)
		time.Sleep(6 * time.Second)
		claim.execute(t.Context(), testBoot, api)
		if kills != 1 {
			t.Fatal("wrong End count")
		}
	})
}

func TestPrivateCallbackDispatch(t *testing.T) {
	const boot = "10000000-0000-4000-8000-000000000001"
	for _, tc := range []struct {
		fault          string
		dials, bridges int
		ok             bool
	}{
		{"", 1, 1, true}, {"core", 0, 0, false}, {"occupied", 0, 0, false}, {"lost-session", 0, 0, false}, {"lost-write", 1, 0, false}, {"revoked", 1, 0, false}, {"expired", 0, 0, false}, {"missing-peer", 1, 1, false},
	} {
		t.Run(tc.fault, func(t *testing.T) {
			d := native.Dispatch{Attempt: "10000000-0000-4000-8000-000000000002", StationLeg: "10000000-0000-4000-8000-000000000003", RecipientLeg: "10000000-0000-4000-8000-000000000004", SwitchCore: "10000000-0000-4000-8000-000000000005", Deadline: time.Now().Add(10 * time.Second), Target: "sip:123@10.1.1.1:5060"}
			if tc.fault == "expired" {
				d.Deadline = time.Now().Add(-time.Second)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dials, bridges := 0, 0
			consumed, authorized := false, false
			fence := func(first bool) bool {
				if first {
					if consumed || tc.fault == "lost-session" {
						return false
					}
					consumed = true
					return true
				}
				authorized = consumed && tc.fault != "revoked"
				return authorized
			}
			api := func(cmd string) (string, error) {
				switch {
				case cmd == "global_getvar core_uuid":
					if tc.fault == "core" {
						return boot, nil
					}
					return d.SwitchCore, nil
				case strings.HasSuffix(cmd, " poutine_station_attempt"), strings.HasSuffix(cmd, " poutine_callback_attempt"):
					return d.Attempt, nil
				case strings.HasSuffix(cmd, " poutine_station_generation"):
					return boot, nil
				case strings.HasSuffix(cmd, " current_application"):
					return "park", nil
				case strings.HasSuffix(cmd, " poutine_voice_observer"):
					return "v2-callback-recipient", nil
				case strings.HasSuffix(cmd, " bridge_uuid"):
					if bridges == 0 {
						return "_undef_", nil
					}
					if strings.Contains(cmd, d.StationLeg) {
						return d.RecipientLeg, nil
					}
					if tc.fault == "missing-peer" {
						cancel()
						return "_undef_", nil
					}
					return d.StationLeg, nil
				case cmd == "uuid_exists "+d.RecipientLeg:
					if tc.fault == "occupied" {
						return "true", nil
					}
					return "false", nil
				case strings.HasPrefix(cmd, "originate "):
					if !consumed || strings.Contains(cmd, d.Target) || !strings.Contains(cmd, "sofia/voice-callback-guard/sip:recipient@127.0.0.1:5078 ") {
						t.Fatal("unsafe originate")
					}
					dials++
					if tc.fault == "lost-write" {
						return "", errors.New("ack lost")
					}
					return "+OK " + d.RecipientLeg, nil
				case cmd == "poutine_callback_guard status "+d.Attempt:
					return "+OK bridge-committed", nil
				case cmd == "poutine_callback_guard bridge "+d.Attempt+" ready":
					if !authorized {
						t.Fatal("unfenced bridge")
					}
					bridges++
					return "+OK bridge-queued", nil
				}
				t.Fatalf("unexpected command %q", cmd)
				return "", nil
			}
			ok := dispatchPrivate(ctx, d, boot, fence, api, func() bool { return consumed })
			if ok != tc.ok || dials != tc.dials || bridges != tc.bridges {
				t.Fatal(ok, dials, bridges)
			}
			if tc.fault == "lost-write" && (dispatchPrivate(ctx, d, boot, fence, api, func() bool { return consumed }) || dials != 1) {
				t.Fatal("repeated unknown dial")
			}
		})
	}
}
