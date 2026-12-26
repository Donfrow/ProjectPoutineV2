package workflow

import (
	"encoding/json"
	"strings"
)

// VKD-1, VKD-4. Only name operands actually interpreted by the engine
// participate. Display text, comments and literal values are not references.
type VariableReference struct{ Name, Step, Field, Kind string }

func KindCompatible(declared, required string) bool {
	return declared == required || required == "date_time" && declared == "string"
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
	var refs []VariableReference
	var issues []Issue
	for _, n := range g.Nodes {
		if len(n.Config) == 0 {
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
	return refs, issues
}

func CheckDeclarations(g Graph, kinds map[string]string) []Issue {
	refs, issues := VariableReferences(g)
	for _, r := range refs {
		if kind, ok := kinds[r.Name]; ok && !KindCompatible(kind, r.Kind) && len(issues) < maxIssues {
			issues = append(issues, Issue{Code: "variable_type", NodeID: r.Step, Field: r.Field, Message: "Variable " + r.Name + " needs type " + r.Kind + " at this step."})
		}
	}
	return issues
}
