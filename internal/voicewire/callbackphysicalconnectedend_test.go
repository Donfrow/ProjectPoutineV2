package voicewire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/wirejson"
)

func TestCallbackPhysicalConnectedEndClaimExactScope(t *testing.T) {
	bridge := time.Date(2026, 12, 8, 12, 30, 8, 216000, time.UTC)
	setup := bridge.Add(time.Second)
	requested := setup
	deadline := setup.Add(2 * time.Second)
	connected := deadline.Add(time.Second)
	reply := CallbackPhysicalConnectedEndClaimResponse{
		Outcome: "stored", Tenant: "5a9f77a9-1fb6-450d-bb6e-e7469d9eb0e9", Attempt: "085825e4-0542-4d44-a06d-a912101a8b48",
		Runtime: "533e900f-0e03-446a-abe8-f272966b8ba0", Request: "c816bbb4-ad81-4ba3-9b90-affba0f400a1",
		BridgeGrantID: "69c7b1fb-b90b-4a54-94b9-525b4ec5620f", SwitchCore: "1472f4af-ece3-45c1-a39a-a975a7907298",
		AdapterBoot: "1457f4af-ece3-45c1-a39a-a975a7907298", Station: "1492f4af-ece3-45c1-a39a-a975a7907298",
		Recipient: "1474f4af-ece3-45c1-a39a-a975a7907298", TokenDigest: strings.Repeat("a", 64), BridgeSequence: 40,
		BridgeCommitAt: &bridge, RequestedAt: &requested, Deadline: &deadline,
		ConnectedLeaseID: "69c7b1fb-b90b-4a54-94b9-525b4ec5520f", ConnectedScopeDigest: strings.Repeat("b", 64),
		SetupUntil: &setup, ConnectedUntil: &connected,
	}
	raw, err := json.Marshal(reply)
	var decoded CallbackPhysicalConnectedEndClaimResponse
	if err != nil || !wirejson.Decode(raw, &decoded) {
		t.Fatal("joined End claim is not accepted by the strict private decoder")
	}
	scope, valid := decoded.Scope()
	if !valid || scope.ConnectedLeaseID != reply.ConnectedLeaseID || scope.ConnectedScopeDigest != reply.ConnectedScopeDigest ||
		scope.SetupUntil != setup || scope.ConnectedUntil != connected || !decoded.Matches(scope.ClaimRequest()) {
		t.Fatal("joined End claim did not preserve the exact promoted scope")
	}
	raw, err = json.Marshal(scope)
	var plan CallbackPhysicalConnectedEndScope
	if err != nil || !wirejson.Decode(raw, &plan) || plan != scope {
		t.Fatal("joined End plan did not survive canonical decoding")
	}

	earlyRequest := setup.Add(-time.Microsecond)
	earlyCutoff := deadline.Add(-time.Microsecond)
	for _, test := range []struct {
		name   string
		mutate func(*CallbackPhysicalConnectedEndClaimResponse)
	}{
		{name: "legacy claim shape", mutate: func(r *CallbackPhysicalConnectedEndClaimResponse) {
			r.ConnectedLeaseID, r.ConnectedScopeDigest, r.SetupUntil, r.ConnectedUntil = "", "", nil, nil
		}},
		{name: "zero scope digest", mutate: func(r *CallbackPhysicalConnectedEndClaimResponse) { r.ConnectedScopeDigest = strings.Repeat("0", 64) }},
		{name: "pre-setup request", mutate: func(r *CallbackPhysicalConnectedEndClaimResponse) { r.RequestedAt = &earlyRequest }},
		{name: "deadline beyond connected cutoff", mutate: func(r *CallbackPhysicalConnectedEndClaimResponse) { r.ConnectedUntil = &earlyCutoff }},
		{name: "replay with full scope", mutate: func(r *CallbackPhysicalConnectedEndClaimResponse) { r.Outcome = "replayed" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalid := reply
			test.mutate(&invalid)
			if _, valid := invalid.Scope(); valid {
				t.Fatal("invalid joined End claim was executable")
			}
		})
	}
	raw, err = json.Marshal(CallbackPhysicalConnectedEndClaimResponse{Outcome: "replayed"})
	if err != nil || string(raw) != `{"outcome":"replayed"}` {
		t.Fatal("joined End replay carried executable metadata")
	}
}
