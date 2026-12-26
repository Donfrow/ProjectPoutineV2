package operations

import (
	"bytes"
	"encoding/csv"
	"slices"
	"strings"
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
		{"0000-01-01", "0000-01-02", "UTC", 0},
		{"0001-01-01", "0001-01-02", "Asia/Tokyo", 0},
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

func TestDailyCSV(t *testing.T) {
	for _, zone := range []string{"UTC", "America/New_York"} {
		start, end, err := CivilRange("2026-11-01", "2026-11-03", zone)
		if err != nil {
			t.Fatal(err)
		}
		report := Report{
			Version: "3.44.1", Zone: zone, From: start, To: end, AsOf: end.Add(time.Hour),
			Entered: 4, AcceptedLegs: 2, Completed: 1, Abandoned: 3,
			Daily:  []DayReport{{Date: "2026-11-01", Entered: 4, AcceptedLegs: 2, Completed: 1, Abandoned: 3}, {Date: "2026-11-02"}},
			Queues: []QueueReport{{Name: "=SUM(1,2)", Visits: 4, Pickups: 2}},
		}
		read := func(data []byte, err error) [][]string {
			t.Helper()
			if err != nil || !bytes.HasSuffix(data, []byte("\r\n")) {
				t.Fatalf("CSV write failed: %v", err)
			}
			rows, err := csv.NewReader(bytes.NewReader(data)).ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			return rows
		}
		legacy, daily := read(report.CSV(zone)), read(report.DailyCSV(zone))
		if len(legacy) != 3 || len(legacy[0]) != 16 || len(daily) != 5 || len(daily[0]) != 18 {
			t.Fatalf("unexpected CSV dimensions: %v %v", legacy, daily)
		}
		for i := range legacy {
			if !slices.Equal(daily[i][:16], legacy[i]) {
				t.Fatalf("summary row %d changed", i)
			}
		}
		if daily[0][16] != "Local date" || daily[0][17] != "Abandoned" || daily[1][17] != "3" || daily[2][6] != "'=SUM(1,2)" ||
			!slices.Equal(daily[3][5:], []string{"Day", "", "4", "1", "", "", "", "2", "", "", "", "2026-11-01", "3"}) ||
			!slices.Equal(daily[4][5:], []string{"Day", "", "0", "0", "", "", "", "0", "", "", "", "2026-11-02", "0"}) {
			t.Fatalf("incorrect daily columns: %v", daily)
		}
		for _, row := range daily[1:] {
			if !slices.Equal(row[:5], []string{"3.44.1", zone, start.Format(time.RFC3339), end.Format(time.RFC3339), report.AsOf.Format(time.RFC3339)}) {
				t.Fatalf("inconsistent window: %v", row)
			}
		}
		for _, change := range []func(*Report){
			func(r *Report) { r.Zone = "Europe/London" },
			func(r *Report) { r.Daily = r.Daily[:1] },
			func(r *Report) { r.Daily = []DayReport{r.Daily[1], r.Daily[0]} },
			func(r *Report) { r.QueuesTruncated = true },
			func(r *Report) { r.Queues = []QueueReport{{Name: strings.Repeat("x", 256<<10)}} },
		} {
			invalid := report
			change(&invalid)
			if data, err := invalid.DailyCSV(zone); err == nil || data != nil {
				t.Fatal("invalid daily export")
			}
		}
	}
}
