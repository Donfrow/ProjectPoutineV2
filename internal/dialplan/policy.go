// Package dialplan implements the tenant's DPL-1..3 policy. An operator's
// trunk selection patterns have different syntax and confer no user access.
package dialplan

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"projectpoutinev2/internal/wirejson"
)

type Policy struct {
	Plans       []Plan       `json:"Plans"`
	Memberships []Membership `json:"Memberships"`
}

type Plan struct {
	Name     string   `json:"Name"`
	Patterns []string `json:"Patterns"`
	Tags     []string `json:"Tags"`
	Users    []string `json:"Users"`
	Groups   []string `json:"Groups"`
}

// Membership is the agent roster of an existing permission group. This roster
// never contributes to an administrator's delegated settings permissions.
type Membership struct {
	Name    string   `json:"Name"`
	Members []string `json:"Members"`
}

func ValidDigits(s string) bool { return valid(s, false) }

func valid(s string, pattern bool) bool {
	if len(s) > 32 {
		return false
	}
	s = strings.TrimPrefix(s, "+")
	if s == "" {
		return false
	}
	for i := range len(s) {
		if (s[i] < '0' || s[i] > '9') && !(pattern && s[i] == 'X') {
			return false
		}
	}
	return true
}

func uniqueName(seen map[string]bool, value string) bool {
	key := strings.ToLower(value)
	if value == "" || strings.TrimSpace(value) != value || utf8.RuneCountInString(value) > 80 ||
		strings.IndexFunc(value, unicode.IsControl) >= 0 || seen[key] {
		return false
	}
	seen[key] = true
	return true
}

// Normalize removes duplicate patterns in input order. Tenant Admin also
// validates every referenced user and group against its locked catalog.
func (p *Policy) Normalize() error {
	names := map[string]bool{}
	for i := range p.Plans {
		plan := &p.Plans[i]
		if !uniqueName(names, plan.Name) {
			return errors.New("Give each dial plan a unique name of 1 to 80 characters.")
		}
		tags := map[string]bool{}
		for _, tag := range plan.Tags {
			if !uniqueName(tags, tag) {
				return errors.New("Give each tag a unique name of 1 to 80 characters.")
			}
		}
		seen := map[string]bool{}
		unique := plan.Patterns[:0]
		for _, pattern := range plan.Patterns {
			if !valid(pattern, true) {
				return errors.New("Use 1 to 32 characters per pattern, with digits, X and an optional leading +.")
			}
			if !seen[pattern] {
				seen[pattern] = true
				unique = append(unique, pattern)
			}
		}
		if len(unique) == 0 || len(unique) > 100 {
			return errors.New("Supply 1 to 100 unique patterns per dial plan.")
		}
		plan.Patterns = unique
	}
	groups := map[string]bool{}
	for _, g := range p.Memberships {
		if !uniqueName(groups, g.Name) {
			return errors.New("Use each permission group only once for dial memberships.")
		}
	}
	return nil
}

func matches(pattern, digits string) bool {
	if len(pattern) != len(digits) {
		return false
	}
	for i := range len(digits) {
		if pattern[i] != digits[i] && !(pattern[i] == 'X' && digits[i] != '+') {
			return false
		}
	}
	return true
}

// Allowed receives only persisted Dialing data from the authenticated
// tenant. A check is never a token for a later originate or transfer.
func Allowed(raw []byte, userID, digits string) (bool, error) {
	if userID == "" || !ValidDigits(digits) {
		return false, errors.New("Invalid dial check.")
	}
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return false, nil
	}
	var policy Policy
	if !wirejson.Decode(raw, &policy) || policy.Normalize() != nil {
		return false, errors.New("Dial policy unavailable.")
	}
	member := map[string]bool{}
	for _, g := range policy.Memberships {
		if slices.Contains(g.Members, userID) {
			member[g.Name] = true
		}
	}
	for _, plan := range policy.Plans {
		if !slices.Contains(plan.Users, userID) && !slices.ContainsFunc(plan.Groups, func(name string) bool { return member[name] }) {
			continue
		}
		for _, pattern := range plan.Patterns {
			if matches(pattern, digits) {
				return true, nil
			}
		}
	}
	return false, nil
}
