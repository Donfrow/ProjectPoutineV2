package schedule

import (
	"testing"
	"time"
	_ "time/tzdata"
)

func instant(s string) time.Time {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestSCH5EffectiveClose(t *testing.T) {
	for _, tc := range []struct {
		at         string
		day        int
		start, end string
		open       bool
		minutes    int
	}{
		{"2026-03-08T06:30:00Z", 7, "01:00", "04:00", true, 90},
		{"2026-03-08T06:59:59Z", 7, "01:00", "02:30", true, 1},
		{"2026-03-08T07:00:00Z", 7, "02:10", "02:50", false, 0},
		{"2026-11-01T05:15:00Z", 7, "01:00", "02:00", true, 105},
		{"2026-11-01T06:15:00Z", 7, "01:00", "02:00", true, 45},
		{"2026-11-01T05:50:00Z", 7, "01:30", "02:00", true, 10},
		{"2026-11-01T06:10:00Z", 7, "01:30", "02:00", false, 0},
		{"2026-11-01T06:50:00Z", 7, "01:30", "02:00", true, 10},
		{"2026-12-29T05:10:00Z", 1, "20:00", "01:00", true, 50},
		{"2026-12-29T05:10:00Z", 1, "09:00", "09:00", true, 530},
		{"2026-12-29T05:00:00Z", 1, "22:00", "24:00", false, 0},
	} {
		d := Definition{Name: "Hours", Zone: "America/Toronto", Weekly: []Window{{tc.day, tc.start, tc.end}}}
		r, err := d.Evaluate(instant(tc.at))
		if err != nil || r.Open != tc.open || (tc.open && (r.MinutesUntilClose == nil || *r.MinutesUntilClose != tc.minutes)) || (!tc.open && r.MinutesUntilClose != nil) {
			t.Errorf("%+v got %+v %v", tc, r, err)
		}
	}
}

func TestSCH8OverrideAndExceptions(t *testing.T) {
	open := true
	d := Definition{Name: "Support", Zone: "UTC", Weekly: []Window{{1, "08:00", "10:00"}, {1, "10:00", "17:00"}},
		Exceptions: []Exception{
			{Kind: "holiday", Date: "2026-12-28", Closed: true},
			{Kind: "event", Date: "2026-12-28", Start: "10:00", End: "11:00"},
			{Kind: "event", Date: "2026-12-28", Closed: true, Start: "10:30", End: "10:45"},
		},
		Override: &Override{Open: &open, Start: "2026-12-28T09:00:00.5Z", End: "2026-12-28T10:00:00.1Z", Reason: "Extra coverage"}}
	for _, tc := range []struct {
		at      string
		open    bool
		reason  string
		minutes int
	}{
		{"09:00:00.45", false, "holiday", 0}, {"09:00:00.5", true, "override", 90},
		{"10:00:00.1", true, "event", 30}, {"10:31:00", false, "event", 0}, {"10:45:00", true, "event", 15},
	} {
		got, err := d.Evaluate(instant("2026-12-28T" + tc.at + "Z"))
		if err != nil || got.Open != tc.open || got.Reason != tc.reason || tc.open && (got.MinutesUntilClose == nil || *got.MinutesUntilClose != tc.minutes) {
			t.Errorf("%+v got %+v %v", tc, got, err)
		}
	}
	r, err := d.Evaluate(instant("2027-01-04T09:00:00Z"))
	if err != nil || !r.Open || *r.MinutesUntilClose != 480 {
		t.Fatalf("adjacent open periods %+v %v", r, err)
	}
}

func TestSCH1RejectMalformedRules(t *testing.T) {
	for _, rule := range []Exception{{Date: "2026-02-29", Kind: "event"}, {Date: "2026-12-28", Kind: "bad"}, {Date: "2026-12-28", Kind: "event", Start: "24:00", End: "24:00"}, {Date: "2026-12-28", Kind: "event", Start: "12:00"}} {
		d := Definition{Name: "Test", Zone: "UTC", Weekly: []Window{}, Exceptions: []Exception{rule}}
		if d.Validate() == nil {
			t.Errorf("accepted invalid exception %+v", rule)
		}
	}
	for _, zone := range []string{"Local", "EST", "Invalid/Zone", ""} {
		if (Definition{Name: "Test", Zone: zone, Weekly: []Window{}}).Validate() == nil {
			t.Errorf("accepted %s", zone)
		}
	}
}
