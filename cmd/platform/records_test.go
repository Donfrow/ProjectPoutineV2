package main

import (
	"strings"
	"testing"

	"projectpoutinev2/internal/operations"
)

func TestREP2RecordFilter(t *testing.T) {
	const query = "view=visits&from=2026-11-01&to=2026-11-02&zone=America%2FToronto"
	if f, err := recordFilter(query + "&outcome=timeout"); err != nil || f.Zone != "America/Toronto" || f.View != "visits" || f.Outcome != "timeout" {
		t.Fatal(f, err)
	}
	for _, suffix := range []string{"&view=receipts", "&from=x", "&tenantId=foo", "&userId=bar", "&agentId=x",
		"&cursor=", "&cursor=abc%00", "&zone=%zz", "&queueId=" + strings.Repeat("q", coreRequestLimit)} {
		if _, err := recordFilter(query + suffix); err != operations.ErrInput {
			t.Error("invalid query accepted")
		}
	}
}
