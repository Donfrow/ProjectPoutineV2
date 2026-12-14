package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

func TestDecodePhysicalAdmissionProvision(t *testing.T) {
	const fixture = "87b1b161-c57b-4cfe-b2a9-47894f9365de"
	issued := time.Now().UTC().Truncate(time.Microsecond)
	provision := stationrelay.PhysicalAdmissionProvision{
		CallbackPhysicalTransferScope: voicewire.CallbackPhysicalTransferScope{
			Tenant: fixture, Attempt: fixture, Runtime: fixture, Request: fixture, ReadinessNonce: fixture, Challenge: fixture,
			Recipient: "6f6f517a-7f63-4c27-b91f-0243380b403d", PlanDigest: strings.Repeat("b", 64), Deadline: issued.Add(time.Second),
		},
		SwitchCore: fixture, AdapterBoot: fixture, StationTokenDigest: strings.Repeat("a", 64), ReadinessDigest: strings.Repeat("c", 64),
		IssuedAt: issued,
	}
	body, err := json.Marshal(provision)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := decodePhysicalAdmissionProvision(body)
	if !ok || got != provision {
		t.Fatal("exact flat provision did not round-trip")
	}
	for _, suffix := range []string{`,"host":"127.0.0.2"}`, `,"tenant":"` + fixture + `"}`, "}\n"} {
		if _, ok := decodePhysicalAdmissionProvision([]byte(string(body[:len(body)-1]) + suffix)); ok {
			t.Fatal("altered flat provision was accepted")
		}
	}
}
