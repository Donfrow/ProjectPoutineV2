package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"projectpoutinev2/internal/wirejson"
	"projectpoutinev2/internal/workflow"
)

type VariableUse struct {
	WorkflowID, Name, Step, Field, Kind string
	Revision                            int64
	Active, Head                        bool
	AllowedKinds                        []string `json:"AllowedKinds,omitempty"`
}

func compatibleVariable(kind string, use VariableUse) bool {
	if use.Kind == "any" {
		return slices.Contains(use.AllowedKinds, kind)
	}
	return workflow.KindCompatible(kind, use.Kind)
}

var errVariableWorkflow = errors.New("Workflow references could not be verified. Check the saved steps and retry.")

// Verify the exact saved bytes. A missing revision, mismatched digest or
// unrecognized operand must never be interpreted as an unused declaration.
func savedGraphs(ctx context.Context, tx *sql.Tx, id any, visit func(VariableUse, workflow.Graph) error) error {
	rows, err := tx.QueryContext(ctx, "SELECT * FROM v2_workflow.variable_graphs_v1($1)", id)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var use VariableUse
		var digest string
		var raw []byte
		if err := rows.Scan(&use.WorkflowID, &use.Name, &use.Revision, &use.Active, &use.Head, &digest, &raw); err != nil {
			return err
		}
		sum := sha256.Sum256(raw)
		var g workflow.Graph
		count++
		if count > 200 || hex.EncodeToString(sum[:]) != digest || json.Unmarshal(raw, &g) != nil || g.Revision != "r"+strconv.FormatInt(use.Revision, 10) {
			return errVariableWorkflow
		}
		if err := visit(use, g); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if id != nil && count != 1 {
		return errVariableWorkflow
	}
	return nil
}

func variableUses(ctx context.Context, tx *sql.Tx, kinds map[string]string) (map[string][]VariableUse, error) {
	// The transaction is already tenant-scoped and fenced by service.ServeHTTP.
	result := map[string][]VariableUse{}
	err := savedGraphs(ctx, tx, nil, func(use VariableUse, g workflow.Graph) error {
		return collectUses(result, use, g, kinds)
	})
	return result, err
}

// REF-1, VKD-1. Re-evaluate both sides of a comparison, including a
// declaration made after a workflow first read an untyped variable.
func collectUses(result map[string][]VariableUse, use VariableUse, g workflow.Graph, kinds map[string]string) error {
	refs, choices, issues := workflow.DeclarationChoices(g, kinds)
	if len(issues) > 0 {
		if issues[0].Code == "formula_type" || issues[0].Code == "variable_type" {
			return fmt.Errorf("%w in %s at step %s. Update that workflow before saving.", errVariableUsage, use.Name, issues[0].NodeID)
		}
		return errVariableWorkflow
	}
	for _, ref := range refs {
		link := use
		link.Step, link.Field, link.Kind = ref.Step, ref.Field, ref.Kind
		if ref.Kind == "any" {
			link.AllowedKinds = choices[ref.Step][ref.Name]
		}
		result[ref.Name] = append(result[ref.Name], link)
	}
	return nil
}

func previewVariables(ctx context.Context, tx *sql.Tx, cfg Config, value json.RawMessage) (any, error) {
	var req struct {
		WorkflowID string                     `json:"WorkflowID"`
		Variables  map[string]json.RawMessage `json:"Variables"`
	}
	if !wirejson.Decode(value, &req) || len(req.WorkflowID) != 36 || len(req.Variables) > 128 {
		return nil, errors.New("Select a saved workflow and supply up to 128 ordinary inputs.")
	}
	var g workflow.Graph
	if err := savedGraphs(ctx, tx, req.WorkflowID, func(_ VariableUse, current workflow.Graph) error { g = current; return nil }); err != nil {
		return nil, errVariableWorkflow
	}
	return previewSaved(ctx, g, cfg, req.Variables)
}

func previewSaved(ctx context.Context, g workflow.Graph, cfg Config, inputs map[string]json.RawMessage) (workflow.PreviewResult, error) {
	if inputs == nil {
		inputs = map[string]json.RawMessage{}
	}
	refs, issues := workflow.VariableReferences(g)
	if len(issues) > 0 {
		return workflow.PreviewResult{}, errVariableWorkflow
	}
	used := map[string]bool{}
	for _, ref := range refs {
		used[ref.Name] = true
	}
	kinds := cfg.declarations()
	formulas := workflow.HasFormulas(g)
	for _, v := range cfg.Variables {
		if !used[v.Name] {
			continue
		}
		raw, provided := inputs[v.Name]
		if !provided && len(v.Default) > 0 {
			raw = v.Default
			inputs[v.Name] = raw
		}
		if len(raw) > 0 && !formulas {
			valid := workflow.ScalarKind(raw) == v.Kind
			if v.Kind == "date_time" {
				var text string
				json.Unmarshal(raw, &text)
				_, err := time.Parse(time.RFC3339Nano, text)
				valid = err == nil
			}
			if !valid {
				return workflow.PreviewResult{}, errors.New("Check the input type for " + v.Name + ".")
			}
		}
	}
	if formulas {
		if _, ok := workflow.FormulaSamples(kinds, inputs); !ok {
			return workflow.PreviewResult{}, errors.New("Check the sample values and the size and type of the result.")
		}
	}
	for name := range inputs {
		if !used[name] {
			return workflow.PreviewResult{}, errors.New("Enter inputs used by this saved workflow only.")
		}
	}
	if issues := workflow.CheckDeclarations(g, kinds); len(issues) > 0 {
		return workflow.PreviewResult{Status: "invalid_graph", Issues: issues}, nil
	}
	in := workflow.PreviewInput{Graph: g, Variables: inputs}
	for _, node := range g.Nodes {
		if node.Kind == workflow.VoiceCallback && len(workflow.ValidateBookedVoiceGraph(g)) == 0 {
			loc, err := time.LoadLocation(cfg.businessZone())
			if err != nil {
				return workflow.PreviewResult{}, errors.New("Check the business time zone.")
			}
			return workflow.PreviewCallbackBooking(ctx, in, workflow.CallbackBookingPreviewPolicy{Now: time.Now().UTC(), BusinessZone: loc}), nil
		}
	}
	return workflow.Preview(ctx, in), nil
}
