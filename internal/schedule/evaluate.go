// Package schedule evaluates tenant operating hours against an absolute instant.
package schedule

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// SCH-1, SCH-5. ISO weekdays 1 (Monday) through 7 (Sunday).
type Window struct {
	Day   int    `json:"day"`
	Start string `json:"start"`
	End   string `json:"end"`
}

type Exception struct {
	Date   string `json:"date"`
	Annual bool   `json:"annual,omitempty"`
	Kind   string `json:"kind"`
	Closed bool   `json:"closed"`
	Start  string `json:"start,omitempty"`
	End    string `json:"end,omitempty"`
}

type Override struct {
	Open   *bool  `json:"open"`
	Start  string `json:"start"`
	End    string `json:"end"`
	Reason string `json:"reason"`
}

type Definition struct {
	ID         string      `json:"id,omitempty"`
	Version    int64       `json:"version"`
	Name       string      `json:"name"`
	Zone       string      `json:"zone"`
	Weekly     []Window    `json:"weekly"`
	Exceptions []Exception `json:"exceptions"`
	Override   *Override   `json:"override,omitempty"`
}

type Result struct {
	Open              bool       `json:"open"`
	Reason            string     `json:"reason"`
	Local             string     `json:"local"`
	Version           int64      `json:"version"`
	MinutesUntilClose *int       `json:"minutesUntilClose,omitempty"`
	NextTransition    *time.Time `json:"nextTransition,omitempty"`
}

const (
	maxWindows    = 56
	maxExceptions = 64
	horizonDays   = 8
)

var (
	zoneName  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z][A-Za-z0-9_+-]*)+$`)
	clock     = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	timestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)
)

func ParseInstant(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || !timestamp.MatchString(s) || strings.HasSuffix(s, "-00:00") || t.Year() < 1 || t.Year() > 9998 {
		return time.Time{}, errors.New("Choose a valid instant with an explicit time zone offset.")
	}
	return t.UTC(), nil
}

func minute(s string) int {
	h, _ := strconv.Atoi(s[:2])
	m, _ := strconv.Atoi(s[3:])
	return h*60 + m
}

type rule struct {
	day, start, end, tier int
	date                  string
	annual, closed        bool
}
type calendar struct {
	location    *time.Location
	rules       []rule
	boundaries  []int
	from, until time.Time
	open        bool
}

func validText(s string, limit int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= limit && !strings.ContainsAny(s, "\r\n\x00")
}

func (d Definition) compile() (*calendar, error) {
	if !validText(d.Name, 100) {
		return nil, errors.New("Enter a schedule name with up to 100 characters.")
	}
	if len(d.Zone) > 255 || d.Zone != "UTC" && !zoneName.MatchString(d.Zone) {
		return nil, errors.New("Choose an IANA time zone or UTC.")
	}
	loc, err := time.LoadLocation(d.Zone)
	if err != nil {
		return nil, errors.New("Unknown time zone.")
	}
	c := &calendar{location: loc, boundaries: []int{0}}
	if d.Weekly == nil || len(d.Weekly) > maxWindows || len(d.Exceptions) > maxExceptions {
		return nil, errors.New("Supply weekly hours with up to 56 windows and 64 exceptions.")
	}
	add := func(r rule, start, end string) error {
		if !clock.MatchString(start) || (end != "24:00" && !clock.MatchString(end)) {
			return errors.New("Enter HH:MM times. Only an end time may be 24:00.")
		}
		r.start = minute(start)
		r.end = minute(end)
		c.rules = append(c.rules, r)
		c.boundaries = append(c.boundaries, r.start, r.end%1440)
		return nil
	}
	for _, w := range d.Weekly {
		if w.Day < 1 || w.Day > 7 {
			return nil, errors.New("Choose a weekday from Monday through Sunday.")
		}
		if err := add(rule{day: w.Day}, w.Start, w.End); err != nil {
			return nil, err
		}
	}
	for _, e := range d.Exceptions {
		when, err := time.Parse(time.DateOnly, e.Date)
		if err != nil || when.Year() == 0 {
			return nil, errors.New("Enter an exception date as YYYY-MM-DD.")
		}
		r := rule{date: e.Date, closed: e.Closed, annual: e.Annual}
		switch e.Kind {
		case "event":
			r.tier = 2
		case "holiday":
			r.tier = 1
		default:
			return nil, errors.New("Choose a holiday or event.")
		}
		if e.Start == "" && e.End == "" {
			e.Start = "00:00"
			e.End = "24:00"
		}
		if err := add(r, e.Start, e.End); err != nil {
			return nil, err
		}
	}
	if o := d.Override; o != nil {
		start, e1 := ParseInstant(o.Start)
		end, e2 := ParseInstant(o.End)
		if e1 != nil || e2 != nil || !end.After(start) || o.Open == nil || !validText(o.Reason, 200) {
			return nil, errors.New("Set the override availability, a start before expiry and a reason of up to 200 characters.")
		}
		c.from = start
		c.until = end
		c.open = *o.Open
	}
	slices.Sort(c.boundaries)
	c.boundaries = slices.Compact(c.boundaries)
	return c, nil
}

func (d Definition) Validate() error { _, err := d.compile(); return err }

func (r rule) matches(day int, date string) bool {
	if r.day != 0 {
		return day == r.day
	}
	if r.annual {
		return r.date[5:] == date[5:]
	}
	return r.date == date
}

func (c *calendar) state(t time.Time) (bool, string) {
	if !t.Before(c.from) && t.Before(c.until) {
		return c.open, "override"
	}
	local := t.In(c.location)
	y, m, d := local.Date()
	date := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	today, yesterday := date.Format(time.DateOnly), date.AddDate(0, 0, -1).Format(time.DateOnly)
	day := (int(local.Weekday())+6)%7 + 1
	now := local.Hour()*60 + local.Minute()
	tier := -1
	open := false
	for _, r := range c.rules {
		if r.tier < tier {
			continue
		}
		overnight := r.end <= r.start
		matches := r.matches(day, today) && now >= r.start && (overnight || now < r.end)
		if !matches && !(overnight && now < r.end && r.matches((day+5)%7+1, yesterday)) {
			continue
		}
		// Events take priority over holidays. Closure wins ties at the same priority.
		if r.tier > tier || r.closed {
			tier = r.tier
			open = !r.closed
		}
	}
	if tier <= 0 {
		return open, "weekly"
	}
	if tier == 1 {
		return open, "holiday"
	}
	return open, "event"
}

// SCH-10. Walk actual offset segments instead of constructing ambiguous local
// instants. A skipped clock minute contributes no candidate, a repeated one two.
func (c *calendar) next(at time.Time, open bool) *time.Time {
	cursor := at.UTC()
	if !cursor.Before(c.from) && cursor.Before(c.until) {
		cursor = c.until
		if next, _ := c.state(cursor); next != open {
			return &cursor
		}
	}
	limit := cursor.AddDate(0, 0, horizonDays)
	for cursor.Before(limit) {
		local := cursor.In(c.location)
		_, offset := local.Zone()
		_, end := local.ZoneBounds()
		if end.IsZero() || end.After(limit) || !end.After(cursor) {
			end = limit
		}
		if c.from.After(cursor) && c.from.Before(end) {
			end = c.from
		}
		date := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC).Add(-time.Duration(offset) * time.Second)
		for ; date.Before(end); date = date.Add(24 * time.Hour) {
			for _, m := range c.boundaries {
				point := date.Add(time.Duration(m) * time.Minute)
				if point.After(cursor) && point.Before(end) {
					if next, _ := c.state(point); next != open {
						return &point
					}
				}
			}
		}
		cursor = end.UTC()
		if next, _ := c.state(cursor); next != open {
			return &cursor
		}
		if cursor.Equal(c.from) {
			cursor = c.until
			if next, _ := c.state(cursor); next != open {
				return &cursor
			}
			limit = cursor.AddDate(0, 0, horizonDays)
		}
	}
	return nil
}

func (d Definition) Evaluate(at time.Time) (Result, error) {
	c, err := d.compile()
	if err != nil {
		return Result{}, err
	}
	open, why := c.state(at)
	result := Result{Version: d.Version, Open: open, Reason: why, Local: at.In(c.location).Format(time.RFC3339Nano), NextTransition: c.next(at, open)}
	if open && result.NextTransition != nil {
		span := result.NextTransition.Sub(at)
		mins := int(span / time.Minute)
		if span%time.Minute != 0 {
			mins++
		}
		result.MinutesUntilClose = &mins
	}
	return result, nil
}
