package voicewire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/wirejson"
)

func TestUpgradePreservesPendingObservationIdentity(t *testing.T) {
	const pending = `{"version":1,"kind":"open","binding":"11111111-1111-4111-8111-111111111111","observation":"22222222-2222-4222-8222-222222222222","at":"2026-12-01T15:00:00Z"}`
	var event Event
	if err := json.Unmarshal([]byte(pending), &event); err != nil || !event.Valid() {
		t.Fatalf("existing pending observation did not decode: %v", err)
	}
	if actual := event.ID(); actual != "81fcc7a0372b6f53b2c039248270a14ca61caa333837913aa9afdda1ffe6a519" {
		t.Fatalf("pending event would lose its existing receipt: %s", actual)
	}
	encoded, err := json.Marshal(event)
	if err != nil || string(encoded) != pending {
		t.Fatalf("existing canonical payload changed: %s (%v)", encoded, err)
	}
}

func TestStationFactContainsOnlyDigest(t *testing.T) {
	const stationCode = "749301a6cff8e39c1a2797a7aa202bf5"
	digest, ok := StationDigest(stationCode)
	event := Event{
		Version: Version, Kind: "station", Binding: "11111111-1111-4111-8111-111111111111",
		Observation: "22222222-2222-4222-8222-222222222222", Core: "33333333-3333-4333-8333-333333333333",
		Leg: "44444444-4444-4444-8444-444444444444", At: time.Now(), TokenDigest: digest,
	}
	encoded, err := json.Marshal(event)
	if !ok || !event.Valid() || err != nil || strings.Contains(string(encoded), stationCode) {
		t.Fatalf("station event exposed or lost its digest")
	}
	event.TokenDigest = stationCode
	if event.Valid() {
		t.Fatal("raw station code was accepted as a digest")
	}
}

func TestEndCommandStrictWireRoundTrip(t *testing.T) {
	command := EndCommand{
		BridgeCommand: BridgeCommand{
			Attempt: "11111111-1111-4111-8111-111111111111", Observation: "22222222-2222-4222-8222-222222222222",
			Core: "33333333-3333-4333-8333-333333333333", Caller: "44444444-4444-4444-8444-444444444444",
			Station: "55555555-5555-4555-8555-555555555555", Deadline: time.Now().UTC().Truncate(time.Microsecond),
		},
		Request: "66666666-6666-4666-8666-666666666666",
	}
	encoded, err := json.Marshal(command)
	var received EndCommand
	if err != nil || !wirejson.Decode(encoded, &received) || !received.Valid() || received != command {
		t.Fatal("the strict decoder did not recover the claimed End command")
	}
}
