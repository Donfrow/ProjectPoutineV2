package main

import (
	"errors"
	"slices"

	"projectpoutinev2/internal/dialplan"
	"projectpoutinev2/internal/wirejson"
)

var errAssignedPlan = errors.New("Remove the plan's user and group assignments and save before deleting or renaming it.")

func dialDirectory(c Catalog, groups []PermissionGroup) (agents, names map[string]bool) {
	agents, names = map[string]bool{}, map[string]bool{}
	for _, u := range c.Users {
		if u.Role == "agent" {
			agents[u.ID] = true
		}
	}
	for _, g := range groups {
		names[g.Name] = true
	}
	return
}

// DPL-2. Group names are exact keys. Removing a group (including a rename)
// drops both its roster and its grants in the same edit. A group subsequently
// created with that name cannot recover the previous group's access.
func (cfg *Config) pruneDialing(c Catalog) {
	agents, names := dialDirectory(c, cfg.People.Groups)
	inactive := func(id string) bool { return !agents[id] }
	for i := range cfg.Dialing.Plans {
		plan := &cfg.Dialing.Plans[i]
		plan.Users = slices.DeleteFunc(plan.Users, inactive)
		plan.Groups = slices.DeleteFunc(plan.Groups, func(name string) bool { return !names[name] })
	}
	cfg.Dialing.Memberships = slices.DeleteFunc(cfg.Dialing.Memberships, func(g dialplan.Membership) bool { return !names[g.Name] })
	for i := range cfg.Dialing.Memberships {
		g := &cfg.Dialing.Memberships[i]
		g.Members = slices.DeleteFunc(g.Members, inactive)
	}
}

func (cfg *Config) changeDialing(c Catalog, raw []byte) error {
	var next dialplan.Policy
	if !wirejson.Decode(raw, &next) || next.Plans == nil || next.Memberships == nil {
		return errors.New("Supply both the plans and the group memberships. Use an empty list to clear either.")
	}
	if err := next.Normalize(); err != nil {
		return err
	}
	agents, names := dialDirectory(c, cfg.People.Groups)
	retained := map[string]bool{}
	for _, plan := range next.Plans {
		if !uniqueMembers(plan.Users, agents) || !uniqueMembers(plan.Groups, names) {
			return errors.New("Choose current agents and permission groups in this tenant, without duplicates.")
		}
		retained[plan.Name] = true
	}
	for _, g := range next.Memberships {
		if !names[g.Name] || !uniqueMembers(g.Members, agents) {
			return errors.New("Choose a current permission group and active agents in this tenant, without duplicates.")
		}
	}
	for _, plan := range cfg.Dialing.Plans {
		if !retained[plan.Name] && (len(plan.Users) != 0 || len(plan.Groups) != 0) {
			return errAssignedPlan
		}
	}
	cfg.Dialing = next
	return nil
}
