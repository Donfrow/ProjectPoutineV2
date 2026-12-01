package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

const (
	testCoreID  = "2ac6a8f7-e7d6-4df9-9872-c72705ea187d"
	testLegID   = "bc3da8e5-2a70-479a-8e2a-4ee9ba5867aa"
	testEventAt = 1760000000123456
)

func testESLCallEvent(kind string) string {
	return fmt.Sprintf(`{"Event-Name":%q,"Core-UUID":%q,"Unique-ID":%q,"Event-Date-Timestamp":"%d","Call-Direction":"inbound","Caller-Destination-Number":"7002","Caller-Context":"voice-switch","variable_poutine_voice_observer":"v2-park","variable_sip_authorization":"should not be projected"}`,
		kind, testCoreID, testLegID, testEventAt)
}

func TestESLEventProjection(t *testing.T) {
	park := testESLCallEvent("CHANNEL_PARK")
	hangup := testESLCallEvent("CHANNEL_HANGUP_COMPLETE")
	heartbeat := fmt.Sprintf(`{"Event-Name":"HEARTBEAT","Core-UUID":%q,"Event-Date-Timestamp":"%d"}`, testCoreID, testEventAt)
	stamp := time.UnixMicro(testEventAt).UTC()
	for _, test := range []struct {
		name string
		body string
		want observationEvent
		fail bool
	}{
		{name: "park", body: park, want: observationEvent{Kind: "park", CoreID: testCoreID, LegID: testLegID, At: stamp}},
		{name: "hangup", body: eslAdd(hangup, `"Hangup-Cause":"NORMAL_CLEARING", "Hangup-Cause":"NORMAL_CLEARING"`),
			want: observationEvent{Kind: "hangup", CoreID: testCoreID, LegID: testLegID, At: stamp}},
		{name: "heartbeat", body: heartbeat, want: observationEvent{Kind: "heartbeat", CoreID: testCoreID, At: stamp}},
		{name: "admission park", body: admissionESL(park), want: observationEvent{Kind: "park", CoreID: testCoreID, LegID: testLegID, At: stamp, Admission: true}},
		{name: "admission caller hangup", body: admissionESL(eslAdd(hangup, `"Hangup-Cause":"NORMAL_CLEARING", "Hangup-Cause":"NORMAL_CLEARING", "variable_sip_hangup_disposition":"recv_bye"`)),
			want: observationEvent{Kind: "hangup", CoreID: testCoreID, LegID: testLegID, At: stamp, Admission: true, EndReason: "caller_hangup"}},
		{name: "admission switch timeout", body: admissionESL(eslAdd(hangup, `"Hangup-Cause":"ALLOTTED_TIMEOUT", "Hangup-Cause":"ALLOTTED_TIMEOUT", "variable_sip_hangup_disposition":"send_bye"`)),
			want: observationEvent{Kind: "hangup", CoreID: testCoreID, LegID: testLegID, At: stamp, Admission: true, EndReason: "switch_timeout"}},
		{name: "conflicting causes", body: admissionESL(eslAdd(hangup, `"Hangup-Cause":"ALLOTTED_TIMEOUT", "Hangup-Cause":"NORMAL_CLEARING", "variable_sip_hangup_disposition":"send_bye"`)),
			want: observationEvent{Kind: "hangup", CoreID: testCoreID, LegID: testLegID, At: stamp, Admission: true, EndReason: "unknown_hangup"}},
		{name: "ambiguous disposition", body: admissionESL(eslAdd(hangup, `"Hangup-Cause":"ALLOTTED_TIMEOUT", "variable_sip_hangup_disposition":"send_bye", "variable_sip_hangup_disposition":"recv_bye"`)),
			want: observationEvent{Kind: "hangup", CoreID: testCoreID, LegID: testLegID, At: stamp, Admission: true, EndReason: "unknown_hangup"}},
		{name: "route mismatch", body: strings.Replace(park, "7002", "7001", 1)},
		{name: "missing marker", body: strings.Replace(park, `"variable_poutine_voice_observer":"v2-park",`, "", 1)},
		{name: "wrong context", body: strings.Replace(park, "voice-switch", "other", 1)},
		{name: "wrong direction", body: strings.Replace(park, "inbound", "outbound", 1)},
		{name: "wrong event type", body: testESLCallEvent("CHANNEL_CREATE")},
		{name: "missing event name", body: "{}", fail: true},
		{name: "duplicate event name", body: strings.Replace(park, "{", `{"Event-Name":"HEARTBEAT",`, 1), fail: true},
		{name: "invalid leg ID", body: strings.Replace(park, testLegID, "not-a-uuid", 1), fail: true},
		{name: "invalid core ID", body: strings.Replace(heartbeat, testCoreID, "not-a-uuid", 1), fail: true},
		{name: "invalid timestamp", body: strings.Replace(heartbeat, `"1760000000123456"`, "null", 1), fail: true},
		{name: "trailing event", body: park + "{}", fail: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			event, err := decodeESLEvent([]byte(test.body))
			if (err != nil) != test.fail || event != test.want {
				t.Fatalf("event %#v, err %v", event, err)
			}
			if err != nil && strings.Contains(err.Error(), "should not be projected") {
				t.Fatal("error exposed an unselected field")
			}
		})
	}
}

func admissionESL(body string) string {
	return strings.Replace(strings.Replace(body, "7002", "7003", 1), eslObservationID, eslAdmissionID, 1)
}

func eslAdd(body, fields string) string {
	return strings.TrimSuffix(body, "}") + "," + fields + "}"
}

func TestESLFrameLimits(t *testing.T) {
	for _, input := range []string{
		"Content-Type: text/event-json\nContent-Length: -1\n\n",
		"Content-Type: text/event-json\nContent-Length: +1\n\nx",
		fmt.Sprintf("Content-Type: text/event-json\nContent-Length: %d\n\n", eslMaxBody+1),
		"Content-Type: text/event-json\nContent-Length: 3\n\nab",
		"Content-Type: text/event-json\nContent-Length: 1\ncontent-length: 1\n\nx",
		"X: " + strings.Repeat("x", eslMaxLine) + "\n\n",
		"Content-Type: text/event-json\nA: " + strings.Repeat("x", 3500) + "\nB: " + strings.Repeat("x", 3500) + "\nC: " + strings.Repeat("x", 3500) + "\nD: " + strings.Repeat("x", 3500) + "\n\n",
	} {
		r := bufio.NewReaderSize(strings.NewReader(input), eslMaxLine)
		if _, err := readESLFrame(r); err == nil {
			t.Fatalf("unbounded or malformed header accepted (input length %d)", len(input))
		}
	}
	const combined = "Content-Type: text/event-json\r\nContent-Length: 2\r\n\r\n{}Content-Type: auth/request\n\n"
	r := bufio.NewReaderSize(strings.NewReader(combined), eslMaxLine)
	if one, err := readESLFrame(r); err != nil || string(one.body) != "{}" {
		t.Fatalf("first frame %#v: %v", one, err)
	}
	if two, err := readESLFrame(r); err != nil || two.contentType != "auth/request" {
		t.Fatalf("second frame %#v: %v", two, err)
	}
}

func TestESLStreamUsesOnlyAuthAndSubscription(t *testing.T) {
	const okReply = "Content-Type: command/reply\nReply-Text: +OK accepted\n\n"
	password := strings.Repeat("a", 64)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, server := net.Pipe()
	defer client.Close()
	serverErr := make(chan error, 1)
	go func() {
		defer server.Close()
		serverErr <- func() error {
			if err := server.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				return err
			}
			if _, err := io.WriteString(server, "Content-Type: auth/request\n\n"); err != nil {
				return err
			}
			reader := bufio.NewReader(server)
			for _, want := range []string{"auth " + password + "\n\n", eslSubscription} {
				actual := make([]byte, len(want))
				if _, err := io.ReadFull(reader, actual); err != nil || string(actual) != want {
					return errors.New("unexpected ESL command")
				}
				if _, err := io.WriteString(server, okReply); err != nil {
					return err
				}
			}
			body := testESLCallEvent("CHANNEL_PARK")
			for _, part := range []string{
				fmt.Sprintf("Content-Type: text/event-json\nContent-Length: %d\n\n", len(body)),
				body[:4], body[4:],
			} {
				if _, err := io.WriteString(server, part); err != nil {
					return err
				}
			}
			if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
				return errors.New("expected cancellation without additional ESL commands")
			}
			return nil
		}()
	}()
	var ready bool
	var got observationEvent
	err := readESL(ctx, client, password, func() error {
		ready = true
		return nil
	}, func(event observationEvent) error {
		if !ready {
			return errors.New("event preceded subscription readiness")
		}
		got = event
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || got.Kind != "park" || got.LegID != testLegID {
		t.Fatalf("got %#v, err %v", got, err)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}
