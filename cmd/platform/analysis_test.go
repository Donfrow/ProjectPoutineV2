package main

import (
	"testing"

	"projectpoutinev2/internal/operations"
)

func TestAnalysisParameters(t *testing.T) {
	const good = "view=queues&from=2026-10-30&to=2026-11-01&zone=America%2FToronto"
	q, err := analysisParameters(good)
	if err != nil || q.View != "queues" || q.Interval != "day" || q.Zone != "America/Toronto" {
		t.Fatalf("defaults: %+v %v", q, err)
	}
	filtered, err := analysisParameters("view=agents&agent=Lee%20%26%20Co&channel=chat")
	if err != nil || filtered.Agent != "Lee & Co" || filtered.Channel != "chat" {
		t.Fatalf("agent and channel filters: %+v %v", filtered, err)
	}
	for _, bad := range []string{"&view=agents", "&queueId=", "&tenantId=x", "&zone=%zz", "&x=1;x", "&interval=day&interval=hour", "&zone=UTC", "&queueId=%00", "&to=2027-01-01"} {
		if _, err := analysisParameters(good + bad); err != operations.ErrInput {
			t.Fatalf("unexpectedly accepted %q", bad)
		}
	}
}
