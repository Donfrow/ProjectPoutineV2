package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/wirejson"
)

var errAlert = errors.New("callback alert unavailable")

func CallbackAlertSchedule(g Graph) string {
	if g.Channel != "digital" || g.Role != "callbackAlert" {
		return ""
	}
	var config struct {
		ScheduleID string `json:"scheduleId"`
	}
	for _, n := range g.Nodes {
		if n.Kind == "start" && wirejson.Decode(n.Config, &config) && fixedQueueUUID.MatchString(config.ScheduleID) &&
			config.ScheduleID != "00000000-0000-0000-0000-000000000000" {
			return config.ScheduleID
		}
	}
	return ""
}

func alertFact(name string) bool {
	return identifier.MatchString(name) && strings.HasPrefix(name, "system.qcb_") && len(name) > len("system.qcb_")
}

// Use a condition-only namespace so the ordinary expression parser need not
// accept system names as writable variables. Remap all operands to avoid
// collisions with user variables, even when a name equals a generated alias.
func alertCondition(n Node, values, facts map[string]any) (Node, map[string]any, bool) {
	var cfg conditionConfig
	if !wirejson.Decode(n.Config, &cfg) || len(cfg.Branches) > maxExits {
		return n, nil, false
	}
	view := map[string]any{}
	for i, b := range cfg.Branches {
		var name string
		alias := "operand" + strconv.Itoa(i)
		switch {
		case len(b.Expression) > 0:
			var expr string
			if json.Unmarshal(b.Expression, &expr) != nil || len(expr) > 2000 {
				return n, nil, false
			}
			parts := comparisonSyntax.FindStringSubmatch(expr)
			if parts == nil {
				return n, nil, false
			}
			name = parts[1]
			cfg.Branches[i].Expression, _ = json.Marshal(alias + parts[2] + parts[3])
		case len(b.Variable) > 0:
			if json.Unmarshal(b.Variable, &name) != nil {
				return n, nil, false
			}
			cfg.Branches[i].Variable, _ = json.Marshal(alias)
		default:
			continue
		}
		if alertFact(name) {
			view[alias] = facts[name]
		} else if writableVariable(name) {
			if value, exists := values[name]; exists && value == nil {
				return n, nil, false
			}
			view[alias] = values[name]
		} else {
			return n, nil, false
		}
	}
	n.Config, _ = json.Marshal(cfg)
	_, problem, ok := parseCondition(n)
	return n, view, ok && problem == ""
}

func ValidateCallbackAlert(g Graph) []Issue {
	if issues := Validate(g); len(issues) > 0 {
		return issues
	}
	if CallbackAlertSchedule(g) == "" {
		return []Issue{{Code: "invalid_alert_schedule", Field: "config", Message: "Choose a digital callback alert with a fixed hours schedule."}}
	}
	if cycle, tooLong, _ := executionPathLimits(g.Nodes); cycle || tooLong {
		return []Issue{{Code: "invalid_alert_path", Field: "exits", Message: "Use an acyclic alert with at most 128 steps per path."}}
	}
	for _, n := range g.Nodes {
		ok := false
		switch n.Kind {
		case "start":
			ok = true
		case "condition":
			_, _, ok = alertCondition(n, nil, nil)
		case "setVariable":
			_, problem, supported := parseAssignment(n)
			ok = supported && problem == ""
		case "schedule":
			_, problem, supported := parseWeeklySchedule(n)
			ok = supported && problem == ""
		case "disconnect", "queueInfo", "queueStats", "logEntry":
			ok = len(n.Config) == 0 || wirejson.Decode(n.Config, &struct{}{})
		}
		if !ok || len(n.BasicTreatment) > 0 {
			return []Issue{{Code: "invalid_alert_node", NodeID: n.ID, Field: "config", Message: "Choose a supported local alert configuration."}}
		}
	}
	return nil
}

// RunCallbackAlert operates only on a private copy. The caller owns the
// approved revision, hours check and durable pre-execution firing record.
func RunCallbackAlert(ctx context.Context, g Graph, vars map[string]json.RawMessage, facts map[string]any, now time.Time) (map[string]json.RawMessage, error) {
	if now.IsZero() || len(vars) > maxVariables || len(facts) > maxVariables || len(ValidateCallbackAlert(g)) > 0 {
		return nil, errAlert
	}
	values := map[string]any{}
	secure := map[string]bool{}
	for k, raw := range vars {
		if !writableVariable(k) {
			return nil, errAlert
		}
		if v, ok := primitive(raw); ok {
			values[k] = v
			continue
		}
		var marker struct {
			Kind   string `json:"kind"`
			Secure bool   `json:"secure"`
		}
		if !wirejson.Decode(raw, &marker) || !marker.Secure || !identifier.MatchString(marker.Kind) {
			return nil, errAlert
		}
		secure[k] = true
		values[k] = nil
	}
	snapshot := map[string]any{}
	for k, v := range facts {
		if !alertFact(k) {
			return nil, errAlert
		}
		data, err := json.Marshal(v)
		value, ok := primitive(data)
		if !ok || err != nil {
			return nil, errAlert
		}
		snapshot[k] = value
	}
	nodes := map[string]Node{}
	current := ""
	for _, n := range g.Nodes {
		nodes[n.ID] = n
		if n.Kind == "start" {
			current = n.ID
		}
	}
	for range maxVisits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		n := nodes[current]
		view := values
		switch n.Kind {
		case "disconnect":
			changes := map[string]json.RawMessage{}
			for k, v := range values {
				if secure[k] {
					continue
				}
				if orig, ok := primitive(vars[k]); !ok || orig != v {
					changes[k], _ = json.Marshal(v)
				}
			}
			return changes, nil
		case "condition":
			var valid bool
			n, view, valid = alertCondition(n, values, snapshot)
			if !valid {
				return nil, errAlert
			}
		case "setVariable":
			a, _, _ := parseAssignment(n)
			if secure[a.variable] {
				return nil, errAlert
			}
		case "queueInfo", "queueStats":
			// Both nodes use the original waiting snapshot. An unavailable
			// wait must not masquerade as an estimate of zero.
			key, minimum := "system.qcb_position", int64(1)
			if n.Kind == "queueStats" {
				key, minimum = "system.qcb_ewt_seconds", 0
			}
			v, found := snapshot[key].(int64)
			current = n.Exits["next"]
			if !found || v < minimum {
				current = n.Exits["error"]
				if current == "" {
					return nil, errAlert
				}
			}
			continue
		case "logEntry":
			// Log Entry uses only the caller's durable marker and emits no text.
			current = n.Exits["next"]
			continue
		}
		exit, problem, ok := step(n, view, &now)
		if !ok {
			return nil, errAlert
		}
		if problem != "" {
			exit = "error"
		}
		current = n.Exits[exit]
		if current == "" {
			return nil, errAlert
		}
	}
	return nil, errAlert
}
