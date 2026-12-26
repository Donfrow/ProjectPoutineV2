package operations

import (
	"strings"
	"testing"
	"time"
)

// HRP-3. Positions cannot be reused under another scope or silently lose
// microseconds at a tie. The first Sunday in November spans 25 local hours.
func TestRecordCursorScope(t *testing.T) {
	const tenant = "11111111-1111-4111-8111-111111111111"
	const task = "22222222-2222-4222-8222-222222222222"
	f := RecordFilter{View: "visits", From: "2026-11-01", To: "2026-11-02", Zone: "America/New_York"}
	at := time.Date(2026, 11, 2, 4, 59, 59, 999999000, time.UTC)
	f.Cursor = f.cursor(tenant, at, task)
	start, end, key, id, err := f.bounds(tenant)
	if err != nil || end.Sub(start) != 25*time.Hour || !key.Equal(at) || id != task {
		t.Fatal("lost cursor precision or civil date boundary", err, start, end, key, id)
	}
	checkInvalid := func(scope string, change func(*RecordFilter)) {
		t.Helper()
		other := f
		change(&other)
		if _, err := (&Store{}).Records(t.Context(), scope, other); err != ErrInput {
			t.Fatal("invalid request reached storage")
		}
	}
	checkInvalid(task, func(*RecordFilter) {})
	for _, change := range []func(*RecordFilter){
		func(q *RecordFilter) { q.View = "receipts" },
		func(q *RecordFilter) { q.QueueID = task },
		func(q *RecordFilter) { q.TaskID = task },
		func(q *RecordFilter) { q.Outcome = "abandoned" },
		func(q *RecordFilter) { q.Cursor += "\n" },
		func(q *RecordFilter) { q.Cursor = q.cursor(tenant, end, task) },
		func(q *RecordFilter) { q.Cursor = q.cursor(tenant, at, "bogus") },
		func(q *RecordFilter) { q.Cursor = strings.Repeat("a", 2048) },
		func(q *RecordFilter) { q.Cursor = ""; q.To = "2026-12-03" },
		func(q *RecordFilter) { q.Cursor = ""; q.View = "all" },
		func(q *RecordFilter) { q.Cursor = ""; q.TaskID = "invalid" },
		func(q *RecordFilter) { q.Cursor = ""; q.QueueID = "invalid" },
		func(q *RecordFilter) { q.Cursor = ""; q.Admission = "admitted" },
		func(q *RecordFilter) { q.Cursor = ""; q.Outcome = "invalid" },
		func(q *RecordFilter) { q.Cursor = ""; q.View = "receipts"; q.Outcome = "completed" },
		func(q *RecordFilter) { q.Cursor = ""; q.View = "receipts"; q.Admission = "unknown" },
		func(q *RecordFilter) {
			q.Cursor = ""
			q.View = "receipts"
			q.Admission = "unconfirmed"
			q.QueueID = tenant
		},
		func(q *RecordFilter) { q.Cursor = ""; q.From = "0000-01-01"; q.To = "0000-01-02" },
	} {
		checkInvalid(tenant, change)
	}
}

func TestHRP2RecordDurations(t *testing.T) {
	start := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
	later := start.Add(time.Hour)
	if elapsed := recordSeconds(&start, &later); elapsed == nil || *elapsed != 3600 {
		t.Fatal("repeated local hour lost elapsed time")
	}
	if elapsed := recordSeconds(&start, &start); elapsed == nil || *elapsed != 0 {
		t.Fatal("zero is a measurement")
	}
	if recordSeconds(&later, &start) != nil || recordSeconds(nil, &later) != nil || recordSeconds(&start, nil) != nil {
		t.Fatal("missing or reversed stages supplied a measurement")
	}
}
