package operations

import (
	"context"
	"testing"
	"time"
)

// HRP-2. Each local day starts a fresh series. Repeated hours are distinct
// instants. A final short bucket must never overlap the next day.
func TestAnalysisIntervals(t *testing.T) {
	for _, tc := range []struct {
		from, to, zone, interval string
		want                     int
	}{
		{"2026-11-01", "2026-11-02", "America/Toronto", "hour", 25},
		{"2026-10-15", "2026-11-15", "America/Toronto", "15m", 31*96 + 4},
		{"2026-03-08", "2026-03-09", "America/Toronto", "15m", 92},
		{"2026-10-04", "2026-10-06", "Australia/Lord_Howe", "hour", 48},
		{"2011-12-29", "2012-01-01", "Pacific/Apia", "day", 2},
	} {
		query := AnalysisQuery{View: "queues", From: tc.from, To: tc.to, Zone: tc.zone, Interval: tc.interval}
		cuts, err := query.cuts()
		if err != nil || len(cuts) != tc.want+1 {
			t.Fatalf("%+v produced %d cuts, %v", tc, len(cuts), err)
		}
		from, to, _ := CivilRange(tc.from, tc.to, tc.zone)
		if !cuts[0].Equal(from) || !cuts[tc.want].Equal(to) {
			t.Fatal("lost a boundary")
		}
		for n := 1; n < len(cuts); n++ {
			if !cuts[n].After(cuts[n-1]) {
				t.Fatal("overlap")
			}
		}
		if tc.zone == "Australia/Lord_Howe" && cuts[24].Sub(cuts[23]) != 30*time.Minute {
			t.Fatal("short bucket did not end at midnight")
		}
	}
}

func TestAnalysisDenominators(t *testing.T) {
	// HRP-2. Zero eligible observations and a measured zero answer
	// different questions. Evaluate percentage before any UI rounding.
	if percent(0, 0) != nil || *percent(0, 4) != 0 || *percent(1, 4) != 25 || *percent(2, 2) != 100 {
		t.Fatal("a rate lost its denominator")
	}
}

// HRP-3, D-8. No database is available to an unbounded or malformed read.
func TestAnalysisRefusesBeforeQuery(t *testing.T) {
	base := AnalysisQuery{View: "agents", From: "2026-01-01", To: "2026-02-01", Zone: "UTC", Interval: "hour"}
	for _, mutate := range []func(*AnalysisQuery){
		func(q *AnalysisQuery) { q.View = "unknown" },
		func(q *AnalysisQuery) { q.Interval = "1m" },
		func(q *AnalysisQuery) { q.From = "2025-12-31" },
		func(q *AnalysisQuery) { q.To = q.From },
		func(q *AnalysisQuery) { q.Zone = "Local" },
		func(q *AnalysisQuery) { q.Zone = "Bogus/Zone" },
		func(q *AnalysisQuery) { q.QueueID = "1' OR true" },
		func(q *AnalysisQuery) { q.Channel = "unrecognized" },
		func(q *AnalysisQuery) { q.View, q.Agent = "queues", "Lee" },
		func(q *AnalysisQuery) { q.View, q.Channel = "reviews", "voice" },
	} {
		q := base
		mutate(&q)
		if _, err := new(Store).Analyze(context.Background(), "00000000-0000-0000-0000-000000000001", q); err != ErrInput {
			t.Fatalf("query %+v returned %v", q, err)
		}
	}
}
