package voicewire

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestCallbackStationClaimV2Wire(t *testing.T) {
	now := time.Date(2026, 12, 8, 14, 20, 21, 3000, time.UTC)
	issuedAt, deadline := now.Add(-time.Second), now.Add(time.Second)
	input := CallbackStationClaimV2Request{
		Tenant: "12345678-0000-4000-8000-000000000001", Attempt: "12345678-0000-4000-8000-000000000002",
		Runtime: "12345678-0000-4000-8000-000000000003", Request: "12345678-0000-4000-8000-000000000004",
	}
	stored := CallbackStationClaimV2Response{
		Outcome: "stored", Tenant: input.Tenant, Attempt: input.Attempt, Runtime: input.Runtime, Request: input.Request,
		Binding: "12345678-0000-4000-8000-000000000005", Queue: "12345678-0000-4000-8000-000000000006",
		SwitchCore: "12345678-0000-4000-8000-000000000007", AdapterBoot: "12345678-0000-4000-8000-000000000008",
		ObservationID: "12345678-0000-4000-8000-000000000009", TokenDigest: strings.Repeat("a", 64),
		IssuedAt: &issuedAt, Deadline: &deadline,
	}
	body, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	line := string(body) + "\n"
	linked := stored
	readyUntil := now.Add(500 * time.Millisecond)
	linked.BrowserReadyUntil = &readyUntil
	linkedBody, err := json.Marshal(linked)
	if err != nil {
		t.Fatal(err)
	}
	linkedLine := string(linkedBody) + "\n"
	for _, scenario := range []struct {
		name, data, outcome string
		at                  time.Time
	}{
		{"fresh", line, "stored", now},
		{"linked fresh", linkedLine, "stored", now},
		{"linked ready window elapsed", linkedLine, "", readyUntil},
		{"linked ready cutoff later than original", strings.Replace(linkedLine, readyUntil.Format(time.RFC3339Nano), deadline.Add(time.Second).Format(time.RFC3339Nano), 1), "", now},
		{"replay must omit browser ready cutoff", `{"outcome":"replayed","browserReadyUntil":"` + readyUntil.Format(time.RFC3339Nano) + `"}` + "\n", "", now},
		{"exact redacted replay", "{\"outcome\":\"replayed\"}\n", "replayed", deadline},
		{"replay carries authority", strings.Replace(line, "stored", "replayed", 1), "", now},
		{"changed scope", strings.Replace(line, input.Request, stored.Binding, 1), "", now},
		{"uppercase digest", strings.Replace(line, stored.TokenDigest, strings.ToUpper(stored.TokenDigest), 1), "", now},
		{"deadline elapsed", line, "", deadline},
		{"future issue time", line, "", issuedAt.Add(-time.Microsecond)},
		{"noncanonical", " " + line, "", now},
		{"oversize", line + strings.Repeat(" ", maxStationClaimV2AckBytes), "", now},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ack, err := decodeCallbackStationClaimV2([]byte(scenario.data), input, scenario.at)
			if scenario.outcome == "" {
				if err == nil || ack != (CallbackStationClaimV2Response{}) {
					t.Fatal("invalid response returned a claim")
				}
				return
			}
			if err != nil || ack.Outcome != scenario.outcome {
				t.Fatalf("exact %s response rejected: %v", scenario.outcome, err)
			}
		})
	}
	if response, err := ClaimCallbackStationV2(t.Context(), &http.Client{}, input); err == nil || response != (CallbackStationClaimV2Response{}) {
		t.Fatal("unscoped transport was able to submit a v2 claim")
	}
}
