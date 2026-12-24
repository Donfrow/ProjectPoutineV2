package main

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	testStation     = "abc00000-0000-4000-8000-000000000001"
	testRecipient   = "abc00000-0000-4000-8000-000000000002"
	witnessTestCore = "abc00000-0000-4000-8000-000000000003"
	testBoot        = "abc00000-0000-4000-8000-000000000004"
	testAttempt     = "abc00000-0000-4000-8000-000000000005"
)

func stationFact(name string, n int) map[string]string {
	m := map[string]string{"Core-UUID": witnessTestCore, "Event-Name": name, "Unique-ID": testStation, "Event-Date-Timestamp": strconv.FormatInt(time.Now().UnixMicro(), 10), "Event-Sequence": strconv.Itoa(n)}
	if name == "CUSTOM" {
		m["Event-Subclass"] = "poutine::station-answer-commit"
		m["Poutine-Station-Attempt"] = testAttempt
		m["Poutine-Station-Generation"] = testBoot
		m["Poutine-Station-Commit-UTC"] = m["Event-Date-Timestamp"]
	} else {
		m["variable_poutine_station_attempt"] = testAttempt
		m["variable_poutine_station_generation"] = testBoot
		m["Call-Direction"] = "inbound"
		m["Caller-Context"] = "voice-callback-station"
		m["Answer-State"] = "answered"
	}
	return m
}
func TestPrivateStationWitness(t *testing.T) {
	var facts []string
	witness := callbackWitness{core: witnessTestCore, boot: testBoot, guard: func(f witnessFact) bool { return f.seq == 3 && !f.commit.IsZero() && f.leg == testStation }, record: func(f witnessFact) bool { facts = append(facts, f.kind); return true }}
	if witness.event(stationFact("CHANNEL_PARK", 3)) == nil {
		t.Fatal("uncommitted park")
	}
	for i, name := range []string{"CUSTOM", "CHANNEL_ANSWER", "CHANNEL_PARK", "CHANNEL_BRIDGE", "CHANNEL_HANGUP_COMPLETE"} {
		m := stationFact(name, i+1)
		if i == 3 {
			m["Bridge-A-Unique-ID"] = testStation
			m["Bridge-B-Unique-ID"] = testRecipient
		}
		if e := witness.event(m); e != nil {
			t.Fatal(name, e)
		}
	}
	m := stationFact("CHANNEL_HANGUP_COMPLETE", 6)
	delete(m, "variable_poutine_station_attempt")
	m["Call-Direction"] = "outbound"
	m["Unique-ID"] = testRecipient
	m["variable_poutine_callback_attempt"] = testAttempt
	m["variable_poutine_voice_observer"] = "v2-callback-recipient"
	if witness.event(m) != nil || strings.Join(facts, ",") != "park,bridge,station,recipient" {
		t.Fatal(facts)
	}
	m["Hangup-Cause"] = "NO_ANSWER"
	if witness.event(m) != nil || facts[4] != "unanswered" {
		t.Fatal(facts)
	}
	for cause, want := range map[string]string{"USER_BUSY": "busy", "CALL_REJECTED": "declined", "SWITCH_CONGESTION": "failed", "NORMAL_TEMPORARY_FAILURE": "failed", "NO_USER_RESPONSE": "unanswered"} {
		m["Hangup-Cause"] = cause
		if witness.event(m) != nil || facts[len(facts)-1] != want {
			t.Fatal(cause, facts)
		}
	}
	m["variable_answer_epoch"] = "1"
	if witness.event(m) != nil || facts[len(facts)-1] != "recipient" {
		t.Fatal("answered recipient reclassified")
	}
	m["Core-UUID"] = testBoot
	if witness.event(m) == nil {
		t.Fatal("foreign core")
	}
	for _, bad := range []string{`{"Unique-ID":"x","Unique-ID":"x"}`, `{"Hangup-Cause":"BUSY","Hangup-Cause":"NO_ANSWER"}`, `{}{}`} {
		if _, e := witnessFields([]byte(bad)); e == nil {
			t.Fatal("ambiguous observation")
		}
	}
}
func TestPrivateEndExactPair(t *testing.T) {
	d := privateEnd{testAttempt, testStation, testRecipient, witnessTestCore, time.Now().Add(time.Second)}
	for mismatch := -1; mismatch < 7; mismatch++ {
		expected := []string{witnessTestCore, testBoot, testAttempt, testAttempt, "v2-callback-recipient", testStation, testRecipient}
		calls, killed := 0, false
		d.execute(context.Background(), testBoot, func(cmd string) (string, error) {
			if strings.HasPrefix(cmd, "uuid_kill ") {
				if cmd != "uuid_kill "+testStation+" NORMAL_CLEARING" || calls != len(expected) {
					t.Fatal(cmd)
				}
				killed = true
				return "+OK", nil
			}
			i := calls
			calls++
			if i == mismatch {
				return "_undef_", nil
			}
			return expected[i], nil
		})
		if killed != (mismatch < 0) {
			t.Fatalf("wrong kill result at %d", mismatch)
		}
	}
}
