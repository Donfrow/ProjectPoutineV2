package main

import (
	_ "embed"
	"encoding/json"
	"strings"
)

//go:embed prepark07.json
var preParkPins []byte

//go:embed prepark07.sql
var preParkProof string

var prePark07 = func() recoveryTarget {
	var pins map[string]string
	if err := json.Unmarshal(preParkPins, &pins); err != nil {
		panic(err)
	}
	return recoveryTarget{sealedPrePark: true, pins: pins, planIssued: pins["issuedAt"], planDeadline: pins["deadline"],
		relaySize: 482, relayHash: "6379d71ebe2e88ccc06c48ad57056c63be0607081c65c80aa2efe6ccbdcb4322",
		readyHash:   "e2909e873bd8df8e6d51bb5e3a5ecb62b4158bebc04e130d7bd91f33a9a95cc3",
		terminalLeg: "db271c0e-4283-400b-8023-8edf6914d598", terminalMicro: 1797887642749191}
}()

func prePark07Gate() string {
	return sealedGate(preParkProof)
}

func sealedGate(proof string) string {
	// Trial recovery already sealed enrollment, browser and claim credentials.
	// The witness authorization is still present until runtime drain.
	gate := strings.Replace(claimGateSQL, "AND a.enabled AND l.enabled AND i.enabled", "AND NOT a.enabled AND NOT l.enabled AND i.enabled", 1)
	gate = strings.Replace(gate, "h.armed_at,c.settled_at IS NULL", "h.armed_at,g.purpose='witness' AND c.settled_at IS NULL", 1)
	return strings.Replace(gate, "FOR UPDATE OF", " AND ("+proof+")\nFOR UPDATE OF", 1)
}
