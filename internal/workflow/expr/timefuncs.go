package expr

import (
	"math"
	"math/big"
	"time"

	_ "time/tzdata"
)

// EXP-5. Moments use epoch seconds and durations use fixed elapsed seconds.
// envBuiltin is a function that needs the evaluator (its clock).
type envBuiltin struct {
	min, max int
	fn       func(ev *evaluator, args []any) (any, error)
}

var envBuiltins = map[string]envBuiltin{
	"now":        {0, 0, fnNow},        // now(): the current moment
	"time":       {1, 2, fnTime},       // time(text[, zone]): the moment ISO 8601 text names; null if it is not a date and time
	"formatTime": {2, 2, fnFormatTime}, // formatTime(moment, zone): ISO 8601 text on that zone's clock
	"hour":       {2, 2, fnHour},       // hour(moment, zone): 0-23
	"minute":     {2, 2, fnMinute},     // minute(moment, zone): 0-59
	"weekday":    {2, 2, fnWeekday},    // weekday(moment, zone): "Monday" ... "Sunday"
	"day":        {2, 2, fnDay},        // day(moment, zone): day of the month, 1-31
	"month":      {2, 2, fnMonth},      // month(moment, zone): 1-12
	"year":       {2, 2, fnYear},       // year(moment, zone)
	"minutes":    {1, 1, fnMinutes},    // minutes(n): n minutes, as seconds
	"hours":      {1, 1, fnHours},      // hours(n): n hours, as seconds
	"days":       {1, 1, fnDays},       // days(n): n days (24 hours each), as seconds
}

func fnNow(ev *evaluator, _ []any) (any, error) { return ev.now.Unix(), nil }

func zoneArg(v any) (*time.Location, error) {
	name, ok := v.(string)
	if !ok {
		return nil, evalErr("the time zone must be text such as \"America/Toronto\", not %s", typeName(v))
	}
	if name == "UTC" {
		return time.UTC, nil
	}
	load, known := zoneLoaders[name]
	if !known {
		return nil, evalErr("the value is not a time zone from the list (for example \"America/Toronto\")")
	}
	loc, err := load()
	if err != nil {
		return nil, evalErr("the time zone could not be loaded")
	}
	return loc, nil
}

// momentArg reads a moment. ok is false for null/unset (an unknown time gives an unknown answer, not a failure).
func momentArg(v any) (t time.Time, ok bool, err error) {
	switch n := v.(type) {
	case int64:
		return time.Unix(n, 0), true, nil
	case Decimal:
		secs, ok := n.Truncated()
		if !ok {
			return time.Time{}, false, evalErr("the moment is not a valid number of seconds")
		}
		return time.Unix(secs, 0), true, nil
	case unsetType, nil:
		return time.Time{}, false, nil
	}
	return time.Time{}, false, evalErr("a moment is a number of seconds (from now() or time()), not %s", typeName(v))
}

func fnTime(_ *evaluator, a []any) (any, error) {
	text, ok := a[0].(string)
	if !ok {
		if isNothing(a[0]) {
			return nil, nil
		}
		return nil, evalErr("needs date and time text such as \"2026-11-10T14:00\", not %s", typeName(a[0]))
	}
	loc := time.UTC
	if len(a) == 2 {
		var err error
		if loc, err = zoneArg(a[1]); err != nil {
			return nil, err
		}
	}
	parsed, valid := parseDateTime(text, loc)
	if !valid {
		return nil, nil // not a date and time: null, so a Flow can test isSet(time(x)) without a failure
	}
	return parsed.Unix(), nil
}

// inZone resolves (moment, zone) for the calendar functions.
func inZone(a []any) (t time.Time, ok bool, err error) {
	t, ok, err = momentArg(a[0])
	if err != nil {
		return time.Time{}, false, err
	}
	loc, err := zoneArg(a[1])
	if err != nil {
		return time.Time{}, false, err
	}
	if !ok {
		return time.Time{}, false, nil
	}
	return t.In(loc), true, nil
}

func calendar(a []any, field func(time.Time) any) (any, error) {
	t, ok, err := inZone(a)
	if err != nil || !ok {
		return nil, err
	}
	return field(t), nil
}

func fnFormatTime(_ *evaluator, a []any) (any, error) {
	return calendar(a, func(t time.Time) any { return t.Format("2006-01-02T15:04:05Z07:00") })
}
func fnHour(_ *evaluator, a []any) (any, error) {
	return calendar(a, func(t time.Time) any { return int64(t.Hour()) })
}
func fnMinute(_ *evaluator, a []any) (any, error) {
	return calendar(a, func(t time.Time) any { return int64(t.Minute()) })
}
func fnWeekday(_ *evaluator, a []any) (any, error) {
	return calendar(a, func(t time.Time) any { return t.Weekday().String() })
}
func fnDay(_ *evaluator, a []any) (any, error) {
	return calendar(a, func(t time.Time) any { return int64(t.Day()) })
}
func fnMonth(_ *evaluator, a []any) (any, error) {
	return calendar(a, func(t time.Time) any { return int64(t.Month()) })
}
func fnYear(_ *evaluator, a []any) (any, error) {
	return calendar(a, func(t time.Time) any { return int64(t.Year()) })
}

func span(a []any, unit int64) (any, error) {
	switch n := a[0].(type) {
	case int64:
		if n > math.MaxInt64/unit || n < math.MinInt64/unit {
			return nil, evalErr("a number is outside the allowed range")
		}
		return n * unit, nil
	case Decimal:
		scaled := Decimal{new(big.Rat).Mul(n.r, new(big.Rat).SetInt64(unit))}
		v, ok := scaled.Truncated()
		if !ok {
			return nil, evalErr("a number is outside the allowed range")
		}
		return v, nil
	case unsetType:
		return int64(0), nil
	}
	return nil, evalErr("needs a number, not %s", typeName(a[0]))
}

func fnMinutes(_ *evaluator, a []any) (any, error) { return span(a, 60) }
func fnHours(_ *evaluator, a []any) (any, error)   { return span(a, 3600) }
func fnDays(_ *evaluator, a []any) (any, error)    { return span(a, 86400) }
