package operations

import (
	"testing"
	"time"
)

func TestDailyBounds(t *testing.T) {
	for _, tc := range []struct {
		first, last, zone string
		hours             []int
	}{
		{"2026-03-07", "2026-03-10", "America/Toronto", []int{24, 23, 24}},
		{"2026-10-31", "2026-11-03", "America/Toronto", []int{24, 25, 24}},
		{"2011-12-29", "2012-01-01", "Pacific/Apia", []int{24, 24}},
		{"2018-11-03", "2018-11-06", "America/Sao_Paulo", []int{24, 23, 24}},
	} {
		from, to, err := CivilRange(tc.first, tc.last, tc.zone)
		if err != nil {
			t.Fatal(err)
		}
		cuts, days, err := dayStarts(from, to, tc.zone)
		if err != nil || len(days) != len(tc.hours) || !cuts[0].Equal(from) || !cuts[len(days)].Equal(to) {
			t.Fatalf("bad range %s %+v %v", tc.zone, days, err)
		}
		for i, h := range tc.hours {
			if got := cuts[i+1].Sub(cuts[i]); got != time.Duration(h)*time.Hour {
				t.Fatalf("%s %s was %v", tc.zone, days[i].Date, got)
			}
		}
	}
}
