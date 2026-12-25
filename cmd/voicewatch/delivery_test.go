package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

func TestDeliverySpoolRestartRetiresBeforeOpenOrPark(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Microsecond)
	spool, err := loadDeliverySpool(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.open(testCoreID, now); err != nil {
		t.Fatal(err)
	}
	open, _ := spool.next()
	park := observationEvent{Kind: "park", CoreID: testCore, LegID: testLegID, At: now, Admission: true}
	if err := spool.observe(park, now); err != nil {
		t.Fatal(err)
	}

	// A process crash can occur before the first receipt. The persisted active
	// generation lets the replacement fence the old open and park first.
	spool, err = loadDeliverySpool(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.retire(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := spool.open(testCoreID, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	event, ok := spool.next()
	if !ok || event.Kind != "retire" || event.Observation != open.Observation {
		t.Fatalf("retirement must precede queued events after restart: %+v", event)
	}
	if err := spool.acknowledge(voicewire.Receipt{ID: event.ID(), Outcome: "retired"}); err != nil {
		t.Fatal(err)
	}
	replayed, ok := spool.next()
	if !ok || replayed.ID() != open.ID() || len(spool.state.Pending) != 3 {
		t.Fatalf("unacknowledged open and park were lost: %+v", spool.state)
	}
}

func TestDeliverySpoolRetiresAfterRejectedActiveOpen(t *testing.T) {
	for _, outcome := range []string{"stale", "retired", "conflict", "disabled"} {
		t.Run(outcome, func(t *testing.T) {
			dir := t.TempDir()
			now := time.Now().UTC().Truncate(time.Microsecond)
			spool, err := loadDeliverySpool(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := spool.open(testCoreID, now.Add(-25*time.Hour)); err != nil {
				t.Fatal(err)
			}
			open, _ := spool.next()
			park := observationEvent{Kind: "park", CoreID: testCore, LegID: testLegID, At: now, Admission: true}
			if err := spool.observe(park, now); err != nil {
				t.Fatal(err)
			}
			if err := spool.acknowledge(voicewire.Receipt{ID: open.ID(), Outcome: outcome}); err != nil {
				t.Fatal(err)
			}

			spool, err = loadDeliverySpool(dir)
			if err != nil {
				t.Fatal(err)
			}
			if spool.state.Active != nil {
				t.Fatal("receiver-rejected observation remains active")
			}
			if err := spool.open(testCoreID, now); err != nil {
				t.Fatal(err)
			}
			if spool.state.Active.Observation == open.Observation {
				t.Fatal("replacement stream reused the rejected observation")
			}
			event, ok := spool.next()
			if !ok || event.Kind != "retire" || event.Observation != open.Observation || len(spool.state.Pending) != 3 {
				t.Fatalf("rejected observation must retire before replay or replacement open: %+v", event)
			}
		})
	}
}

func TestDeliverySpoolPrioritizesKnownEndAndRetiresOnPressure(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Microsecond)
	spool, err := loadDeliverySpool(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := spool.open(testCoreID, now); err != nil {
		t.Fatal(err)
	}
	open, _ := spool.next()
	if err := spool.acknowledge(voicewire.Receipt{ID: open.ID(), Outcome: "accepted"}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= deliveryParkLimit; i++ {
		event := observationEvent{Kind: "park", CoreID: testCore, LegID: testLeg(i), At: now, Admission: true}
		if err := spool.observe(event, now); err != nil {
			t.Fatal(err)
		}
	}
	ended := observationEvent{Kind: "hangup", CoreID: testCore, LegID: testLeg(1), At: now.Add(time.Second), Admission: true, EndReason: "caller_hangup"}
	if err := spool.observe(ended, now); err != nil {
		t.Fatal(err)
	}
	event, ok := spool.next()
	if !ok || event.Kind != "end" || event.Leg != ended.LegID {
		t.Fatalf("a known end should precede a queued park: %+v", event)
	}
	overflow := observationEvent{Kind: "park", CoreID: testCore, LegID: testLeg(deliveryParkLimit + 1), At: now, Admission: true}
	if err := spool.observe(overflow, now); err != nil {
		t.Fatal(err)
	}

	spool, err = loadDeliverySpool(dir)
	if err != nil {
		t.Fatal(err)
	}
	event, ok = spool.next()
	if !ok || event.Kind != "retire" || event.Observation != open.Observation || spool.state.Active != nil ||
		spool.state.LastPressure == nil || len(spool.state.Pending) != deliveryParkLimit+2 {
		t.Fatalf("missing retirement or queued events after persisted pressure: %+v", event)
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestDeliveryRequiresReceiptForExactEvent(t *testing.T) {
	event := voicewire.Event{Version: 1, Binding: testCoreID, Observation: testLegID, At: time.Now(), Kind: "open"}
	for _, test := range []struct {
		name string
		id   string
		code int
		ok   bool
	}{
		{name: "durable receipt", id: event.ID(), code: http.StatusOK, ok: true},
		{name: "wrong identity", id: strings.Repeat("f", 64), code: http.StatusOK},
		{name: "transient response", id: event.ID(), code: http.StatusServiceUnavailable},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
				var sent voicewire.Event
				body, err := io.ReadAll(req.Body)
				if err != nil || !wirejson.Decode(body, &sent) || sent.ID() != event.ID() ||
					req.URL.Scheme != "https" || req.URL.Hostname() != voicewire.ServerName ||
					req.URL.Path != voicewire.Path || req.Method != http.MethodPost {
					t.Fatalf("voice client sent an unexpected request: %v", req.URL)
				}
				raw, err := json.Marshal(voicewire.Receipt{ID: test.id, Outcome: "accepted"})
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: test.code, Body: io.NopCloser(strings.NewReader(string(raw)))}, nil
			})}
			_, err := deliverVoiceEvent(context.Background(), client, event)
			if (err == nil) != test.ok {
				t.Fatalf("durable receipt outcome did not match: %v", err)
			}
		})
	}
}
