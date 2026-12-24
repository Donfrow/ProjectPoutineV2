// Package inbound shares the same business calendar between Tenant Admin and call admission.
package inbound

import (
	"errors"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"
)

type Routing struct {
	Zone     string         `json:"Zone"`
	Weekly   []Window       `json:"Weekly"`
	Holidays []Holiday      `json:"Holidays"`
	Routes   []InboundRoute `json:"Routes"`
}

type Window struct {
	Day   int    `json:"Day"` // Sunday is zero
	Start string `json:"Start"`
	End   string `json:"End"`
}
type Holiday struct {
	Date  string `json:"Date"`
	Name  string `json:"Name"`
	Start string `json:"Start"`
	End   string `json:"End"` // both empty means closed for the entire local date
}
type InboundRoute struct {
	ResourceID string      `json:"ResourceID"`
	Revision   string      `json:"Revision"`
	Open       Destination `json:"Open"`
	Closed     Destination `json:"Closed"`
}
type Destination struct {
	Kind     string `json:"Kind"`
	ID       string `json:"ID"`
	Revision string `json:"Revision"`
}

var localClock = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
var zoneName = regexp.MustCompile(`^[a-zA-Z0-9_+-]+(/[a-zA-Z0-9_+-]+)*$`)

func validWindow(start, end string) bool {
	return localClock.MatchString(start) && (end == "24:00" || localClock.MatchString(end))
}

func Location(r Routing) (*time.Location, error) {
	if r.Zone == "" && len(r.Weekly) == 0 && len(r.Holidays) == 0 {
		return time.UTC, nil
	}
	if len(r.Zone) <= 80 && zoneName.MatchString(r.Zone) && r.Zone != "Local" {
		if z, err := time.LoadLocation(r.Zone); err == nil {
			return z, nil
		}
	}
	return nil, errors.New("Choose a valid IANA time zone for business hours.")
}

func Validate(r Routing) error {
	if _, err := Location(r); err != nil {
		return err
	}
	if len(r.Weekly) > 70 || len(r.Holidays) > 366 || len(r.Routes) > 1000 {
		return errors.New("Use up to 70 weekly windows, 366 holiday dates and 1,000 inbound routes.")
	}
	seen := map[Window]bool{}
	for _, w := range r.Weekly {
		if w.Day < 0 || w.Day > 6 || !validWindow(w.Start, w.End) || seen[w] {
			return errors.New("Use distinct weekly windows with valid days and HH:MM times.")
		}
		seen[w] = true
	}
	dates := map[string]bool{}
	for _, h := range r.Holidays {
		if _, err := time.Parse("2006-01-02", h.Date); err != nil || dates[h.Date] {
			return errors.New("Enter each holiday date once in YYYY-MM-DD format.")
		}
		dates[h.Date] = true
		if strings.TrimSpace(h.Name) == "" || len(h.Name) > 120 || strings.IndexFunc(h.Name, unicode.IsControl) >= 0 {
			return errors.New("Enter a holiday name of up to 120 bytes.")
		}
		if (h.Start != "" || h.End != "") && !validWindow(h.Start, h.End) {
			return errors.New("Enter both holiday hours or leave both blank to close all day.")
		}
	}
	return nil
}

func Open(r Routing, t time.Time) (bool, string) {
	if r.Zone == "" {
		return true, "Always open"
	}
	clock := t.Format("15:04")
	date := t.Format("2006-01-02")
	yesterday := time.Date(t.Year(), t.Month(), t.Day()-1, 12, 0, 0, 0, time.UTC).Format("2006-01-02")
	today := func(start, end string) bool { return clock >= start && (end <= start || clock < end) }
	tail := func(start, end string) bool { return end <= start && clock < end }
	for _, h := range r.Holidays {
		if h.Date == date {
			return h.Start != "" && today(h.Start, h.End), "Holiday · " + h.Name
		}
	}
	previousOverride := false
	for _, h := range r.Holidays {
		if h.Date == yesterday {
			previousOverride = true
			if h.Start != "" && tail(h.Start, h.End) {
				return true, "Holiday · " + h.Name
			}
		}
	}
	day := int(t.Weekday())
	for _, w := range r.Weekly {
		if (day == w.Day && today(w.Start, w.End)) || (!previousOverride && (w.Day+1)%7 == day && tail(w.Start, w.End)) {
			return true, "Weekly hours"
		}
	}
	return false, "Outside weekly hours"
}
