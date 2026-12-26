package workflow

import (
	"encoding/json"
	"strconv"
	"strings"

	"projectpoutinev2/internal/wirejson"
	"projectpoutinev2/internal/workflow/expr"
)

// EXP-1, INV-16. Do not return parser or evaluator errors containing source
// fragments. The editor can diagnose syntax locally without logging data.
const (
	formulaContextProblem = "Use formulas only in standard digital workflows."
	formulaProblem        = "Check the formula, its input types and the requested result."
	templateProblem       = "Use ordinary variable names and complete each text placeholder."
	formulaValueProblem   = "Check the sample values and the size and type of the result."
)

func computedOperation(operation string) bool {
	return operation == "expression" || operation == "template" || operation == "concatenate"
}

// Detect even case aliases before strict DTO validation. Older planning
// drafts have their own opaque configuration (e.g. voice overflow) that
// must remain editable without becoming executable.
func formulaNode(n Node) bool {
	if len(n.Config) == 0 || n.Kind != "condition" && n.Kind != "setVariable" {
		return false
	}
	var fields map[string]json.RawMessage
	if !wirejson.Decode(n.Config, &fields) {
		return true
	}
	for key, raw := range fields {
		switch {
		case strings.EqualFold(key, "formula"), strings.EqualFold(key, "resultKind"):
			return true
		case strings.EqualFold(key, "operation"):
			var op string
			if json.Unmarshal(raw, &op) == nil && computedOperation(op) {
				return true
			}
		case n.Kind == "condition" && strings.EqualFold(key, "branches"):
			var branches []map[string]json.RawMessage
			if json.Unmarshal(raw, &branches) != nil {
				return true
			}
			for _, branch := range branches {
				for field := range branch {
					if strings.EqualFold(field, "formula") {
						return true
					}
				}
			}
		}
	}
	return false
}

// HasFormulas distinguishes digital drafts requiring EXP-1–5 checks from
// older snapshots, including ordinary whole-number comparison expressions.
func HasFormulas(g Graph) bool {
	for _, n := range g.Nodes {
		if formulaNode(n) {
			return true
		}
	}
	return false
}

func formulaName(name string) bool {
	return identifier.MatchString(name) && writableVariable(strings.ToLower(name))
}

func parseFormula(raw json.RawMessage, resultKind string) *expr.Expr {
	var source string
	if json.Unmarshal(raw, &source) != nil {
		return nil
	}
	program, err := expr.Parse(source)
	if err != nil || program.UsesClock() || !formulaFits(program, resultKind, nil) {
		return nil
	}
	for _, name := range program.Variables() {
		if !formulaName(name) {
			return nil
		}
	}
	return program
}

func formulaLookup(values map[string]any) expr.Lookup {
	return func(name string) (any, bool) {
		v, ok := values[name]
		return v, ok
	}
}

func parseComputedAssignment(config assignment, a syntheticAssignment) (syntheticAssignment, string, bool) {
	if !formulaName(a.variable) {
		return syntheticAssignment{}, formulaProblem, true
	}
	if a.operation == "expression" {
		if json.Unmarshal(config.ResultKind, &a.resultKind) != nil || (a.resultKind != "string" && a.resultKind != "bool" && a.resultKind != "int") {
			return syntheticAssignment{}, formulaProblem, true
		}
		a.formula = parseFormula(config.Value, a.resultKind)
		if a.formula == nil {
			return syntheticAssignment{}, formulaProblem, true
		}
		return a, "", true
	}
	raw, _ := primitive(config.Value)
	text, ok := raw.(string)
	if !ok || len(config.ResultKind) != 0 {
		return syntheticAssignment{}, templateProblem, true
	}
	a.resultKind = "string"
	a.parts, ok = parseTemplate(text)
	if !ok {
		return syntheticAssignment{}, templateProblem, true
	}
	return a, "", true
}

// VKD-5. Tokenize once so substitution never reinterprets user-supplied
// braces as further placeholders. Invalid or incomplete names are refused.
type textPart struct{ literal, name string }

func parseTemplate(source string) ([]textPart, bool) {
	var parts []textPart
	for source != "" {
		prefix, rest, open := strings.Cut(source, "{{")
		if strings.Contains(prefix, "}}") {
			return nil, false
		}
		if !open {
			return append(parts, textPart{literal: prefix}), true
		}
		name, tail, closed := strings.Cut(rest, "}}")
		if !closed || !formulaName(name) {
			return nil, false
		}
		parts = append(parts, textPart{prefix, name})
		source = tail
	}
	return parts, true
}

func (a syntheticAssignment) compute(variables map[string]any) (any, string) {
	if a.formula != nil {
		value, err := a.formula.Eval(formulaLookup(variables))
		if err != nil {
			return nil, formulaValueProblem
		}
		switch v := value.(type) {
		case string:
			if a.resultKind == "string" && len(v) <= maxTextBytes {
				return v, ""
			}
		case bool:
			if a.resultKind == "bool" {
				return v, ""
			}
		case int64:
			if a.resultKind == "int" {
				return v, ""
			}
		}
		return nil, formulaValueProblem
	}

	var b strings.Builder
	if a.operation == "concatenate" {
		if previous, exists := variables[a.variable]; exists {
			text, ok := previous.(string)
			if !ok || len(text) > maxTextBytes {
				return nil, formulaValueProblem
			}
			b.WriteString(text)
		}
	}
	for _, part := range a.parts {
		text := ""
		if v, exists := variables[part.name]; part.name != "" && exists {
			switch v := v.(type) {
			case string:
				text = v
			case int64:
				text = strconv.FormatInt(v, 10)
			case bool:
				text = strconv.FormatBool(v)
			default:
				return nil, formulaValueProblem
			}
		}
		if len(part.literal)+len(text) > maxTextBytes-b.Len() {
			return nil, formulaValueProblem
		}
		b.WriteString(part.literal)
		b.WriteString(text)
	}
	return b.String(), ""
}

// TryStep runs a single standard digital formula against synthetic scalars.
// The caller authorizes access and checks the declaration snapshot. No
// values are persisted and the input map is never mutated.
func TryStep(n Node, variables map[string]any) (any, bool) {
	if !formulaNode(n) || len(variables) > maxVariables {
		return nil, false
	}
	for name, v := range variables {
		if !formulaName(name) {
			return nil, false
		}
		switch v := v.(type) {
		case bool, int64:
		case string:
			if len(v) > maxTextBytes {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	if n.Kind == "condition" {
		exit, problem, ok := chooseBranch(n, variables)
		return exit == "branch:match", ok && problem == "" && (exit == "branch:match" || exit == "otherwise")
	}
	a, problem, ok := parseAssignment(n)
	if !ok || problem != "" {
		return nil, false
	}
	if _, exists := variables[a.variable]; !exists && len(variables) >= maxVariables {
		return nil, false
	}
	v, problem := a.apply(variables)
	return v, problem == ""
}
