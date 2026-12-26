package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"projectpoutinev2/internal/workflow"
)

// The bilingual browser test checks that each recipe sends these requests.
// Run the same requests through the service, including the default samples.
func TestRuleRecipes(t *testing.T) {
	raw, err := os.ReadFile("testdata/rule_recipes.json")
	if err != nil {
		t.Fatal(err)
	}
	var recipes []struct{ Request, Result json.RawMessage }
	if err := json.Unmarshal(raw, &recipes); err != nil || len(recipes) != 16 {
		t.Fatalf("recipe fixture: %v, %d entries", err, len(recipes))
	}
	cfg := Config{Variables: []Variable{
		{Name: "code", Kind: "string"}, {Name: "attempts", Kind: "int"},
		{Name: "arrival", Kind: "date_time"}, {Name: "deadline", Kind: "date_time"},
	}}
	for i, recipe := range recipes {
		if got := cfg.previewExpression(recipe.Request); got.Result != string(recipe.Result) || got.TypeProblem != "" {
			t.Errorf("recipe %d: got %+v, want %s", i+1, got, recipe.Result)
		}
	}
}

// VAR-4, EXP-1/4. The owner models the exact operation without reading
// defaults or replacing the stored draft.
func TestExpressionPreview(t *testing.T) {
	cfg := Config{Variables: []Variable{{Name: "price", Kind: "int", Default: json.RawMessage("99")}, {Name: "ok", Kind: "bool"}, {Name: "due", Kind: "date_time"}}}
	for _, tc := range []struct{ body, result, problem string }{
		{`{"operation":"condition","value":"isSet(price)"}`, "false", ""},
		{`{"operation":"condition","value":"price > 4 && ok","variables":{"price":5,"ok":true}}`, "true", ""},
		{`{"operation":"condition","value":"price == ok"}`, "", "type"},
		{`{"operation":"condition","value":"price == 0","variables":{"price":false}}`, "", "input"},
		{`{"operation":"condition","value":"ok || isSet(due)","variables":{"due":"2026-12-12T10:00:00"}}`, "", "input"},
		{`{"operation":"condition","value":"time(due) > 0","variables":{"due":"2026-12-12T10:00:00-05:00"}}`, "true", ""},
		{`{"operation":"condition","value":"time(due) > 0","variables":{"due":"2026-12-12T10:00:00+24:00"}}`, "", "input"},
		{`{"operation":"condition","value":"isSet(due)","variables":{"due":"2026-12-12T10:00:00-00:60"}}`, "", "input"},
		{`{"operation":"expression","variable":"price","resultKind":"int","value":"price + 1","variables":{"price":9223372036854775806}}`, "9223372036854775807", ""},
		{`{"operation":"expression","variable":"price","resultKind":"bool","value":"ok"}`, "", "type"},
		{`{"operation":"expression","variable":"ok","resultKind":"bool","value":"ok || false","variables":{"ok":true}}`, "true", ""},
		{`{"operation":"concatenate","variable":"memo","value":"-{{price}}","variables":{"memo":"case","price":12}}`, "\"case-12\"", ""},
		{`{"operation":"template","variable":"memo","value":"{{ok}}","variables":{"ok":false}}`, "\"false\"", ""},
		{`{"operation":"expression","variable":"count","resultKind":"int","value":"5 % price","variables":{"price":0}}`, "", "evaluation"},
		{`{"operation":"condition","value":"true","variables":{"System.default":1}}`, "", "input"},
	} {
		got := cfg.previewExpression([]byte(tc.body))
		if got.Result != tc.result || got.TypeProblem != tc.problem {
			t.Errorf("%s: got %+v", tc.body, got)
		}
	}
	for _, body := range []string{
		`{"operation":"condition","value":"true || now() > 0"}`,
		`{"operation":"condition","value":"secret +","variables":{"secret":"private"}}`,
		`{"operation":"condition","value":"system.amount == 9"}`,
		`{"operation":"condition","value":"true","resultKind":"bool"}`,
		`{"operation":"condition","Value":"true"}`,
		`{"operation":"condition","value":"true","value":"false"}`,
		`{"operation":"expression","variable":"price","value":"2"}`,
		`{"operation":"template","variable":"system_default_key","value":"secret"}`,
		`{"operation":"template","variable":"memo","value":null}`,
		`{"operation":"condition","value":"true","tenant":"other"}`,
	} {
		got := cfg.previewExpression([]byte(body))
		if got.Result != "" || got.TypeProblem == "" || strings.Contains(got.TypeProblem, "secret") {
			t.Error("accepted or echoed invalid trial", got)
		}
	}
}

// REF-1/4. A second input can constrain a previously unknown operand.
// Check exact candidate kinds in the same snapshot shown to the editor.
func TestExpressionDeclarationChanges(t *testing.T) {
	g := workflow.Graph{Channel: "digital", Role: "standard", Nodes: []workflow.Node{
		{ID: "match", Kind: "condition", Exits: map[string]string{"branch:match": "yes", "otherwise": "no"},
			Config: json.RawMessage(`{"branches":[{"exit":"branch:match","formula":"left == right && isSet(other)"}]}`)},
	}}
	cfg := Config{Variables: []Variable{{ID: "a", Name: "left", Kind: "int"}, {ID: "b", Name: "other", Kind: "int"}}}
	uses := map[string][]VariableUse{}
	if err := collectUses(uses, VariableUse{Name: "Billing", Active: true}, g, cfg.declarations()); err != nil {
		t.Fatal(err)
	}
	if err := cfg.changeVariable([]byte(`{"Action":"create","Variable":{"Name":"right","Kind":"bool"}}`), uses); err == nil {
		t.Error("created incompatible declaration")
	}
	if err := cfg.changeVariable([]byte(`{"Action":"update","Variable":{"ID":"b","Name":"other","Kind":"bool"}}`), uses); err != nil {
		t.Errorf("safe type change: %v", err)
	}
	if err := cfg.changeVariable([]byte(`{"Action":"delete","ID":"b"}`), uses); err == nil {
		t.Error("deleted formula input")
	}
	if err := cfg.changeVariable([]byte(`{"Action":"delete","ID":"b"}`), nil); err != nil {
		t.Error(err)
	}
}
