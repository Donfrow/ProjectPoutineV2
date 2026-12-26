package workflow

import (
	"encoding/json"
	"strings"

	"projectpoutinev2/internal/workflow/expr"
)

// VKD-1, VKD-4. Only name operands actually interpreted by the engine
// participate. Display text, comments and literal values are not references.
type VariableReference struct{ Name, Step, Field, Kind string }

func KindCompatible(declared, required string) bool {
	return declared == required || required == "date_time" && declared == "string" || required == "any" && formulaTypes[declared] != expr.TypeAny
}

func ScalarKind(raw json.RawMessage) string {
	v, ok := primitive(raw)
	if !ok {
		return ""
	}
	switch v.(type) {
	case string:
		return "string"
	case int64:
		return "int"
	case bool:
		return "bool"
	}
	return ""
}

func VariableReferences(g Graph) ([]VariableReference, []Issue) {
	return variableReferences(g, nil, nil)
}

// DeclarationChoices uses the same parsed programs and inferred assignment
// types for the editor and the write guard. Only compute choices when asked.
func DeclarationChoices(g Graph, kinds map[string]string) ([]VariableReference, map[string]map[string][]string, []Issue) {
	choices := map[string]map[string][]string{}
	refs, issues := variableReferences(g, kinds, choices)
	return refs, choices, issues
}

func variableReferences(g Graph, kinds map[string]string, choices map[string]map[string][]string) ([]VariableReference, []Issue) {
	var refs []VariableReference
	var issues []Issue
	var formulas []formulaStep
	formulaReferences := 0
	for _, n := range g.Nodes {
		if len(n.Config) == 0 {
			continue
		}
		if formulaNode(n) {
			if g.Channel != "digital" || g.Role != "standard" {
				return nil, []Issue{{Code: "formula_context", NodeID: n.ID, Field: "config", Message: formulaContextProblem}}
			}
			step, problem := inspectFormula(n)
			if problem != "" {
				return nil, []Issue{{Code: "formula_type", NodeID: n.ID, Field: "config", Message: problem}}
			}
			// Bound the step-by-step dependency inventory as well as the
			// runtime map, even if many steps refer to the same names.
			formulaReferences += len(step.refs)
			if formulaReferences > maxVariables {
				return nil, []Issue{{Code: "variable_limit", NodeID: n.ID, Field: "config", Message: "Use up to 128 variable references across formula steps."}}
			}
			formulas = append(formulas, step)
			refs = append(refs, step.refs...)
			continue
		}
		issue := func() {
			if len(issues) < maxIssues {
				issues = append(issues, Issue{Code: "variable_reference", NodeID: n.ID, Field: "config", Message: "Check the step's variable name, operation and type."})
			}
		}
		add := func(name, field, kind string) {
			if name == "" {
				return
			}
			if g.Role == "callbackAlert" && n.Kind == "condition" && alertFact(name) {
				return
			}
			if !writableVariable(name) || strings.HasPrefix(strings.ToLower(name), "system_default_") || kind == "" {
				issue()
				return
			}
			refs = append(refs, VariableReference{name, n.ID, field, kind})
		}
		switch n.Kind {
		case "condition":
			var c conditionConfig
			if json.Unmarshal(n.Config, &c) != nil {
				issue()
				continue
			}
			for _, b := range c.Branches {
				if len(b.Expression) > 0 {
					var expr string
					if json.Unmarshal(b.Expression, &expr) != nil {
						issue()
						continue
					}
					parts := comparisonSyntax.FindStringSubmatch(expr)
					if parts == nil {
						issue()
						continue
					}
					add(parts[1], "expression", "int")
				}
				if len(b.Variable) > 0 {
					var variable string
					if json.Unmarshal(b.Variable, &variable) != nil {
						issue()
						continue
					}
					add(variable, "condition", "bool")
				}
			}
		case "setVariable":
			var a assignment
			if json.Unmarshal(n.Config, &a) != nil {
				issue()
				continue
			}
			kind := ScalarKind(a.Value)
			if len(a.Operation) > 0 {
				if _, problem, ok := parseAssignment(n); !ok || problem != "" {
					issue()
					continue
				}
				kind = "int"
			}
			add(a.Variable, "assignment", kind)
		case "schedule", VoiceCallback:
			var c struct {
				CheckAt string `json:"checkAtVariable"`
				CallAt  string `json:"callAtVariable"`
			}
			if json.Unmarshal(n.Config, &c) != nil {
				issue()
				continue
			}
			if n.Kind == "schedule" {
				add(c.CheckAt, "checkAtVariable", "date_time")
			} else {
				add(c.CallAt, "callAtVariable", "date_time")
			}
		}
	}
	// EXP-4. A write specifies the type of an otherwise undeclared variable
	// throughout this graph, including earlier reads and alternative paths.
	// Preserve the caller's registry and leave input-only names dynamic.
	if len(formulas) > 0 {
		effective := make(map[string]string, len(kinds))
		for name, kind := range kinds {
			effective[name] = kind
		}
		for _, r := range refs {
			if _, declared := effective[r.Name]; r.Field == "assignment" && !declared {
				effective[r.Name] = r.Kind
			}
		}
		kinds = effective
		for _, s := range formulas {
			if choices != nil {
				choices[s.nodeID] = s.allowedKinds(kinds)
			}
			if !s.fits(func(name string) expr.Type { return formulaTypes[kinds[name]] }) && len(issues) < maxIssues {
				issues = append(issues, Issue{Code: "formula_type", NodeID: s.nodeID, Field: "config", Message: formulaProblem})
			}
		}
	}
	for _, r := range refs {
		if kind, ok := kinds[r.Name]; ok && !KindCompatible(kind, r.Kind) && len(issues) < maxIssues {
			if len(formulas) > 0 {
				issues = append(issues, Issue{Code: "formula_type", NodeID: r.Step, Field: r.Field, Message: formulaProblem})
				continue
			}
			issues = append(issues, Issue{Code: "variable_type", NodeID: r.Step, Field: r.Field, Message: "Variable " + r.Name + " needs type " + r.Kind + " at this step."})
		}
	}
	return refs, issues
}

func CheckDeclarations(g Graph, kinds map[string]string) []Issue {
	_, issues := variableReferences(g, kinds, nil)
	return issues
}
