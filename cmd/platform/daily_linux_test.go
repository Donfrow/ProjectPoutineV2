package main

import (
	"projectpoutinev2/internal/operations"
	"testing"
)

func testDailyReports(t *testing.T, f coreFixture, analyst string) {
	t.Helper()
	// Both occurrences of 01:30 on the fall-back day, a late-arriving
	// enqueue and an exclusive endpoint. Replay each immutable fact.
	const seed = `INSERT INTO v2_history.events
	(tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
	SELECT $1,md5('daily'||n)::uuid,md5('sample'||n)::uuid,1,'interaction.enqueued',
	ts,decode(repeat('00',32),'hex'),9800+n
	FROM (VALUES (1,'2021-11-07T05:30Z'::timestamptz),(2,'2021-11-07T06:30Z'),
	(3,'2021-11-09T05:00Z'),(4,'2021-11-08T05:00Z')) samples(n,ts)
	ON CONFLICT DO NOTHING`
	for _, tenant := range []string{f.tenant, f.other} {
		for i := 0; i < 2; i++ {
			_, err := f.db.ExecContext(t.Context(), seed, tenant)
			coreCheck(t, err)
		}
	}
	for i := 0; i < 2; i++ {
		var report operations.Report
		f.call(analyst, "reporting?from=2021-11-06&to=2021-11-09&zone=America%2FToronto", "", 200, &report)
		if report.Entered != 3 || len(report.Daily) != 3 || report.Daily[0].Entered != 0 || report.Daily[1].Entered != 2 || report.Daily[2].Entered != 1 || report.Daily[1].Date != "2021-11-07" {
			t.Fatalf("daily rollup disagrees after replay %+v", report.Daily)
		}
	}
	_, err := f.db.ExecContext(t.Context(), "DELETE FROM v2_history.events WHERE tenant_id IN ($1,$2) AND event_id IN (SELECT md5('daily'||n)::uuid FROM generate_series(1,4) n)", f.tenant, f.other)
	coreCheck(t, err)
	t.Log("EVT-3 local date, DST, tenant and replay checks passed")
}
