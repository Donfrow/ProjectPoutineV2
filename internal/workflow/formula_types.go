package workflow

import (
	"sort"

	"projectpoutinev2/internal/workflow/expr"
)

// EXP-4. References read as text IDs. A missing declaration is unknown.
// The Set Variable result is narrower and may only be a plain scalar.
var formulaTypes = map[string]expr.Type{
	"int": expr.TypeWhole, "bool": expr.TypeBool, "string": expr.TypeText,
	"ani": expr.TypeText, "time_zone": expr.TypeText, "date_time": expr.TypeText,
	"queue_ref": expr.TypeText, "schedule_ref": expr.TypeText, "prompt_ref": expr.TypeText,
	"workflow_ref": expr.TypeText, "agent_ref": expr.TypeText, "authorization_profile_ref": expr.TypeText, "file_ref": expr.TypeText,
	"workflow_list": expr.TypeList, "queue_list": expr.TypeList, "prompt_list": expr.TypeList, "disposition_list": expr.TypeList,
	"attributes": expr.TypeMap,
}

func formulaFits(program *expr.Expr, resultKind string, lookup func(string) expr.Type) bool {
	t, err := program.Check(lookup)
	return err == nil && (t == expr.TypeAny || t == formulaTypes[resultKind])
}

type formulaStep struct {
	nodeID     string
	refs       []VariableReference
	programs   []*expr.Expr
	resultKind string
}

func (s formulaStep) fits(lookup func(string) expr.Type) bool {
	for _, program := range s.programs {
		if !formulaFits(program, s.resultKind, lookup) {
			return false
		}
	}
	return true
}

// Use the same operand parsers as the runner. References include every
// branch, even one unreachable because of an earlier short circuit.
func inspectFormula(n Node) (formulaStep, string) {
	s := formulaStep{nodeID: n.ID}
	seen := map[VariableReference]bool{}
	add := func(name, field, kind string) {
		ref := VariableReference{name, n.ID, field, kind}
		if !seen[ref] {
			seen[ref] = true
			s.refs = append(s.refs, ref)
		}
	}
	switch n.Kind {
	case "condition":
		s.resultKind = "bool"
		branches, problem, ok := parseCondition(n)
		if !ok || problem != "" {
			return s, formulaProblem
		}
		for _, b := range branches {
			switch {
			case b.formula != nil:
				s.programs = append(s.programs, b.formula)
			case b.comparison != nil:
				add(b.comparison.variable, "expression", "int")
			case b.variable != "":
				add(b.variable, "condition", "bool")
			}
		}
	case "setVariable":
		a, problem, ok := parseAssignment(n)
		if problem == templateProblem {
			return s, templateProblem
		}
		if !ok || problem != "" || !computedOperation(a.operation) {
			return s, formulaProblem
		}
		s.resultKind = a.resultKind
		add(a.variable, "assignment", a.resultKind)
		if a.formula != nil {
			s.programs = append(s.programs, a.formula)
		}
		for _, p := range a.parts {
			if p.name != "" {
				add(p.name, "template", "any")
			}
		}
	default:
		return s, formulaProblem
	}
	for _, p := range s.programs {
		for _, name := range p.Variables() {
			add(name, "formula", "any")
		}
	}
	for _, ref := range s.refs {
		if !formulaName(ref.Name) {
			return s, formulaProblem
		}
	}
	return s, ""
}

// allowedKinds computes the legal read types for the declaration editor.
// Check each distinct type once per operand on the already parsed programs.
// The owner still rechecks the resulting graph on a write.
func (s formulaStep) allowedKinds(kinds map[string]string) map[string][]string {
	out := map[string][]string{}
	for _, ref := range s.refs {
		if ref.Kind != "any" {
			continue
		}
		allowed := map[expr.Type]bool{}
		choices := []string{}
		for kind, t := range formulaTypes {
			if _, tested := allowed[t]; !tested {
				allowed[t] = s.fits(func(name string) expr.Type {
					if name == ref.Name {
						return t
					}
					return formulaTypes[kinds[name]]
				})
			}
			if allowed[t] {
				choices = append(choices, kind)
			}
		}
		sort.Strings(choices)
		out[ref.Name] = choices
	}
	return out
}
