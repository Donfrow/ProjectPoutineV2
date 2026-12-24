package operations

import (
	"bytes"
	"encoding/csv"
	"testing"
	"time"
)

func TestReportCivilWindow(t *testing.T) {
	for _, tc := range []struct {
		from, to, zone string
		hours          int
	}{
		{"2026-03-08", "2026-03-09", "America/New_York", 23},
		{"2026-11-01", "2026-11-02", "America/New_York", 25},
		{"2026-11-01", "2026-11-02", "UTC", 24},
		{"2026-11-01", "2026-11-02", "Local", 0},
		{"2026-04-31", "2026-05-02", "UTC", 0},
		{"2026-02-01", "2026-01-02", "UTC", 0},
		{"2026-10-22", "2026-11-22", "America/New_York", 745},
		{"2026-10-22", "2026-11-23", "America/New_York", 0},
		{"2011-12-30", "2011-12-31", "Pacific/Apia", 0},
	} {
		a, b, err := CivilRange(tc.from, tc.to, tc.zone)
		if (err == nil) != (tc.hours > 0) || b.Sub(a) != time.Duration(tc.hours)*time.Hour {
			t.Fatalf("%+v: %v to %v (%v)", tc, a, b, err)
		}
	}
}
func TestCSVSafeLabels(t *testing.T) {
	for _, name := range []string{"=NOW()", "-1", "+1", " @external", "\t=3", "\r=1", "\n=SUM(1,2)", "@cmd"} {
		data, err := (Report{Queues: []QueueReport{{Name: name}}}).CSV("UTC")
		if err != nil {
			t.Fatal(err)
		}
		rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
		if err != nil || len(rows) != 3 || rows[2][6][0] != '\'' {
			t.Fatal("unsafe label", name)
		}
	}
	if _, err := (Report{QueuesTruncated: true}).CSV("UTC"); err == nil {
		t.Fatal("partial export")
	}
}
