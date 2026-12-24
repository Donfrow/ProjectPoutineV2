package main

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
)

type dialRule struct {
	Pattern    string `json:"pattern"`
	Expression string `json:"expression"`
}

// This small grammar emits only literal digits and fixed-width digit classes.
// FreeSWITCH uses the same expressions in its destination_number conditions.
func dialExpression(p string) (string, bool) {
	if len(p) == 0 || len(p) > 96 {
		return "", false
	}
	var b strings.Builder
	b.WriteByte('^')
	i, positions := 0, 0
	if p[0] == '+' {
		b.WriteString(`\+`)
		i++
		positions++
	}
	if i == len(p) {
		return "", false
	}
	digit := func(c byte) bool { return c >= '0' && c <= '9' }
	for i < len(p) {
		positions++
		if positions > 32 {
			return "", false
		}
		c := p[i]
		i++
		switch c {
		case 'X':
			b.WriteString("[0-9]")
		case 'N':
			b.WriteString("[2-9]")
		case 'Z':
			b.WriteString("[1-9]")
		case '[':
			start := i - 1
			if i == len(p) || p[i] == ']' {
				return "", false
			}
			for i < len(p) && p[i] != ']' {
				if !digit(p[i]) {
					return "", false
				}
				lo := p[i]
				i++
				if i < len(p) && p[i] == '-' {
					i++
					if i == len(p) || !digit(p[i]) || p[i] <= lo {
						return "", false
					}
					i++
				}
			}
			if i == len(p) {
				return "", false
			}
			i++
			b.WriteString(p[start:i])
		default:
			if !digit(c) {
				return "", false
			}
			b.WriteByte(c)
		}
	}
	b.WriteByte('$')
	return b.String(), true
}

func dialRules(input string) ([]dialRule, error) {
	seen := map[string]bool{}
	var out []dialRule
	for i, line := range strings.Split(input, "\n") {
		p := strings.TrimSpace(line)
		if p == "" || seen[p] {
			continue
		}
		expr, ok := dialExpression(p)
		if !ok {
			return nil, fmt.Errorf("Check line %d. Use up to 32 positions with digits, X, N, Z, digit sets or ranges and an optional leading +.", i+1)
		}
		if len(out) >= 100 {
			return nil, fmt.Errorf("Use at most 100 unique patterns.")
		}
		seen[p] = true
		out = append(out, dialRule{p, expr})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("Enter at least one dial pattern.")
	}
	return out, nil
}

func matchDialRule(rules []dialRule, digits string) string {
	if len(digits) > 32 || !telecomDigits.MatchString(digits) {
		return ""
	}
	for _, rule := range rules {
		if matched, err := regexp.MatchString(rule.Expression, digits); err == nil && matched {
			return rule.Pattern
		}
	}
	return ""
}

type dialPreset struct {
	Name     string `json:"name"`
	Patterns string `json:"patterns"`
	Example  string `json:"example"`
}

func nanpFormats(prefixes []string) string {
	var lines []string
	for _, p := range prefixes {
		for _, country := range []string{"", "1", "+1"} {
			lines = append(lines, country+p+"NXXXXXX")
		}
	}
	return strings.Join(lines, "\n")
}

func nanpPresets() []dialPreset {
	standard := "NXXNXXXXXX"
	return []dialPreset{
		{"NANP · all three formats", nanpFormats([]string{"NXX"}), "4165550123"},
		{"NANP · 10 digits", standard, "2125550123"},
		{"NANP · 1 + 10 digits", "1" + standard, "12125550123"},
		{"NANP · +1 international", "+1" + standard, "+14165550123"},
		{"NANP · toll-free only", nanpFormats([]string{"800", "833", "844", "855", "866", "877", "888"}), "+18005550123"},
	}
}

func (app *application) dialPreview(w http.ResponseWriter, r *http.Request) {
	if _, ok := app.consoleAccess(w, r, "read"); !ok {
		return
	}
	if r.Method == http.MethodGet {
		write(w, 200, map[string]any{"presets": nanpPresets()})
		return
	}
	var in struct {
		Patterns string `json:"patterns"`
		Digits   string `json:"digits"`
	}
	if !decode(w, r, &in) {
		return
	}
	rules, err := dialRules(in.Patterns)
	if err != nil {
		write(w, 422, map[string]string{"error": err.Error()})
		return
	}
	matched := matchDialRule(rules, in.Digits)
	write(w, 200, map[string]any{"rules": rules, "allowed": matched != "", "matched": matched})
}
