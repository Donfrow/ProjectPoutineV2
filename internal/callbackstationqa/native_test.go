//go:build linux && amd64 && callbackstationqa

package callbackstationqa

import (
	"bufio"
	"strings"
	"testing"
	"time"
)

const (
	testGeneration = "10000000-0000-4000-8000-000000000001"
	testAttempt    = "20000000-0000-4000-8000-000000000001"
	testChannel    = "30000000-0000-4000-8000-000000000001"
	otherChannel   = "30000000-0000-4000-8000-000000000002"
)

func TestParkEvidenceRequiresOrderedEventsAndExactGuardCommitment(t *testing.T) {
	commit := nativeEvent{Name: "CUSTOM", Subclass: commitSubclass, Channel: testChannel,
		Commit: testAttempt, CommitGen: testGeneration, CommitUTC: "1230000", Sequence: "10"}
	answer := nativeEvent{Name: "CHANNEL_ANSWER", Channel: testChannel, Context: nativeContext, Answer: "answered",
		Attempt: testAttempt, Generation: testGeneration, Sequence: "11"}
	park := answer
	park.Name, park.Sequence = "CHANNEL_PARK", "12"
	status := guardStatus{state: "committed", channel: testChannel, commit: time.UnixMicro(1230000)}
	deadline := status.commit.Add(time.Microsecond)
	proof := parkEvidence{seen: make(map[string]int64)}
	for _, event := range []nativeEvent{park, commit, answer} {
		if !event.matches(testGeneration, testAttempt) || proof.add(event) != nil {
			t.Fatalf("exact %s event rejected", event.Name)
		}
	}
	if !proof.confirms(status, deadline) || proof.confirms(status, status.commit) {
		t.Fatal("native commitment must strictly precede the cutoff")
	}
	wrongGuard := status
	wrongGuard.channel = otherChannel
	if proof.confirms(wrongGuard, deadline) || proof.add(answer) == nil {
		t.Fatal("sibling guard evidence or repeated Answer was accepted")
	}
	proof.seen["CHANNEL_ANSWER"] = 9
	if proof.confirms(status, deadline) {
		t.Fatal("Answer sequence preceding the native commitment was accepted")
	}
}

func TestTerminalEvidenceRequiresExactIdentityAndNativeTime(t *testing.T) {
	witness := parkedStation{generation: testGeneration, attempt: testAttempt, channel: testChannel,
		parkSequence: 12, commit: time.UnixMicro(1230000)}
	valid := nativeEvent{Name: "CHANNEL_HANGUP_COMPLETE", Channel: testChannel, Context: nativeContext,
		Attempt: testAttempt, Generation: testGeneration, Sequence: "13", At: "1234321"}
	at, err := witness.terminal(valid)
	if err != nil || at.UnixMicro() != 1234321 {
		t.Fatal("native terminal receipt did not preserve its exact timestamp")
	}
	for _, change := range []func(*nativeEvent){
		func(e *nativeEvent) { e.Channel = otherChannel },
		func(e *nativeEvent) { e.Context = "voice-switch" },
		func(e *nativeEvent) { e.Generation = testAttempt },
		func(e *nativeEvent) { e.Sequence = "12" },
		func(e *nativeEvent) { e.At = "1229999" },
		func(e *nativeEvent) { e.At = "+1234321" },
	} {
		bad := valid
		change(&bad)
		if _, err := witness.terminal(bad); err == nil {
			t.Fatal("mismatched terminal receipt was accepted")
		}
	}
}

func TestReadFrameRejectsAmbiguousOrOversizedHeaders(t *testing.T) {
	for _, raw := range []string{
		"Content-Type: text/event-json\nContent-Length: 3\ncontent-length: 3\n\nabc",
		"Content-Type: text/event-json\nContent-Length: -3\n\nabc",
		"Content-Type: text/event-json\nContent-Length: 999999\n\nabc",
		"Content-Type: text/event-json\nContent-Length: 4\n\nabc",
	} {
		if _, err := readFrame(bufio.NewReader(strings.NewReader(raw))); err == nil {
			t.Fatal("malformed ESL frame was accepted")
		}
	}
	entry, err := readFrame(bufio.NewReader(strings.NewReader("Content-Type: api/response\r\nContent-Length: 3\r\n\r\nabc")))
	if err != nil || entry.kind != "api/response" || string(entry.body) != "abc" {
		t.Fatal("bounded ESL frame could not be decoded")
	}
}
