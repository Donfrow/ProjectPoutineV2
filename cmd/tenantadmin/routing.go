package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"projectpoutinev2/internal/inbound"
	"projectpoutinev2/internal/wirejson"
)

type Routing = inbound.Routing
type Window = inbound.Window
type Holiday = inbound.Holiday
type InboundRoute = inbound.InboundRoute
type Destination = inbound.Destination

func validateRouting(c Catalog, cfg Config) error {
	r := cfg.Routing
	if err := inbound.Validate(r); err != nil {
		return err
	}
	resources := map[string]Resource{}
	for _, item := range c.Resources {
		resources[item.ID] = item
	}
	queues := map[string]bool{}
	for _, q := range c.Queues {
		queues[q.ID] = true
	}
	workflows := map[string]Workflow{}
	for _, wf := range c.Workflows {
		workflows[wf.ID] = wf
	}
	assigned := map[string]bool{}
	for _, route := range r.Routes {
		source := resources[route.ResourceID]
		if route.ResourceID == "" || route.Revision == "" || (source.Kind != "did" && source.Kind != "smsnumber") || source.Revision != route.Revision {
			return errors.New("A number has changed or is unavailable. Reassign it or remove its route.")
		}
		if assigned[source.ID] {
			return errors.New("Assign only one route per number.")
		}
		assigned[source.ID] = true
		if route.Open == (Destination{}) && route.Closed == (Destination{}) {
			return errors.New("Choose an open or closed destination, or unassign the number.")
		}
		for _, dst := range []Destination{route.Open, route.Closed} {
			if dst == (Destination{}) {
				continue
			}
			if dst.ID == "" {
				return errors.New("Select a destination for the number.")
			}
			switch dst.Kind {
			case "queue":
				if !queues[dst.ID] || dst.Revision != "" {
					return errors.New("Select an existing queue in this tenant.")
				}
			case "extension":
				ext := resources[dst.ID]
				if source.Kind != "did" || ext.Kind != "extension" || dst.Revision == "" || ext.Revision != dst.Revision {
					return errors.New("Select a current tenant extension for a voice number. SMS cannot target an extension.")
				}
			case "workflow":
				wf := workflows[dst.ID]
				channel := "voice"
				if source.Kind == "smsnumber" {
					channel = "digital"
				}
				if wf.Channel != channel || wf.Role != "standard" || wf.Revision == "" || wf.Revision != dst.Revision {
					return fmt.Errorf("Select a current published %s workflow. Reconfirm its revision after publishing changes.", channel)
				}
			default:
				return errors.New("Unknown inbound destination.")
			}
		}
	}
	return nil
}

// Compare wall times, not elapsed hours: both occurrences of a repeated clock
// reading have identical availability, and no skipped reading is invented.
type routePreview struct {
	LocalTime string
	Open      bool
	Reason    string
	Target    Destination
	Eligible  []string
}

func preview(c Catalog, cfg Config, input json.RawMessage) (any, error) {
	var in struct {
		ResourceID string   `json:"ResourceID"`
		At         string   `json:"At"`
		Routing    *Routing `json:"Routing"`
	}
	if !wirejson.Decode(input, &in) {
		return nil, errors.New("Check the preview input.")
	}
	if in.Routing != nil {
		cfg.Routing = *in.Routing
	}
	if err := validateRouting(c, cfg); err != nil {
		return nil, err
	}
	zone, err := inbound.Location(cfg.Routing)
	if err != nil {
		return nil, err
	}
	at := time.Now()
	if in.At != "" {
		at, err = time.Parse(time.RFC3339, in.At)
		if err != nil {
			return nil, errors.New("Use a timestamp with a UTC offset, such as 2026-07-01T14:00:00Z.")
		}
	}
	local := at.In(zone)
	result := routePreview{LocalTime: local.Format(time.RFC3339), Eligible: []string{}}
	result.Open, result.Reason = inbound.Open(cfg.Routing, local)
	if in.ResourceID == "" {
		return result, nil
	}
	available := false
	for _, v := range c.Resources {
		if v.ID == in.ResourceID && (v.Kind == "did" || v.Kind == "smsnumber") {
			available = true
			break
		}
	}
	if !available {
		return nil, errors.New("Choose a number assigned to this tenant.")
	}
	for _, route := range cfg.Routing.Routes {
		if route.ResourceID != in.ResourceID {
			continue
		}
		result.Target = route.Closed
		if result.Open {
			result.Target = route.Open
		}
		if result.Target.Kind == "queue" {
			result.Eligible = eligible(c, cfg.People, result.Target.ID)
		}
		break
	}
	return result, nil
}
