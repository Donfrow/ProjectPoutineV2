package workflow

import (
	"bytes"

	"projectpoutinev2/internal/wirejson"
)

// ValidateSynthetic checks every path available to the local synthetic runner.
// Conditions and schedules still require appropriately typed inputs.
func ValidateSynthetic(graph Graph) []Issue {
	if issues := Validate(graph); len(issues) != 0 {
		return issues
	}
	if graph.Role != "standard" {
		return []Issue{{Code: "unsupported_synthetic_role", Field: "role", Message: "Publish only standard voice or digital workflows for synthetic use."}}
	}

	var issues []Issue
	for _, node := range graph.Nodes {
		if issue := syntheticNodeIssue(node); issue != nil {
			issues = append(issues, *issue)
			if len(issues) == maxIssues {
				return issues
			}
		}
	}
	if cycle, tooLong := syntheticPathLimits(graph.Nodes); cycle {
		issues = append(issues, Issue{Code: "synthetic_cycle", Field: "exits", Message: "Published synthetic workflows must have no cycles."})
	} else if tooLong {
		issues = append(issues, Issue{Code: "synthetic_path_limit", Field: "exits", Message: "Every synthetic path must finish within 128 steps."})
	}
	return issues
}

func syntheticNodeIssue(node Node) *Issue {
	issue := Issue{Code: "unsupported_synthetic_config", NodeID: node.ID, Field: "config"}
	switch node.Kind {
	case "start", "disconnect":
		config := bytes.TrimSpace(node.Config)
		if len(config) == 0 || (config[0] == '{' && wirejson.Decode(config, &struct{}{})) {
			return nil
		}
		issue.Message = "This node accepts no configuration in a published synthetic workflow."
	case "condition":
		branches, problem, supported := parseCondition(node)
		if !supported {
			problem = "Configure Condition with synthetic variables, boolean literals or whole-number comparisons."
		}
		for _, branch := range branches {
			if branch.variable != "" && !writableVariable(branch.variable) {
				problem = "Condition may read only ordinary synthetic variable names."
				break
			}
		}
		if problem == "" {
			return nil
		}
		issue.Message = problem
	case "setVariable":
		_, problem, supported := parseAssignment(node)
		if !supported {
			problem = "Configure Set Variable with a synthetic name and a literal or counter operation."
		}
		if problem == "" {
			return nil
		}
		issue.Message = problem
	case "schedule":
		_, problem, supported := parseWeeklySchedule(node)
		if !supported {
			problem = "Configure weekly Schedule for synthetic publication."
		}
		if problem != "" {
			issue.Message = problem
			break
		}
		for _, name := range []string{"holiday", "event", "manualOverride", "closingSoon"} {
			if node.Exits[name] != "" {
				issue.Field = "exits"
				issue.Message = "Weekly Schedule cannot connect holiday, event, manual override or closing soon exits."
				return &issue
			}
		}
		return nil
	default:
		issue.Code, issue.Field = "synthetic_runtime_required", "kind"
		issue.Message = "This node requires a runtime beyond synthetic workflow publication."
	}
	return &issue
}

func syntheticPathLimits(nodes []Node) (cycle, tooLong bool) {
	byID := make(map[string]Node, len(nodes))
	incoming := make(map[string]int, len(nodes))
	depth := make(map[string]int, len(nodes))
	var pending []string
	for _, node := range nodes {
		byID[node.ID] = node
		for _, next := range node.Exits {
			incoming[next]++
		}
	}
	for _, node := range nodes {
		if incoming[node.ID] == 0 {
			pending = append(pending, node.ID)
			depth[node.ID] = 1
		}
	}
	visited := 0
	for len(pending) > 0 {
		id := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		visited++
		tooLong = tooLong || depth[id] > maxVisits
		for _, next := range byID[id].Exits {
			depth[next] = max(depth[next], depth[id]+1)
			incoming[next]--
			if incoming[next] == 0 {
				pending = append(pending, next)
			}
		}
	}
	return visited != len(nodes), tooLong
}
