package main

import (
	_ "embed"
	"encoding/json"
	"strings"

	"projectpoutinev2/deploy/voice/callback332/recoverpark"
)

//go:embed parked08.json
var parkedPins []byte

var parked08 = func() recoveryTarget {
	var pins map[string]string
	if err := json.Unmarshal(parkedPins, &pins); err != nil {
		panic(err)
	}
	return recoveryTarget{sealedPrePark: true, pins: pins, planIssued: pins["issuedAt"], planDeadline: pins["deadline"],
		relaySize: 482, relayHash: "788de25fb21f4c641aa456040c90e587d826c88110840a3f1827138eed622e1c",
		readyHash:   "67329c4a6ce1b5ccd58c3e9ebeca6a3fcc3dd056af9fd53d308c614b63cb4703",
		terminalLeg: "d7d95778-7248-4cdb-8968-58a198ba3908", terminalMicro: 1797888741416514}
}()

func parked08Gate() string {
	const absent = "AND NOT EXISTS (SELECT FROM v2_voice.callback_station_park_checkpoints z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))"
	gate := sealedGate(recoverpark.Original())
	return strings.Replace(gate, absent, "AND pe.recipient_id='f25fd9b1-55d9-40fc-9bd9-a08e79e9844e'", 1)
}

//go:embed eligible09.json
var eligiblePins []byte

var eligible09 = func() recoveryTarget {
	var pins map[string]string
	if err := json.Unmarshal(eligiblePins, &pins); err != nil {
		panic(err)
	}
	return recoveryTarget{sealedPrePark: true, pins: pins, planIssued: pins["issuedAt"], planDeadline: pins["deadline"],
		relaySize: 482, relayHash: "ca4cdd213f6f71221caec0a21cf20b2574b1a5f63d321646ced2d6f4590975ed",
		readyHash:   "732006fb90bba228f43b7cb86ceab3b0473ecd0e9311a4f08c19579945ba7f2d",
		terminalLeg: "da8fbd07-d5a8-45ab-b4dc-f4a2c0899626", terminalMicro: 1797889638920663}
}()

func eligible09Gate() string {
	// The immutable 09 proof binds the Park and the one expired eligibility.
	// Every subsequent custody, grant and join exclusion remains in force.
	gate := sealedGate(recoverpark.Eligible09())
	for _, table := range []string{"callback_station_park_checkpoints", "callback_recipient_eligibilities"} {
		absent := "AND NOT EXISTS (SELECT FROM v2_voice." + table + " z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))"
		gate = strings.Replace(gate, absent, "AND EXISTS (SELECT FROM v2_voice."+table+" z WHERE (z.tenant_id,z.attempt_id)=(m.tenant_id,m.attempt_id))", 1)
	}
	return gate
}
