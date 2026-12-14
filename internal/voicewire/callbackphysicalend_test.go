package voicewire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestCallbackPhysicalEndClaimSeparatesFirstScopeFromReplay(t *testing.T) {
	const tenant = "5a9f77a9-1fb6-450d-bb6e-e7469d9eb0e9"
	const attempt = "085825e4-0542-4d44-a06d-a912101a8b48"
	const request = "c816bbb4-ad81-4ba3-9b90-affba0f400a1"
	const runtime = "533e900f-0e03-446a-abe8-f272966b8ba0"
	bridge := time.Date(2026, 12, 8, 12, 30, 8, 216000, time.UTC)
	requested, deadline := bridge.Add(320*time.Millisecond), bridge.Add(850*time.Millisecond)
	input := CallbackPhysicalEndClaimRequest{Tenant: tenant, Attempt: attempt, Runtime: runtime, Request: request}
	output := CallbackPhysicalEndClaimResponse{Outcome: "stored", Tenant: tenant, Attempt: attempt, Runtime: runtime, Request: request,
		BridgeGrantID: "69c7b1fb-b90b-4a54-94b9-525b4ec5620f", SwitchCore: "1472f4af-ece3-45c1-a39a-a975a7907298",
		AdapterBoot: "1457f4af-ece3-45c1-a39a-a975a7907298", Station: "1492f4af-ece3-45c1-a39a-a975a7907298",
		Recipient: "1474f4af-ece3-45c1-a39a-a975a7907298", TokenDigest: strings.Repeat("a", 64), BridgeSequence: 40,
		BridgeCommitAt: &bridge, RequestedAt: &requested, Deadline: &deadline}
	scope, valid := output.Scope()
	if !valid || !output.Matches(input) || scope.ClaimRequest() != input || !scope.Deadline.Equal(deadline) {
		t.Fatal("first End reply did not preserve its complete scope and clipped deadline")
	}
	replayed := CallbackPhysicalEndClaimResponse{Outcome: "replayed"}
	raw, err := json.Marshal(replayed)
	if err != nil || string(raw) != `{"outcome":"replayed"}` || replayed.Matches(input) {
		t.Fatal("replayed End reply carries executable metadata")
	}
	output.Outcome = "replayed"
	if _, ok := output.Scope(); ok {
		t.Fatal("replay interpreted as fresh End authority")
	}
	output.Outcome, output.Request = "stored", output.BridgeGrantID
	if output.Matches(input) {
		t.Fatal("sibling End request accepted")
	}
}
