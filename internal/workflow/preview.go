package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"projectpoutinev2/internal/wirejson"
)

const (
	maxVisits    = 128
	maxVariables = 128
	maxTextBytes = 4096
)

type PreviewInput struct {
	Graph          Graph                      `json:"graph"`
	Variables      map[string]json.RawMessage `json:"variables,omitempty"`
	ExpectedDigest string                     `json:"expectedDigest,omitempty"`
}

type Visit struct {
	NodeID string `json:"nodeId"`
	Kind   string `json:"kind"`
	Exit   string `json:"exit,omitempty"`
}

type PreviewResult struct {
	Status   string  `json:"status"`
	NodeID   string  `json:"nodeId,omitempty"`
	Revision string  `json:"revision,omitempty"`
	Digest   string  `json:"digest,omitempty"`
	Trace    []Visit `json:"trace,omitempty"`
	Issues   []Issue `json:"issues,omitempty"`
}

type conditionConfig struct {
	Branches []previewBranch `json:"branches"`
}

type previewBranch struct {
	Exit       string          `json:"exit"`
	Variable   json.RawMessage `json:"variable,omitempty"`
	Literal    json.RawMessage `json:"literal,omitempty"`
	Expression json.RawMessage `json:"expression,omitempty"`
	variable   string
	literal    *bool
	comparison *integerComparison
}

type assignment struct {
	Variable  string          `json:"variable"`
	Operation json.RawMessage `json:"operation,omitempty"`
	Value     json.RawMessage `json:"value"`
}

type syntheticAssignment struct {
	variable, operation string
	value               any
}

type integerComparison struct {
	variable, operator string
	threshold          int64
}

var (
	counterAmount    = regexp.MustCompile(`^(0|[1-9][0-9]{0,18})$`)
	comparisonSyntax = regexp.MustCompile(`^[ \t]*([A-Za-z][A-Za-z0-9_.-]{0,63})[ \t]*(<=|>=|==|!=|<|>)[ \t]*([+-]?(?:0|[1-9][0-9]{0,18}))[ \t]*$`)
)

// Digest identifies the submitted graph snapshot, including its display
// metadata. It grants no publication or access rights.
func Digest(graph Graph) (string, error) {
	data, err := json.Marshal(graph)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:]), nil
}

func Preview(ctx context.Context, input PreviewInput) PreviewResult {
	if ctx.Err() != nil {
		return PreviewResult{Status: "canceled"}
	}
	graph := input.Graph
	if issues := Validate(graph); len(issues) != 0 {
		return PreviewResult{Status: "invalid_graph", Issues: issues}
	}
	digest, err := Digest(graph)
	if err != nil {
		return PreviewResult{Status: "invalid_graph", Issues: []Issue{{Code: "invalid_snapshot", Message: "Provide a valid JSON graph snapshot."}}}
	}
	result := PreviewResult{Digest: digest, Revision: graph.Revision}
	finish := func(status string) PreviewResult {
		result.Status = status
		return result
	}
	if input.ExpectedDigest != "" && input.ExpectedDigest != digest {
		return finish("revision_mismatch")
	}

	variables := make(map[string]any, len(input.Variables))
	if len(input.Variables) > maxVariables {
		result.Issues = []Issue{{Code: "variable_limit", Message: "Preview accepts up to 128 synthetic variables."}}
		return finish("invalid_input")
	}
	for name, raw := range input.Variables {
		value, valid := primitive(raw)
		if !writableVariable(name) || !valid {
			result.Issues = []Issue{{Code: "invalid_input", Message: "Use synthetic variables with ordinary names and text, true/false or whole-number values."}}
			return finish("invalid_input")
		}
		variables[name] = value
	}

	nodes := make(map[string]Node, len(graph.Nodes))
	current := ""
	for _, node := range graph.Nodes {
		nodes[node.ID] = node
		if node.Kind == "start" {
			current = node.ID
		}
	}
	for range maxVisits {
		if ctx.Err() != nil {
			return finish("canceled")
		}
		node := nodes[current]
		result.NodeID = node.ID
		visit := Visit{NodeID: node.ID, Kind: node.Kind}
		exit, problem, supported := step(node, variables)
		if !supported {
			result.Trace = append(result.Trace, visit)
			return finish("runtime_required")
		}
		if problem != "" {
			if len(result.Issues) < maxIssues {
				result.Issues = append(result.Issues, Issue{Code: "evaluation_error", NodeID: node.ID, Field: "config", Message: problem})
			}
			// A connected technical error takes priority. Otherwise fall
			// through only where the node has a standard next exit.
			exit = "error"
			if node.Kind == "schedule" && node.Exits["evaluationError"] != "" {
				exit = "evaluationError"
			} else if node.Exits[exit] == "" {
				exit = "next"
			}
			if node.Exits[exit] == "" {
				result.Trace = append(result.Trace, visit)
				return finish("evaluation_error")
			}
		}
		visit.Exit = exit
		result.Trace = append(result.Trace, visit)
		if node.Kind == "disconnect" {
			return finish("completed")
		}
		current = node.Exits[exit]
	}
	return finish("step_limit")
}

func step(node Node, variables map[string]any) (exit, problem string, supported bool) {
	switch node.Kind {
	case "start":
		return "next", "", true
	case "disconnect":
		return "", "", true
	case "condition":
		return chooseBranch(node, variables)
	case "schedule":
		return chooseScheduleExit(node, variables)
	case "setVariable":
		assignment, problem, supported := parseAssignment(node)
		if !supported || problem != "" {
			return "", problem, supported
		}
		current, exists := variables[assignment.variable]
		if !exists && len(variables) >= maxVariables {
			return "", "The synthetic variable limit was reached.", true
		}
		value, problem := assignment.apply(current, exists)
		if problem != "" {
			return "", problem, true
		}
		variables[assignment.variable] = value
		return "next", "", true
	default:
		return "", "", false
	}
}

func parseAssignment(node Node) (syntheticAssignment, string, bool) {
	var config assignment
	if !wirejson.Decode(node.Config, &config) {
		return syntheticAssignment{}, "", false
	}
	parsed := syntheticAssignment{variable: config.Variable}
	if !writableVariable(config.Variable) {
		return syntheticAssignment{}, "Set Variable requires a writable synthetic name.", true
	}
	if len(config.Operation) == 0 {
		value, valid := primitive(config.Value)
		if !valid {
			return syntheticAssignment{}, "Set Variable requires a supported literal value.", true
		}
		parsed.value = value
		return parsed, "", true
	}
	if err := json.Unmarshal(config.Operation, &parsed.operation); err != nil ||
		(parsed.operation != "increment" && parsed.operation != "decrement") {
		return syntheticAssignment{}, "Choose increment or decrement for a synthetic counter.", true
	}
	var amount string
	if err := json.Unmarshal(config.Value, &amount); err != nil || !counterAmount.MatchString(amount) {
		return syntheticAssignment{}, "Enter the counter amount as nonnegative whole-number text.", true
	}
	delta, err := strconv.ParseInt(amount, 10, 64)
	if err != nil {
		return syntheticAssignment{}, "The counter amount exceeds the signed 64-bit limit.", true
	}
	parsed.value = delta
	return parsed, "", true
}

func (assignment syntheticAssignment) apply(current any, exists bool) (any, string) {
	if assignment.operation == "" {
		return assignment.value, ""
	}
	var number int64
	if exists {
		var valid bool
		number, valid = current.(int64)
		if !valid {
			return nil, "The counter requires a whole-number synthetic variable."
		}
	}
	delta := assignment.value.(int64)
	if assignment.operation == "increment" {
		if number > math.MaxInt64-delta {
			return nil, "The counter result exceeds the signed 64-bit limit."
		}
		return number + delta, ""
	}
	if number < math.MinInt64+delta {
		return nil, "The counter result exceeds the signed 64-bit limit."
	}
	return number - delta, ""
}

func parseComparison(raw json.RawMessage) (*integerComparison, bool) {
	var expression string
	if err := json.Unmarshal(raw, &expression); err != nil || len(expression) > 2000 {
		return nil, false
	}
	parts := comparisonSyntax.FindStringSubmatch(expression)
	if parts == nil || !writableVariable(parts[1]) {
		return nil, false
	}
	threshold, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		return nil, false
	}
	return &integerComparison{variable: parts[1], operator: parts[2], threshold: threshold}, true
}

func (comparison integerComparison) matches(value int64) bool {
	switch comparison.operator {
	case "<":
		return value < comparison.threshold
	case "<=":
		return value <= comparison.threshold
	case ">":
		return value > comparison.threshold
	case ">=":
		return value >= comparison.threshold
	case "==":
		return value == comparison.threshold
	case "!=":
		return value != comparison.threshold
	default:
		return false
	}
}

func parseCondition(node Node) ([]previewBranch, string, bool) {
	var config conditionConfig
	if !wirejson.Decode(node.Config, &config) {
		return nil, "", false
	}
	if len(config.Branches) == 0 || len(config.Branches) > maxExits {
		return nil, "Configure one supported test per Condition branch.", true
	}
	configured := make(map[string]bool, len(config.Branches))
	const uniqueTest = "Each Condition test needs a unique connected branch and one boolean or whole-number comparison."
	for index := range config.Branches {
		branch := &config.Branches[index]
		if configured[branch.Exit] || !isDynamicExit("branch", branch.Exit) || node.Exits[branch.Exit] == "" {
			return nil, uniqueTest, true
		}
		if len(branch.Expression) != 0 {
			if len(branch.Variable) != 0 || len(branch.Literal) != 0 {
				return nil, uniqueTest, true
			}
			comparison, valid := parseComparison(branch.Expression)
			if !valid {
				return nil, "Write a synthetic variable compared to one signed 64-bit whole number.", true
			}
			branch.comparison = comparison
		} else {
			if (len(branch.Variable) != 0 && json.Unmarshal(branch.Variable, &branch.variable) != nil) ||
				(len(branch.Literal) != 0 && json.Unmarshal(branch.Literal, &branch.literal) != nil) {
				return nil, "", false
			}
			if (branch.variable == "") == (branch.literal == nil) {
				return nil, uniqueTest, true
			}
		}
		configured[branch.Exit] = true
	}
	for exit := range node.Exits {
		if isDynamicExit("branch", exit) && !configured[exit] {
			return nil, "Every connected Condition branch needs a test.", true
		}
	}
	return config.Branches, "", true
}

func chooseBranch(node Node, variables map[string]any) (string, string, bool) {
	branches, problem, supported := parseCondition(node)
	if !supported || problem != "" {
		return "", problem, supported
	}
	for _, branch := range branches {
		if branch.comparison != nil {
			value, found := variables[branch.comparison.variable].(int64)
			if !found {
				return "", "The Condition requires a whole-number synthetic variable.", true
			}
			if branch.comparison.matches(value) {
				return branch.Exit, "", true
			}
			continue
		}
		if branch.literal != nil {
			if *branch.literal {
				return branch.Exit, "", true
			}
			continue
		}
		value, found := variables[branch.variable].(bool)
		if !found {
			return "", "The Condition requires a true/false synthetic variable.", true
		}
		if value {
			return branch.Exit, "", true
		}
	}
	return "otherwise", "", true
}

func writableVariable(name string) bool {
	return identifier.MatchString(name) &&
		!strings.HasPrefix(name, "system.") && !strings.HasPrefix(name, "system_") &&
		!strings.HasPrefix(name, "schedule.") &&
		!slices.Contains([]string{"queue_ref", "callback_queue_ref", "voicemail_queue_ref",
			"schedule_ref", "callbacks_allowed_schedule_ref", "voicemail_allowed_schedule_ref", "prompt_ref", "workflow_ref"}, name)
}

func primitive(raw json.RawMessage) (any, bool) {
	value := bytes.TrimSpace(raw)
	if len(value) == 0 || len(value) > maxTextBytes*6+2 || !json.Valid(value) {
		return nil, false
	}
	switch value[0] {
	case '"':
		var text string
		err := json.Unmarshal(value, &text)
		return text, err == nil && len(text) <= maxTextBytes
	case 't':
		return true, true
	case 'f':
		return false, true
	default:
		number, err := strconv.ParseInt(string(value), 10, 64)
		return number, err == nil
	}
}
