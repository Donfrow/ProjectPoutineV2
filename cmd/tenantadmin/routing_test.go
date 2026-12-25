package main

import (
	"encoding/json"
	"slices"
	"testing"
)

func routeFixture() (Catalog, Config) {
	c := Catalog{
		Users:     []User{{ID: "a", Role: "agent"}, {ID: "b", Role: "agent"}},
		Queues:    []Queue{{ID: "q", Members: []string{"a", "b"}}},
		Resources: []Resource{{ID: "phone", Kind: "did", Revision: "1"}, {ID: "sms", Kind: "smsnumber", Revision: "2"}, {ID: "ext", Kind: "extension", Revision: "3"}},
		Workflows: []Workflow{{ID: "ivr", Channel: "voice", Role: "standard", Revision: "4"}, {ID: "digital", Channel: "digital", Role: "standard", Revision: "5"}},
	}
	cfg := Config{People: People{Skills: []Skill{{"French", []string{"b"}, []string{"q"}}}},
		Routing: Routing{Zone: "America/New_York", Weekly: []Window{{Day: 0, Start: "01:15", End: "03:15"}, {Day: 5, Start: "22:00", End: "04:00"}},
			Holidays: []Holiday{{Date: "2026-12-26", Name: "Boxing Day"}},
			Routes: []InboundRoute{
				{ResourceID: "phone", Revision: "1", Open: Destination{Kind: "queue", ID: "q"}, Closed: Destination{Kind: "workflow", ID: "ivr", Revision: "4"}},
				{ResourceID: "sms", Revision: "2", Open: Destination{Kind: "workflow", ID: "digital", Revision: "5"}},
			}}}
	return c, cfg
}
func TestRoutingOwnership(t *testing.T) {
	c, cfg := routeFixture()
	if err := validateRouting(c, Config{}); err != nil {
		t.Fatal(err)
	}
	if err := validateRouting(c, cfg); err != nil {
		t.Fatal(err)
	}
	for label, mutate := range map[string]func(r *Routing){
		"unknown source":    func(r *Routing) { r.Routes[0].ResourceID = "other" },
		"stale number":      func(r *Routing) { r.Routes[0].Revision = "2" },
		"duplicate":         func(r *Routing) { r.Routes = append(r.Routes, r.Routes[0]) },
		"other queue":       func(r *Routing) { r.Routes[0].Open.ID = "elsewhere" },
		"stale workflow":    func(r *Routing) { r.Routes[0].Closed.Revision = "3" },
		"wrong channel":     func(r *Routing) { r.Routes[1].Open = r.Routes[0].Closed },
		"sms extension":     func(r *Routing) { r.Routes[1].Open = Destination{Kind: "extension", ID: "ext", Revision: "3"} },
		"unknown type":      func(r *Routing) { r.Routes[0].Open.Kind = "bridge" },
		"bad zone":          func(r *Routing) { r.Zone = "Local" },
		"bad end":           func(r *Routing) { r.Weekly[0].End = "24:01" },
		"bad day":           func(r *Routing) { r.Weekly[0].Day = 7 },
		"duplicate holiday": func(r *Routing) { r.Holidays = append(r.Holidays, r.Holidays[0]) },
		"partial":           func(r *Routing) { r.Holidays[0].Start = "10:00" },
	} {
		_, candidate := routeFixture()
		mutate(&candidate.Routing)
		if validateRouting(c, candidate) == nil {
			t.Error(label)
		}
	}
	cfg.Routing.Routes[0].Open = Destination{Kind: "extension", ID: "ext", Revision: "3"}
	if err := validateRouting(c, cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Routing.Routes = nil
	if err := validateRouting(c, cfg); err != nil {
		t.Fatal(err)
	}
}

func TestRoutePreview(t *testing.T) {
	c, cfg := routeFixture()
	for at, open := range map[string]bool{
		"2026-03-08T06:14:59.999Z":  false,
		"2026-03-08T06:15:00Z":      true,
		"2026-03-08T07:14:59Z":      true,
		"2026-03-08T07:15:00Z":      false,
		"2026-11-01T05:30:00Z":      true,
		"2026-11-01T06:30:00Z":      true,
		"2026-12-19T02:00:00-05:00": true,
		"2026-12-19T04:00:00-05:00": false,
		"2026-12-26T02:00:00-05:00": false,
	} {
		input, _ := json.Marshal(map[string]string{"ResourceID": "phone", "At": at})
		result, err := preview(c, cfg, input)
		if err != nil {
			t.Fatal(err)
		}
		p := result.(routePreview)
		if p.Open != open || (open && (p.Target.ID != "q" || !slices.Equal(p.Eligible, []string{"b"}))) || (!open && (p.Target.ID != "ivr" || p.Target.Revision != "4")) {
			t.Errorf("%s preview %+v", at, p)
		}
	}
	for _, bad := range []string{`{"ResourceID":"unknown"}`, `{"At":"yesterday"}`, `{"Routing":{"Zone":"Europe/Invalid"}}`, `{"Tenant":"someone"}`} {
		if _, err := preview(c, cfg, []byte(bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
	for _, end := range []string{"00:00", "24:00"} {
		draft := Routing{Zone: "UTC", Weekly: []Window{{Day: 0, Start: "00:00", End: end}}}
		input, _ := json.Marshal(map[string]any{"At": "2026-11-01T23:59:59Z", "Routing": draft})
		result, err := preview(c, cfg, input)
		if err != nil || !result.(routePreview).Open {
			t.Error(end, err)
		}
	}
}
