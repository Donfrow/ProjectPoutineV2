package workflow

import (
	"bytes"
	"fmt"

	"projectpoutinev2/internal/wirejson"
)

// ValidateSynthetic checks every path available to the local synthetic runner.
// Conditions and schedules still require appropriately typed inputs.
func ValidateSynthetic(graph Graph) []Issue {
	return validateExecutionGraph(graph, false, false)
}

// ValidateVoiceGraph checks a bounded standard voice graph eligible for a
// pinned local call, including its allowlisted switch effects.
func ValidateVoiceGraph(graph Graph) []Issue {
	return validateExecutionGraph(graph, true, false)
}

func validateExecutionGraph(graph Graph, voiceEffects, bookingPreview bool) []Issue {
	if issues := Validate(graph); len(issues) != 0 {
		return issues
	}
	if voiceEffects && !standardVoice(graph) {
		return []Issue{{Code: "unsupported_voice_role", Field: "role", Message: "Publish a standard voice workflow for local calls."}}
	}
	if graph.Role != "standard" {
		return []Issue{{Code: "unsupported_synthetic_role", Field: "role", Message: "Publish only standard voice or digital workflows for synthetic use."}}
	}

	nonCuePredecessors := make(map[string]bool)
	if voiceEffects {
		if MixedVoice(graph) {
			if issue := mixedVoiceIssue(graph, bookingPreview); issue != nil {
				return []Issue{*issue}
			}
		}
		for _, node := range graph.Nodes {
			if node.Kind != VoiceAudio {
				for _, target := range node.Exits {
					nonCuePredecessors[target] = true
				}
			}
		}
	}
	var issues []Issue
	for _, node := range graph.Nodes {
		var issue *Issue
		if voiceEffects && node.Kind == VoiceCallback {
			issue = callbackNodeIssue(node, graph.Nodes, bookingPreview)
		} else if voiceEffects && isVoiceEffect(node.Kind) {
			issue = voiceEffectIssue(node, nonCuePredecessors[node.ID])
		} else {
			issue = syntheticNodeIssue(node, standardVoice(graph))
		}
		if issue != nil {
			issues = append(issues, *issue)
			if len(issues) == maxIssues {
				return issues
			}
		}
	}
	if cycle, tooLong, tooManyVoiceEffects := executionPathLimits(graph.Nodes); cycle {
		issues = append(issues, Issue{Code: "synthetic_cycle", Field: "exits", Message: "Published local workflows must have no cycles."})
	} else if tooLong {
		issues = append(issues, Issue{Code: "synthetic_path_limit", Field: "exits", Message: "Every published path must finish within 128 steps."})
	} else if voiceEffects && tooManyVoiceEffects {
		issues = append(issues, Issue{Code: "voice_effect_path_limit", Field: "exits",
			Message: fmt.Sprintf("A voice path can include at most %d native voice steps in total.", MaxVoiceEffectsPerPath)})
	}
	return issues
}

func syntheticNodeIssue(node Node, voice bool) *Issue {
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
	case "enqueue":
		if !voice {
			issue.Code, issue.Field = "synthetic_runtime_required", "kind"
			issue.Message = "Fixed Enqueue preview is available for standard voice workflows."
			break
		}
		_, issue.Message = parseEnqueue(node)
		if issue.Message == "" {
			return nil
		}
	default:
		issue.Code, issue.Field = "synthetic_runtime_required", "kind"
		issue.Message = "This node requires a runtime beyond synthetic workflow publication."
	}
	return &issue
}

func executionPathLimits(nodes []Node) (cycle, tooLong, tooManyVoiceEffects bool) {
	byID := make(map[string]Node, len(nodes))
	incoming := make(map[string]int, len(nodes))
	depth := make(map[string]int, len(nodes))
	voiceEffects := make(map[string]int, len(nodes))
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
		node := byID[id]
		if isVoiceEffect(node.Kind) {
			voiceEffects[id]++
			tooManyVoiceEffects = tooManyVoiceEffects || voiceEffects[id] > MaxVoiceEffectsPerPath
		}
		for _, next := range node.Exits {
			depth[next] = max(depth[next], depth[id]+1)
			voiceEffects[next] = max(voiceEffects[next], voiceEffects[id])
			incoming[next]--
			if incoming[next] == 0 {
				pending = append(pending, next)
			}
		}
	}
	return visited != len(nodes), tooLong, tooManyVoiceEffects
}
