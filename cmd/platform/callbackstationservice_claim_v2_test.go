package main

import (
	"database/sql"
	"encoding/json"
	"testing"
	"time"
)

func TestCallbackStationClaimV2RejectsUnexpectedReplayAuthority(t *testing.T) {
	replay := callbackStationServiceClaimV2Record{outcome: "replayed"}
	input := callbackStationServiceClaim{Tenant: "00000000-0000-4000-8000-000000000001"}
	result, ok := replay.response(input)
	body, err := json.Marshal(result)
	if !ok || err != nil || string(body) != `{"outcome":"replayed"}` {
		t.Fatalf("valid replay did not omit all authority: %q, %v", body, err)
	}
	for _, injectUnexpectedValue := range []func(*callbackStationServiceClaimV2Record){
		func(record *callbackStationServiceClaimV2Record) {
			record.tenant = sql.NullString{String: input.Tenant, Valid: true}
		},
		func(record *callbackStationServiceClaimV2Record) { record.adapter = sql.NullString{Valid: true} },
		func(record *callbackStationServiceClaimV2Record) { record.tokenDigest = []byte{} },
		func(record *callbackStationServiceClaimV2Record) {
			record.issuedAt = sql.NullTime{Time: time.Now(), Valid: true}
		},
		func(record *callbackStationServiceClaimV2Record) {
			record.deadline = sql.NullTime{Time: time.Now(), Valid: true}
		},
	} {
		invalid := replay
		injectUnexpectedValue(&invalid)
		if result, ok := invalid.response(input); ok || result != (callbackStationServiceClaimV2Response{}) {
			t.Fatal("replay accepted unexpected authority from SQL")
		}
	}
}
