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

type accountChange struct {
	UserID      string   `json:"UserID"`
	Permissions []string `json:"Permissions"`
}

// Read the pre-change policy. Legacy tenants without groups granted all three
// edits to active admins. Existing group grants never become personal grants.
func (cfg Config) accountGrants(c Catalog, owner string) map[string][]string {
	if cfg.Accounts != nil {
		return cfg.Accounts
	}
	grants := make(map[string][]string)
	if owner != "" && len(cfg.People.Groups) == 0 {
		for _, u := range c.Users {
			if u.Role == "admin" && u.ID != owner {
				grants[u.ID] = slices.Clone(delegated[:])
			}
		}
	}
	return grants
}

// Group administration cannot be delegated. The caller authenticates the
// actor as an active tenant admin before resolving these edit grants.
func permissions(cfg Config, actor, owner string) []string {
	if actor == "" || owner == "" {
		return []string{}
	}
	if actor == owner {
		return []string{"people", "skills", "routing", "groups", "accounts", "dialing"}
	}
	result := []string{}
	for _, capability := range delegated {
		granted := slices.Contains(cfg.Accounts[actor], capability)
		for _, g := range cfg.People.Groups {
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
	users, agents, queues, extensions := map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, u := range c.Users {
		users[u.ID] = true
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
	return nil
}

func editablePermissions(keys []string) bool {
	editable := map[string]bool{}
	for _, key := range delegated {
		editable[key] = true
	}
	return uniqueMembers(keys, editable)
}

func validateGroups(c Catalog, before, groups []PermissionGroup) error {
	if groups == nil {
		return errors.New("Supply a group list, including an empty list to remove all groups.")
	}
	admins := map[string]bool{}
	for _, u := range c.Users {
		admins[u.ID] = u.Role == "admin"
	}
	existing := make(map[string]PermissionGroup, len(before))
	for _, g := range before {
		existing[g.Name] = g
	}
	groupNames := map[string]bool{}
	for _, g := range groups {
		if !uniquePeopleName(groupNames, g.Name) {
			return errors.New("Give each permission group a unique name of 1 to 80 characters.")
		}
		// An inactive member in an untouched group must not prevent removal
		// of another group. Changed groups can reference active admins only.
		old, found := existing[g.Name]
		unchanged := found && slices.Equal(old.Members, g.Members) && slices.Equal(old.Permissions, g.Permissions)
		if !editablePermissions(g.Permissions) || (!unchanged && !uniqueMembers(g.Members, admins)) {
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
