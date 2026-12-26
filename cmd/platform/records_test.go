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
	if f, err := recordFilter("view=people&search=brfewster"); err != nil || f.View != "people" || f.Search != "brfewster" {
		t.Fatal(f, err)
	}
	for _, suffix := range []string{"&view=receipts", "&from=x", "&tenantId=foo", "&userId=bar", "&agentId=x",
		"&search=brfewster", "&where=[]&where=[]", "&where=%0A", "&where=",
		"&cursor=", "&cursor=abc%00", "&zone=%zz", "&queueId=" + strings.Repeat("q", coreRequestLimit)} {
		if _, err := recordFilter(query + suffix); err != operations.ErrInput {
			t.Error("invalid query accepted")
		}
	}
	for _, query := range []string{"view=people", "view=people&search=Alex&to=2026-11-04", "view=people&search=Alex&where=[]", "view=people&x=1"} {
		if _, err := recordFilter(query); err != operations.ErrInput {
			t.Error("mixed directory request accepted")
		}
	}
}
