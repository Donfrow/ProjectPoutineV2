package main

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Links use catalog IDs only. Names and membership are resolved inside the
// authenticated tenant, so a snapshot never becomes a second user directory.
type People struct {
	Extensions []ExtensionLink   `json:"Extensions"`
	Skills     []Skill           `json:"Skills"`
	Groups     []PermissionGroup `json:"Groups"`
}

type ExtensionLink struct {
	UserID      string `json:"UserID"`
	ExtensionID string `json:"ExtensionID"`
}
type Skill struct {
	Name    string   `json:"Name"`
	Members []string `json:"Members"`
	Queues  []string `json:"Queues"`
}
type PermissionGroup struct {
	Name        string   `json:"Name"`
	Members     []string `json:"Members"`
	Permissions []string `json:"Permissions"`
}

var delegated = [...]string{"people", "skills", "routing"}

// Enter explicit mode without losing existing access. Once in explicit mode
// never fall back to broad default grants by deleting the last group.
func validateGroupTransition(c Catalog, owner string, before, after []PermissionGroup) error {
	if len(after) == 0 {
		return errors.New("Keep at least one permission group. Edit it or create a replacement first.")
	}
	if len(before) != 0 {
		return nil
	}
	granted := make(map[string]map[string]bool)
	for _, group := range after {
		for _, id := range group.Members {
			if granted[id] == nil {
				granted[id] = make(map[string]bool)
			}
			for _, key := range group.Permissions {
				granted[id][key] = true
			}
		}
	}
	for _, u := range c.Users {
		if u.Role == "admin" && u.ID != owner && len(granted[u.ID]) != len(delegated) {
			return errors.New("The first groups must preserve every current admin's access. Refresh and create the groups again.")
		}
	}
	return nil
}

// Group administration cannot be delegated. The caller authenticates the
// actor as an active tenant admin before resolving these edit grants.
func permissions(p People, actor, owner string) []string {
	if actor == "" {
		return []string{}
	}
	if actor == owner {
		return []string{"people", "skills", "routing", "groups"}
	}
	result := []string{}
	for _, capability := range delegated {
		granted := len(p.Groups) == 0
		for _, g := range p.Groups {
			if slices.Contains(g.Members, actor) && slices.Contains(g.Permissions, capability) {
				granted = true
				break
			}
		}
		if granted {
			result = append(result, capability)
		}
	}
	return result
}

// Never replace unrelated sections with incoming data, even when the browser
// submits the complete snapshot.
func mergePeople(before, after People, section string) (People, error) {
	switch section {
	case "people":
		before.Extensions = after.Extensions
	case "skills":
		before.Skills = after.Skills
	case "groups":
		before.Groups = after.Groups
	default:
		return before, errors.New("Unknown account settings section.")
	}
	return before, nil
}

func uniquePeopleName(names map[string]bool, name string) bool {
	if name == "" || strings.TrimSpace(name) != name || utf8.RuneCountInString(name) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	key := strings.ToLower(name)
	if names[key] {
		return false
	}
	names[key] = true
	return true
}

func uniqueMembers(ids []string, allowed map[string]bool) bool {
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] || !allowed[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func validatePeople(c Catalog, p People) error {
	users, admins, agents, queues, extensions := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, u := range c.Users {
		users[u.ID] = true
		admins[u.ID] = u.Role == "admin"
		agents[u.ID] = u.Role == "agent"
	}
	for _, q := range c.Queues {
		queues[q.ID] = true
	}
	for _, r := range c.Resources {
		if r.Kind == "extension" {
			extensions[r.ID] = true
		}
	}
	for _, link := range p.Extensions {
		if link.UserID == "" || link.ExtensionID == "" || !users[link.UserID] || !extensions[link.ExtensionID] {
			return errors.New("Assign each active user and each available extension at most once.")
		}
		delete(users, link.UserID)
		delete(extensions, link.ExtensionID)
	}
	skillNames := map[string]bool{}
	for _, s := range p.Skills {
		if !uniquePeopleName(skillNames, s.Name) {
			return errors.New("Give each skill a unique name of 1 to 80 characters.")
		}
		if !uniqueMembers(s.Members, agents) || !uniqueMembers(s.Queues, queues) {
			return errors.New("Check that all skill assignments refer to active agents and queues in this tenant, without duplicates.")
		}
	}
	groupNames := map[string]bool{}
	editable := map[string]bool{}
	for _, key := range delegated {
		editable[key] = true
	}
	for _, g := range p.Groups {
		if !uniquePeopleName(groupNames, g.Name) {
			return errors.New("Give each permission group a unique name of 1 to 80 characters.")
		}
		if !uniqueMembers(g.Members, admins) || !uniqueMembers(g.Permissions, editable) {
			return errors.New("Choose only current tenant admins and supported permissions, without duplicates.")
		}
	}
	return nil
}

// Preview only. Availability, capacity and live routing policies are not
// considered. No configured skill can widen the actual queue membership.
func eligible(c Catalog, p People, queueID string) []string {
	result := []string{}
	idx := slices.IndexFunc(c.Queues, func(q Queue) bool { return q.ID == queueID })
	if idx < 0 || queueID == "" {
		return result
	}
	candidates := map[string]bool{}
	for _, id := range c.Queues[idx].Members {
		candidates[id] = true
	}
	for _, skill := range p.Skills {
		if !slices.Contains(skill.Queues, queueID) {
			continue
		}
		next := map[string]bool{}
		for _, id := range skill.Members {
			if candidates[id] {
				next[id] = true
			}
		}
		candidates = next
	}
	for _, u := range c.Users {
		if u.Role == "agent" && u.ID != "" && candidates[u.ID] {
			result = append(result, u.ID)
			delete(candidates, u.ID)
		}
	}
	slices.Sort(result)
	return result
}
