package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func TestCallbackBookingTimeResolvesOriginalCivilInstant(t *testing.T) {
	zone := func(name string) *time.Location {
		t.Helper()
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		return loc
	}
	parse := func(value string) time.Time {
		t.Helper()
		instant, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			t.Fatal(err)
		}
		return instant
	}
	now := parse("2000-01-01T00:00:00Z")
	newYork, business := zone("America/New_York"), zone("Asia/Kathmandu")
	for _, tt := range []struct {
		name, text, want string
		customer         *time.Location
		clock            time.Time
	}{
		{name: "explicit overrides both zones", text: "2027-01-01T01:20:30.123456+02:00", want: "2026-12-31T23:20:30.123456Z", customer: time.Local},
		{name: "customer fold uses earliest instant", text: "2026-11-01T01:30:00", want: "2026-11-01T05:30:00Z", customer: newYork},
		{name: "later repeat cannot replace past first occurrence", text: "2026-11-01T01:30:00", customer: newYork, clock: parse("2026-11-01T06:00:00Z")},
		{name: "customer local gap", text: "2026-03-08T02:30:00", customer: newYork},
		{name: "business with quarter hour offset", text: "2027-01-01T01:20:00", want: "2026-12-31T19:35:00Z"},
		{name: "half-hour fold", text: "2026-04-05T01:45:00", want: "2026-04-04T14:45:00Z", customer: zone("Australia/Lord_Howe")},
		{name: "skipped day", text: "2011-12-30T12:00:00", customer: zone("Pacific/Apia")},
		{name: "invalid customer zone does not fall back", text: "2027-01-01T01:20:00", customer: time.Local},
		{name: "exact trusted instant", text: "2000-01-01T00:00:00Z", want: "2000-01-01T00:00:00Z"},
		{name: "invalid leap day", text: "2027-02-29T01:20:00Z"},
		{name: "unknown offset", text: "2027-01-01T01:20:00-00:00"},
		{name: "microsecond precision ceiling", text: "2027-01-01T01:20:00.1234567Z"},
		{name: "database year spill", text: "9999-12-31T23:59:59-01:00"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clock := tt.clock
			if clock.IsZero() {
				clock = now
			}
			got, ok := resolveCallbackBookingTime(tt.text, CallbackBookingPreviewPolicy{Now: clock, CustomerZone: tt.customer, BusinessZone: business})
			if tt.want == "" {
				if ok || !got.IsZero() {
					t.Fatalf("invalid booking resolved to %s", got)
				}
			} else if !ok || got.Location() != time.UTC || !got.Equal(parse(tt.want)) {
				t.Fatalf("expected %s, got %s (valid %t)", tt.want, got, ok)
			}
		})
	}
}

func TestCallbackBookingPreviewKeepsLiveCallbackFenced(t *testing.T) {
	graph := callbackGraph()
	graph.Nodes[3].Config = json.RawMessage(`{"queueId":"` + fixtureQueue + `","callAtVariable":"bookTime"}`)
	ctx := context.Background()
	input := PreviewInput{Graph: graph, VoiceEffects: true, Variables: map[string]json.RawMessage{"bookTime": json.RawMessage(`"2026-12-31T23:59:59.123456Z"`)}}
	policy := CallbackBookingPreviewPolicy{Now: time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)}
	if len(ValidateVoiceGraph(graph)) == 0 || Preview(ctx, input).Status != "invalid_graph" {
		t.Fatal("preview configuration reached the live validator")
	}
	if pending := PreviewCallbackBooking(ctx, input, policy); pending.Status != VoiceEffectPending || pending.CallbackBookedFor != nil {
		t.Fatalf("an unconfirmed Menu produced a booked result: %+v", pending)
	}
	input.VoiceOutcomes = map[string]VoiceOutcome{"confirm": VoiceChosen}
	result := PreviewCallbackBooking(ctx, input, policy)
	if result.Status != CallbackBookingPreviewed || result.CallbackBookedFor == nil ||
		result.CallbackBookedFor.Format(time.RFC3339Nano) != "2026-12-31T23:59:59.123456Z" || result.CallbackQueueID != "" || result.CallbackVariables != nil {
		t.Fatalf("expected one preview-only instant: %+v", result)
	}
	input.VoiceSecureVariables = map[string]string{"bookTime": "scalar"}
	result = PreviewCallbackBooking(ctx, input, policy)
	body, _ := json.Marshal(result)
	if result.Status != EnqueuePlanned || result.Trace[3].Exit != "failure" || result.CallbackBookedFor != nil || strings.Contains(string(body), "bookTime") {
		t.Fatalf("secure booking value escaped the configured failure path: %+v", result)
	}
	delete(input.VoiceSecureVariables, "bookTime")
	input.VoiceOutcomes["unrelated"] = VoiceChosen
	if invalid := PreviewCallbackBooking(ctx, input, policy); invalid.Status != "invalid_input" || invalid.CallbackBookedFor != nil {
		t.Fatalf("unexpected Menu history kept a booked result: %+v", invalid)
	}
}
