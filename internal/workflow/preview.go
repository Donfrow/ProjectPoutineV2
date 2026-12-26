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
	"time"

	"projectpoutinev2/internal/wirejson"
	"projectpoutinev2/internal/workflow/expr"
)

const (
	maxVisits    = 128
	maxVariables = 128
	maxTextBytes = 4096
)

type PreviewInput struct {
	Graph                Graph                      `json:"graph"`
	Variables            map[string]json.RawMessage `json:"variables,omitempty"`
	ExpectedDigest       string                     `json:"expectedDigest,omitempty"`
	VoiceReceivedAt      *time.Time                 `json:"-"`
	VoiceEffects         bool                       `json:"-"`
	VoiceOutcomes        map[string]VoiceOutcome    `json:"-"`
	VoiceSecureVariables map[string]string          `json:"-"`
	CallbackFailed       bool                       `json:"-"`
	rehearsalOpen        *bool
}

type Visit struct {
	NodeID string `json:"nodeId"`
	Kind   string `json:"kind"`
	Exit   string `json:"exit,omitempty"`
}

type PreviewResult struct {
	Status             string                     `json:"status"`
	NodeID             string                     `json:"nodeId,omitempty"`
	Revision           string                     `json:"revision,omitempty"`
	Digest             string                     `json:"digest,omitempty"`
	Trace              []Visit                    `json:"trace,omitempty"`
	Issues             []Issue                    `json:"issues,omitempty"`
	EnqueueQueueID     string                     `json:"enqueueQueueId,omitempty"`
	VoicemailQueueID   string                     `json:"-"`
	PendingVoiceEffect *VoiceEffect               `json:"-"`
	CallbackQueueID    string                     `json:"-"`
	CallbackMenuNodeID string                     `json:"-"`
	CallbackVariables  map[string]json.RawMessage `json:"-"`
	CallbackBookedFor  *time.Time                 `json:"callbackBookedFor,omitempty"`
}

type conditionConfig struct {
	Branches []previewBranch `json:"branches"`
}

type previewBranch struct {
	Exit       string          `json:"exit"`
	Variable   json.RawMessage `json:"variable,omitempty"`
	Literal    json.RawMessage `json:"literal,omitempty"`
	Expression json.RawMessage `json:"expression,omitempty"`
	Formula    json.RawMessage `json:"formula,omitempty"`
	variable   string
	literal    *bool
	comparison *integerComparison
	formula    *expr.Expr
}

type assignment struct {
	Variable   string          `json:"variable"`
	Operation  json.RawMessage `json:"operation,omitempty"`
	Value      json.RawMessage `json:"value"`
	ResultKind json.RawMessage `json:"resultKind,omitempty"`
}

type syntheticAssignment struct {
	variable, operation string
	value               any
	resultKind          string
	formula             *expr.Expr
	parts               []textPart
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
	return preview(ctx, input, nil, false)
}

func preview(ctx context.Context, input PreviewInput, booking *CallbackBookingPreviewPolicy, liveBooking bool) PreviewResult {
	if ctx.Err() != nil {
		return PreviewResult{Status: "canceled"}
	}
	graph := input.Graph
	validate := Validate
	if liveBooking {
		validate = ValidateBookedVoiceGraph
	} else if booking != nil {
		validate = func(graph Graph) []Issue { return validateExecutionGraph(graph, true, true) }
	} else if input.VoiceEffects {
		validate = ValidateVoiceGraph
	}
	if issues := validate(graph); len(issues) != 0 {
		return PreviewResult{Status: "invalid_graph", Issues: issues}
	}
	formulas := HasFormulas(graph)
	if len(input.VoiceSecureVariables) > 0 && formulas {
		return PreviewResult{Status: "invalid_input", Issues: []Issue{{Code: "invalid_input", Message: formulaContextProblem}}}
	}
	digest, err := Digest(graph)
	if err != nil {
		return PreviewResult{Status: "invalid_graph", Issues: []Issue{{Code: "invalid_snapshot", Message: "Provide a valid JSON graph snapshot."}}}
	}
	result := PreviewResult{Digest: digest, Revision: graph.Revision}
	usedOutcomes := 0
	finish := func(status string) PreviewResult {
		if input.VoiceEffects && usedOutcomes != len(input.VoiceOutcomes) &&
			(status == VoiceEffectPending || status == EnqueuePlanned || status == VoicemailPlanned || status == CallbackPlanned ||
				status == CallbackBookingPreviewed || status == "completed") {
			result.Issues = append(result.Issues, Issue{Code: "unexpected_voice_outcome",
				Message: "A voice outcome does not belong to the current path."})
			result.PendingVoiceEffect, result.EnqueueQueueID = nil, ""
			result.VoicemailQueueID = ""
			result.CallbackQueueID, result.CallbackMenuNodeID, result.CallbackVariables = "", "", nil
			result.CallbackBookedFor = nil
			status = "invalid_input"
		}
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
	if formulas {
		var valid bool
		variables, valid = FormulaSamples(nil, input.Variables)
		if !valid {
			result.Issues = []Issue{{Code: "invalid_input", Message: "Use synthetic variables with ordinary names and text, true/false or whole-number values."}}
			return finish("invalid_input")
		}
	} else {
		for name, raw := range input.Variables {
			if _, isSecure := input.VoiceSecureVariables[name]; isSecure {
				continue
			}
			value, valid := primitive(raw)
			if !writableVariable(name) || !valid {
				result.Issues = []Issue{{Code: "invalid_input", Message: "Use synthetic variables with ordinary names and text, true/false or whole-number values."}}
				return finish("invalid_input")
			}
			variables[name] = value
		}
	}
	for name, kind := range input.VoiceSecureVariables {
		if !writableVariable(name) || !identifier.MatchString(kind) {
			result.Issues = []Issue{{Code: "invalid_input", Message: "Provide only valid secure variable names and kinds."}}
			return finish("invalid_input")
		}
		variables[name] = nil
	}
	if len(variables) > maxVariables {
		result.Issues = []Issue{{Code: "variable_limit", Message: "Preview accepts up to 128 variables."}}
		return finish("invalid_input")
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
		if input.VoiceEffects && node.Kind == VoiceCallback {
			if booking != nil && !input.CallbackFailed {
				config, _ := parseCallbackBooking(node)
				value, available := variables[config.CallAtVariable].(string)
				_, secure := input.VoiceSecureVariables[config.CallAtVariable]
				if available && !secure {
					if when, valid := resolveCallbackBookingTime(value, *booking); valid {
						visit.Exit = "confirmed"
						result.Trace = append(result.Trace, visit)
						result.CallbackBookedFor = &when
						if liveBooking {
							result.CallbackQueueID = config.QueueID
							result.CallbackMenuNodeID, _ = callbackConfirmation(graph.Nodes, node.ID)
							result.CallbackVariables = snapshotCallbackVariables(variables, input.VoiceSecureVariables)
							return finish(CallbackPlanned)
						}
						return finish(CallbackBookingPreviewed)
					}
				}
			}
			if input.CallbackFailed || booking != nil {
				visit.Exit = "failure"
				result.Trace = append(result.Trace, visit)
				current = node.Exits[visit.Exit]
				continue
			}
			visit.Exit = "confirmed"
			result.Trace = append(result.Trace, visit)
			result.CallbackQueueID, _ = parseFixedQueue(node)
			result.CallbackMenuNodeID, _ = callbackConfirmation(graph.Nodes, node.ID)
			result.CallbackVariables = snapshotCallbackVariables(variables, input.VoiceSecureVariables)
			return finish(CallbackPlanned)
		}
		if input.VoiceEffects && isVoiceEffect(node.Kind) {
			effect, _ := parseVoiceEffect(node)
			outcome, exists := input.VoiceOutcomes[node.ID]
			if !exists {
				if target := nodes[node.Exits["digit:1"]]; node.Kind == VoiceMenu && target.Kind == VoiceCallback {
					if booking != nil {
						config, _ := parseCallbackBooking(target)
						effect.CallbackQueueID = config.QueueID
					} else {
						effect.CallbackQueueID, _ = parseFixedQueue(target)
					}
				}
				result.PendingVoiceEffect = &effect
				result.Trace = append(result.Trace, visit)
				return finish(VoiceEffectPending)
			}
			if effect.Kind == VoiceVoicemail && outcome == VoiceRecorded {
				usedOutcomes++
				visit.Exit = string(outcome)
				result.Trace = append(result.Trace, visit)
				result.VoicemailQueueID = effect.QueueID
				return finish(VoicemailPlanned)
			}
			exit := effect.exit(outcome)
			if input.rehearsalOpen != nil && effect.Kind == VoiceAudio {
				exit = ""
				if outcome == VoiceReviewed {
					exit = "next"
				}
			}
			if exit == "" {
				result.Issues = append(result.Issues, Issue{Code: "invalid_voice_outcome", NodeID: node.ID,
					Message: "The native outcome does not apply to this voice node."})
				return finish("invalid_input")
			}
			usedOutcomes++
			visit.Exit = string(outcome)
			result.Trace = append(result.Trace, visit)
			current = node.Exits[exit]
			if current == "" {
				return finish("evaluation_error")
			}
			continue
		}
		var exit, problem string
		var supported bool
		if node.Kind == "enqueue" && standardVoice(graph) {
			result.EnqueueQueueID, problem = parseEnqueue(node)
			if problem == "" {
				result.Trace = append(result.Trace, visit)
				return finish(EnqueuePlanned)
			}
			supported = true
		} else if node.Kind == "schedule" && input.rehearsalOpen != nil {
			supported = true
			exit = "closed"
			if *input.rehearsalOpen {
				exit = "open"
			}
			if node.Exits[exit] == "" {
				exit = "otherwise"
			}
		} else {
			exit, problem, supported = step(node, variables, input.VoiceReceivedAt)
		}
		if !supported {
			result.Trace = append(result.Trace, visit)
			return finish("runtime_required")
		}
		if problem != "" {
			if len(result.Issues) < maxIssues {
				result.Issues = append(result.Issues, Issue{Code: "evaluation_error", NodeID: node.ID, Field: "config", Message: problem})
			}
			// Preserve legacy recovery. A failed digital computation needs
			// an explicit error path or the run must stop at this step.
			exit = "error"
			if node.Kind == "schedule" && node.Exits["evaluationError"] != "" {
				exit = "evaluationError"
			} else if node.Exits[exit] == "" && !formulaNode(node) {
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

func step(node Node, variables map[string]any, voiceReceivedAt *time.Time) (exit, problem string, supported bool) {
	switch node.Kind {
	case "start":
		return "next", "", true
	case "disconnect":
		return "", "", true
	case "condition":
		return chooseBranch(node, variables)
	case "schedule":
		return chooseScheduleExit(node, variables, voiceReceivedAt)
	case "setVariable":
		assignment, problem, supported := parseAssignment(node)
		if !supported || problem != "" {
			return "", problem, supported
		}
		_, exists := variables[assignment.variable]
		if !exists && len(variables) >= maxVariables {
			return "", "The synthetic variable limit was reached.", true
		}
		value, problem := assignment.apply(variables)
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
	if len(config.Operation) > 0 {
		if json.Unmarshal(config.Operation, &parsed.operation) != nil || parsed.operation == "" {
			return syntheticAssignment{}, "Choose increment or decrement for a synthetic counter.", true
		}
	}
	if computedOperation(parsed.operation) {
		return parseComputedAssignment(config, parsed)
	}
	if len(config.ResultKind) > 0 {
		return syntheticAssignment{}, formulaProblem, true
	}
	if len(config.Operation) == 0 {
		value, valid := primitive(config.Value)
		if !valid {
			return syntheticAssignment{}, "Set Variable requires a supported literal value.", true
		}
		parsed.value = value
		return parsed, "", true
	}
	if parsed.operation != "increment" && parsed.operation != "decrement" {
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

func (assignment syntheticAssignment) apply(variables map[string]any) (any, string) {
	if assignment.operation == "" {
		return assignment.value, ""
	}
	if computedOperation(assignment.operation) {
		return assignment.compute(variables)
	}
	current, exists := variables[assignment.variable]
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
		if len(branch.Formula) != 0 {
			if len(branch.Variable) != 0 || len(branch.Literal) != 0 || len(branch.Expression) != 0 {
				return nil, formulaProblem, true
			}
			branch.formula = parseFormula(branch.Formula, "bool")
			if branch.formula == nil {
				return nil, formulaProblem, true
			}
		} else if len(branch.Expression) != 0 {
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
		if branch.formula != nil {
			match, err := branch.formula.EvalBool(formulaLookup(variables))
			if err != nil {
				return "", formulaValueProblem, true
			}
			if match {
				return branch.Exit, "", true
			}
			continue
		}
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
