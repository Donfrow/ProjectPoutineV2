package expr

import (
	"reflect"
	"testing"
	"time"
)

// Monday 9 November 2026, 14:30 UTC = 09:30 in Toronto (EST), 06:30 in Los Angeles.
var monday = time.Date(2026, 11, 9, 14, 30, 0, 0, time.UTC)

func evalAt(t *testing.T, src string, m map[string]any) (any, error) {
	t.Helper()
	e, err := Parse(src)
	if err != nil {
		t.Fatalf("%q: %v", src, err)
	}
	return e.Eval(vars(m), WithNow(monday))
}

func TestQuotedNames(t *testing.T) {
	m := map[string]any{"my var": int64(3), "order-total": int64(10), "true": int64(7), "plain": int64(1), "count": int64(5), "count-1": int64(100)}
	for src, want := range map[string]any{
		"`my var` == 3":                       true,
		"`my var` + `order-total`":            int64(13),
		"`true` + 1":                          int64(8), // a variable named true, not the keyword
		"`plain` == plain":                    true,     // quoting a plain name changes nothing
		"count - 1":                           int64(4), // subtraction (spaces)
		"count-1":                             int64(100),
		"`count-1`":                           int64(100),
		"`my var` > 2 && `order-total` >= 10": true,
	} {
		got, err := evalAt(t, src, m)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v (%v), want %#v", src, got, err, want)
		}
	}
	e, _ := Parse("`my var` + `order-total` + plain + `plain`")
	if got := e.Variables(); !reflect.DeepEqual(got, []string{"my var", "order-total", "plain"}) {
		t.Errorf("a quoted and a plain spelling of one name are one variable: %v", got)
	}
	for _, bad := range []string{"`", "`unclosed", "``", "`a\nb`", "`f`(1)"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("%q must not parse", bad)
		}
	}
}

func TestTextCanBeOrdered(t *testing.T) {
	m := map[string]any{"name": "Smith", "code": "B7"}
	for src, want := range map[string]bool{
		`name < "Zed"`: true, `name > "Zed"`: false, `name >= "Smith"`: true, `name <= "Smith"`: true, `"Apple" < "apple"`: true, // capitals first
		`lower(name) >= "s"`: true, `code > "A"`: true, `"10" < "9"`: true, // text, not numbers
		`unsettext < "a"`: true, // an unset variable beside text reads as empty text
	} {
		got, err := evalAt(t, src, m)
		if err != nil || got != want {
			t.Errorf("%s = %v (%v), want %v", src, got, err, want)
		}
	}
	for _, src := range []string{`name < 5`, `5 < name`, `true < false`, `[1] < [2]`} {
		if _, err := evalAt(t, src, m); err == nil {
			t.Errorf("%s: only two numbers or two texts can be ordered", src)
		}
	}

}

func TestDateAndTime(t *testing.T) {
	m := map[string]any{"due": "2026-11-09T16:00:00Z", "wall": "2026-11-09T09:45", "bad": "tomorrow"}
	for src, want := range map[string]any{
		`now()`:                                    monday.Unix(),
		`now() == now()`:                           true,
		`hour(now(), "America/Toronto")`:           int64(9),
		`hour(now(), "America/Los_Angeles")`:       int64(6),
		`hour(now(), "UTC")`:                       int64(14),
		`minute(now(), "UTC")`:                     int64(30),
		`weekday(now(), "America/Toronto")`:        "Monday",
		`weekday(now(), "Asia/Tokyo")`:             "Monday", // 23:30 in Tokyo, still Monday
		`weekday(now() + hours(2), "Asia/Tokyo")`:  "Tuesday",
		`day(now(), "UTC")`:                        int64(9),
		`month(now(), "UTC")`:                      int64(11),
		`year(now(), "UTC")`:                       int64(2026),
		`formatTime(now(), "America/Toronto")`:     "2026-11-09T09:30:00-05:00",
		`minutes(30)`:                              int64(1800),
		`hours(2)`:                                 int64(7200),
		`days(1)`:                                  int64(86400),
		`hours(1.5)`:                               int64(5400),
		`time(due) - now()`:                        int64(5400), // 90 minutes from now
		`time(due) - now() < hours(2)`:             true,
		`time(due) > now() + minutes(60)`:          true,
		`time(wall, "America/Toronto") > now()`:    true, // 09:45 in Toronto is 14:45 UTC, after 14:30
		`time(wall, "America/Toronto") - now()`:    int64(900),
		`time(bad) == null`:                        true,
		`isSet(time(bad))`:                         false,
		`isSet(time("2026-11-09T10:00:00-05:00"))`: true,
		`hour(time(bad), "UTC") == null`:           true, // an unknown time gives an unknown answer, not a failure
		`hour(now(), "UTC") >= 9 && hour(now(), "UTC") < 17 && weekday(now(), "UTC") != "Sunday"`: true,
		`contains(["Saturday", "Sunday"], weekday(now(), "UTC"))`:                                 false,
	} {
		got, err := evalAt(t, src, m)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %#v (%v), want %#v", src, got, err, want)
		}
	}
	for _, src := range []string{`hour(now(), "Nowhere/City")`, `hour(now(), 5)`, `hour("x", "UTC")`, `minutes("x")`, `weekday(now())`, `time(5)`} {
		e, err := Parse(src)
		if err != nil {
			continue // wrong argument count is refused at save
		}
		if _, err := e.Eval(vars(m), WithNow(monday)); err == nil {
			t.Errorf("%s: want an error", src)
		}
	}
}
