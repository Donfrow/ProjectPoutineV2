package main

import (
	"encoding/json"

	"projectpoutinev2/internal/wirejson"
	"projectpoutinev2/internal/workflow"
)

type expressionResult struct {
	// JSON text keeps all signed 64-bit values exact in the browser.
	Result      string `json:"result,omitempty"`
	TypeProblem string `json:"typeProblem,omitempty"`
}

func (cfg Config) declarations() map[string]string {
	kinds := make(map[string]string, len(cfg.Variables))
	for _, v := range cfg.Variables {
		kinds[v.Name] = v.Kind
	}
	return kinds
}

// VAR-4. Build a single step through the same parser, type checker and
// evaluator as a saved graph. Never include defaults, source or sample data
// in diagnostics. Only a successful trial returns its computed value.
func (cfg Config) previewExpression(raw json.RawMessage) expressionResult {
	var req struct {
		Operation  string                     `json:"operation"`
		Value      *string                    `json:"value"`
		Variable   string                     `json:"variable"`
		ResultKind string                     `json:"resultKind"`
		Variables  map[string]json.RawMessage `json:"variables"`
	}
	invalid := expressionResult{TypeProblem: "invalid"}
	if len(raw) > 128<<10 || !wirejson.Decode(raw, &req) || req.Value == nil {
		return invalid
	}
	n := workflow.Node{ID: "sample", Kind: "setVariable", Exits: map[string]string{"next": "done"}}
	switch req.Operation {
	case "condition":
		if req.Variable != "" || req.ResultKind != "" {
			return invalid
		}
		n.Kind = "condition"
		n.Exits = map[string]string{"branch:match": "yes", "otherwise": "no"}
		n.Config, _ = json.Marshal(map[string]any{"branches": []map[string]string{{"exit": "branch:match", "formula": *req.Value}}})
	case "expression", "template", "concatenate":
		config := map[string]string{"variable": req.Variable, "operation": req.Operation, "value": *req.Value}
		if req.Operation == "expression" {
			config["resultKind"] = req.ResultKind
		} else if req.ResultKind != "" {
			return invalid
		}
		n.Config, _ = json.Marshal(config)
	default:
		return invalid
	}
	g := workflow.Graph{Channel: "digital", Role: "standard", Nodes: []workflow.Node{n}}
	kinds := cfg.declarations()
	if issues := workflow.CheckDeclarations(g, kinds); len(issues) != 0 {
		return expressionResult{TypeProblem: "type"}
	}
	samples, ok := workflow.FormulaSamples(kinds, req.Variables)
	if !ok {
		return expressionResult{TypeProblem: "input"}
	}
	value, ok := workflow.TryStep(n, samples)
	if !ok {
		return expressionResult{TypeProblem: "evaluation"}
	}
	result, err := json.Marshal(value)
	if err != nil {
		return invalid
	}
	return expressionResult{Result: string(result)}
}
