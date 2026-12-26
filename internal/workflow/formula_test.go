package workflow

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

func formulaTestNode(source string) Node {
	return Node{ID: "gate", Kind: "condition", Exits: map[string]string{"branch:match": "yes", "otherwise": "no"},
		Config: json.RawMessage(fmt.Sprintf(`{"branches":[{"exit":"branch:match","formula":%q}]}`, source))}
}

func formulaTestGraph(source string, writes ...string) Graph {
	g := Graph{Revision: "test", Channel: "digital", Role: "standard", Nodes: []Node{{ID: "start", Kind: "start"}}}
	for i, config := range writes {
		id := fmt.Sprintf("set%d", i)
		g.Nodes[i].Exits = map[string]string{"next": id}
		g.Nodes = append(g.Nodes, Node{ID: id, Kind: "setVariable", Config: json.RawMessage(config)})
	}
	g.Nodes[len(writes)].Exits = map[string]string{"next": "gate"}
	g.Nodes = append(g.Nodes, formulaTestNode(source), Node{ID: "yes", Kind: "disconnect"}, Node{ID: "no", Kind: "disconnect"})
	return g
}

// EXP-1–5, VKD-5. Exercise the same graph, declaration, publication and
// execution entry points as the synthetic runner, using scalar inputs only.
func TestEXPWorkflowOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name, test string
		writes     []string
	}{
		{"short circuit", `(ready && !paused) || 1 / 0 > 0`, nil},
		{"computed whole and boolean", `high && total == 12`, []string{
			`{"variable":"total","operation":"expression","resultKind":"int","value":"(count + 2) * 3"}`,
			`{"variable":"high","operation":"expression","resultKind":"bool","value":"total > 10"}`}},
		{"append", `memo == "A2 true"`, []string{
			`{"variable":"memo","value":"A"}`,
			`{"variable":"memo","operation":"concatenate","value":"{{count}} {{ready}}"}`}},
		{"template", `message == "Q-2:"`, []string{`{"variable":"message","operation":"template","value":"Q-{{count}}:{{unknown}}"}`}},
		{"unset versus null", `!isSet(unknown) && unknown == 0 && {}["missing"] != 0 && default(null,count) == 2`, nil},
		{"exact threshold", `0.1 + 0.2 == 0.3 && number("1e-480") > 0`, nil},
		{"normalize code", `startsWith(upper(trim(code)), "QC-")`, nil},
		{"rewrite reference", `replace(substring("Étà123",2,4),"à","A") == "A123"`, nil},
		{"delimited fields", `join([split("a;b", ";")[-1], "c"], ",") == "b,c"`, nil},
		{"membership", `length([1,2,3]) == 3 && has([1,count],2)`, nil},
		{"keyed lookup", `get({"x":3}, "y", count) == 2 && keys({"b":0,"a":1})[0] == "a"`, nil},
		{"nested JSON", `json(payload)["items"][1] == count`, []string{
			`{"variable":"payload","operation":"expression","resultKind":"string","value":"toJson({\"items\":[1,count]})"}`}},
		{"local weekday", `hour(time(instant),zone) == 23 && weekday(time(instant),zone) == "Sunday"`, nil},
		{"deadline across spring clock change", `deadline == "2026-03-08T03:30:00-04:00"`, []string{
			`{"variable":"deadline","operation":"expression","resultKind":"string","value":"formatTime(time(\"2026-03-08T06:30:00Z\") + minutes(60),zone)"}`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := formulaTestGraph(tc.test, tc.writes...)
			if !HasFormulas(g) {
				t.Fatal("formula missing")
			}
			if issues := ValidateSynthetic(g); len(issues) > 0 {
				t.Fatal(issues)
			}
			if issues := CheckDeclarations(g, map[string]string{"count": "int", "ready": "bool", "paused": "bool", "instant": "date_time", "zone": "time_zone", "code": "string"}); len(issues) > 0 {
				t.Fatal(issues)
			}
			input := PreviewInput{Graph: g, Variables: map[string]json.RawMessage{
				"count": []byte("2"), "ready": []byte("true"), "paused": []byte("false"), "code": []byte(`" qc-15 "`),
				"instant": []byte(`"2026-01-05T04:30:00Z"`), "zone": []byte(`"America/Toronto"`),
			}}
			got := Preview(context.Background(), input)
			if got.Status != "completed" || got.NodeID != "yes" || len(got.Issues) > 0 {
				t.Fatalf("wrong branch: %+v", got)
			}
			input.ExpectedDigest = got.Digest
			if second := Preview(context.Background(), input); second.Digest != got.Digest || !slices.Equal(second.Trace, got.Trace) {
				t.Fatal("nondeterministic replay")
			}
		})
	}
}

func TestEXPRejectedBeforeExecution(t *testing.T) {
	for _, g := range []Graph{
		formulaTestGraph("true || now() == 0"),
		formulaTestGraph("false && `SYSTEM_default_limit` == 0"),
		formulaTestGraph("isSet(Queue_Ref)"),
		formulaTestGraph("2 + 2"),
		formulaTestGraph("unknownFunction(1)"),
		formulaTestGraph("true", `{"operation":"template","variable":"memo","value":"{{system.ani}}"}`),
		formulaTestGraph("true", `{"operation":"template","variable":"memo","value":"{{broken"}`),
		formulaTestGraph("true", `{"operation":"template","variable":"memo","value":null}`),
		formulaTestGraph("true", `{"operation":"concatenate","variable":"memo","value":"X","resultKind":"string"}`),
		formulaTestGraph("true", `{"operation":"expression","variable":"memo","value":"42"}`),
		formulaTestGraph("true", `{"operation":"expression","variable":"memo","value":"42","resultKind":"bool"}`),
		formulaTestGraph("true", `{"operation":"expression","variable":"memo","value":"42","ResultKind":"int"}`),
		formulaTestGraph("true", `{"operation":"expression","variable":"memo","value":"42","resultKind":"int","resultKind":"int"}`),
		formulaTestGraph("true", `{"operation":"expression","variable":"SYSTEM.override","value":"42","resultKind":"int"}`),
	} {
		if len(Validate(g)) == 0 || len(CheckDeclarations(g, nil)) == 0 || Preview(context.Background(), PreviewInput{Graph: g}).Status != "invalid_graph" {
			t.Fatalf("accepted invalid graph: %+v", g)
		}
	}
	for _, extra := range []string{`"literal":false`, `"variable":"ready"`, `"expression":"count < 7"`, `"formula":null`, `"fOrmula":"true"`} {
		g := formulaTestGraph("true")
		g.Nodes[1].Config = []byte(`{"branches":[{"exit":"branch:match","formula":"true",` + extra + `}]}`)
		if len(Validate(g)) == 0 || len(CheckDeclarations(g, nil)) == 0 {
			t.Fatal(extra)
		}
	}
	for _, placement := range contexts {
		if placement == "digital/standard" {
			continue
		}
		for _, g := range []Graph{formulaTestGraph("true"), formulaTestGraph("true", `{"operation":"template","variable":"memo","value":"X"}`)} {
			g.Channel, g.Role, _ = strings.Cut(placement, "/")
			if len(Validate(g)) == 0 || len(ValidateSynthetic(g)) == 0 || len(ValidateVoiceGraph(g)) == 0 || len(ValidateBookedVoiceGraph(g)) == 0 || len(ValidateCallbackAlert(g)) == 0 || len(CheckDeclarations(g, nil)) == 0 || Preview(context.Background(), PreviewInput{Graph: g}).Status != "invalid_graph" {
				t.Fatal(placement)
			}
		}
	}
}

func TestEXPDeclarationDependencies(t *testing.T) {
	g := formulaTestGraph(`trim(name) == alias && rank > limit && "ignore" != "literal"`,
		`{"operation":"template","variable":"memo","value":"{{who}} {{who}}"}`)
	kinds := map[string]string{"name": "string", "rank": "int", "limit": "int", "memo": "string"}
	refs, issues := VariableReferences(g)
	if len(issues) > 0 || len(refs) != 6 || len(CheckDeclarations(g, kinds)) != 0 {
		t.Fatalf("%v %v", refs, issues)
	}
	_, choices, issues := DeclarationChoices(g, kinds)
	allowed := choices["gate"]
	if len(issues) != 0 || !slices.Equal(allowed["limit"], []string{"int"}) || !slices.Contains(allowed["alias"], "string") || slices.Contains(allowed["alias"], "bool") || len(choices["set0"]["who"]) != 18 {
		t.Fatal(allowed)
	}
	kinds["limit"] = "string"
	if len(CheckDeclarations(g, kinds)) == 0 {
		t.Fatal("cross-operand conflict was missed")
	}
	kinds["rank"] = "string"
	if len(CheckDeclarations(g, kinds)) != 0 {
		t.Fatal("compatible text comparison was rejected")
	}
	kinds["memo"] = "int"
	if len(CheckDeclarations(g, kinds)) == 0 {
		t.Fatal("bad target type")
	}
}

func TestEXPAtomicErrorsAndTry(t *testing.T) {
	for _, cfg := range []string{
		`{"operation":"concatenate","variable":"memo","value":"{{memo}}"}`,
		`{"operation":"template","variable":"memo","value":"{{memo}}{{memo}}"}`,
		`{"operation":"expression","variable":"memo","resultKind":"string","value":"memo + memo"}`,
		`{"operation":"expression","variable":"memo","resultKind":"string","value":"get([42],0)"}`,
	} {
		g := formulaTestGraph("length(memo) == 4096", cfg)
		g.Nodes[1].Exits = map[string]string{"next": "no", "error": "gate"}
		text := strings.Repeat("x", 4096)
		got := Preview(context.Background(), PreviewInput{Graph: g, Variables: map[string]json.RawMessage{"memo": []byte(fmt.Sprintf("%q", text))}})
		if got.Status != "completed" || got.NodeID != "yes" || len(got.Issues) != 1 || strings.Contains(got.Issues[0].Message, text) {
			t.Fatalf("unsafe write: %+v", got)
		}
		if _, ok := TryStep(g.Nodes[1], map[string]any{"memo": text}); ok {
			t.Fatal("trial accepted unsafe result")
		}
	}
	input := map[string]any{"x": int64(math.MaxInt64)}
	if v, ok := TryStep(formulaTestNode("x == 9223372036854775807"), input); v != true || !ok {
		t.Fatal(v, ok)
	}
	g := formulaTestGraph("true", `{"operation":"expression","variable":"x","resultKind":"int","value":"x - 1"}`)
	if v, ok := TryStep(g.Nodes[1], input); v != int64(math.MaxInt64-1) || !ok || input["x"] != int64(math.MaxInt64) {
		t.Fatal(v, ok)
	}
}

// EXP-3, INV-16. Keep the dependency catalogue bounded even for a single
// step touching many different variables. Never expose protected samples.
func TestEXPBoundaryInputs(t *testing.T) {
	names := make([]string, maxVariables)
	for i := range names {
		names[i] = fmt.Sprintf("v%d", i)
	}
	g := formulaTestGraph("length([" + strings.Join(names, ",") + "]) == 128")
	if issues := ValidateSynthetic(g); len(issues) != 0 {
		t.Fatal(issues)
	}
	g.Nodes[1] = formulaTestNode("length([" + strings.Join(names, ",") + ",v128]) == 129")
	if issues := CheckDeclarations(g, nil); len(issues) != 1 || issues[0].Code != "variable_limit" {
		t.Fatalf("missed dependency cap: %v", issues)
	}

	g = formulaTestGraph("isSet(pin)")
	for _, in := range []PreviewInput{
		{Graph: g, VoiceSecureVariables: map[string]string{"pin": "string"}},
		{Graph: g, Variables: map[string]json.RawMessage{"System.token": []byte(`"synthetic-marker"`)}},
		{Graph: g, Variables: map[string]json.RawMessage{"pin": []byte(`{"secure":true,"kind":"string"}`)}},
	} {
		result := Preview(context.Background(), in)
		if result.Status != "invalid_input" || len(result.Trace) != 0 || strings.Contains(fmt.Sprint(result), "synthetic-marker") {
			t.Fatalf("unsafe sample: %+v", result)
		}
	}
}

func TestEXPMixedConditionOrderAndErrors(t *testing.T) {
	g := formulaTestGraph("true")
	g.Nodes[1].Config = []byte(`{"branches":[{"exit":"branch:old","expression":"count > 0"},{"exit":"branch:match","formula":"(1 / count) > 0"}]}`)
	g.Nodes[1].Exits["branch:old"] = "yes"
	g.Nodes[1].Exits["error"] = "rejected"
	g.Nodes = append(g.Nodes, Node{ID: "rejected", Kind: "disconnect"})
	if issues := ValidateSynthetic(g); len(issues) > 0 {
		t.Fatal(issues)
	}
	for _, tc := range []struct{ count, exit string }{
		{"2", "branch:old"}, {"-1", "otherwise"}, {"0", "error"},
	} {
		in := PreviewInput{Graph: g, Variables: map[string]json.RawMessage{"count": []byte(tc.count)}}
		got := Preview(context.Background(), in)
		if got.Status != "completed" || len(got.Trace) != 3 || got.Trace[1].Exit != tc.exit {
			t.Fatalf("%s: %+v", tc.count, got)
		}
	}
}

func TestEXPExplicitDecimalConversionAndTemplateSafety(t *testing.T) {
	for _, tc := range []struct {
		config   string
		expected any
	}{
		{`{"operation":"expression","variable":"count","resultKind":"int","value":"1.5"}`, nil},
		{`{"operation":"expression","variable":"count","resultKind":"int","value":"number(\"1.5\")"}`, nil},
		{`{"operation":"expression","variable":"count","resultKind":"int","value":"int(1.5)"}`, int64(1)},
		{`{"operation":"template","variable":"memo","value":"{{sample}}"}`, "{{inside}}"},
		{`{"operation":"concatenate","variable":"memo","value":"{{count}}"}`, "0"},
	} {
		g := formulaTestGraph("true", tc.config)
		got, ok := TryStep(g.Nodes[1], map[string]any{"count": int64(0), "sample": "{{inside}}", "inside": "secret"})
		if ok != (tc.expected != nil) || got != tc.expected {
			t.Fatalf("%s: got %v %t", tc.config, got, ok)
		}
	}
}

func TestEXPPlanningDraftKeepsOpaqueConfiguration(t *testing.T) {
	g := formulaTestGraph("true")
	g.Channel = "voice"
	g.Nodes[1].Exits = map[string]string{"otherwise": "yes", "branch:overflow": "no", "branch:timeout": "no"}
	g.Nodes[1].Config = []byte(`{"mode":"overflow","seconds":30}`)
	if HasFormulas(g) || len(Validate(g)) != 0 || len(CheckDeclarations(g, nil)) != 0 {
		t.Fatal("voice planning draft cannot be saved")
	}
	if len(ValidateSynthetic(g)) == 0 || len(ValidateVoiceGraph(g)) == 0 || Preview(context.Background(), PreviewInput{Graph: g}).Status != "runtime_required" {
		t.Fatal("planning-only draft became executable")
	}
	g.Nodes[1].Config = []byte(`{"mode":"overflow","seconds":30,"Branches":[{"exit":"branch:overflow","Formula":"true"}],"branches":[]}`)
	if !HasFormulas(g) || len(Validate(g)) == 0 || len(CheckDeclarations(g, nil)) == 0 {
		t.Fatal("planning marker hid a formula")
	}
}

func TestEXPUnhandledWriteHalts(t *testing.T) {
	for _, config := range []string{
		`{"operation":"expression","variable":"total","resultKind":"int","value":"10 / divisor"}`,
		`{"operation":"template","variable":"total","value":"{{text}}{{text}}"}`,
		`{"operation":"concatenate","variable":"total","value":"{{text}}{{text}}"}`,
	} {
		g := formulaTestGraph("true", config)
		in := PreviewInput{Graph: g, Variables: map[string]json.RawMessage{"divisor": []byte("0"), "text": []byte(fmt.Sprintf("%q", strings.Repeat("z", maxTextBytes)))}}
		if issues := ValidateSynthetic(g); len(issues) > 0 {
			t.Fatal(issues)
		}
		got := Preview(context.Background(), in)
		if got.Status != "evaluation_error" || got.NodeID != "set0" || len(got.Trace) != 2 || got.Trace[1].Exit != "" || len(got.Issues) != 1 {
			t.Fatalf("continued after an unhandled failure: %+v", got)
		}
	}
}

func TestEXPInferWritesAndCheckAllBranches(t *testing.T) {
	const whole = `{"operation":"expression","variable":"x","resultKind":"int","value":"2"}`
	const flag = `{"operation":"expression","variable":"x","resultKind":"bool","value":"true"}`
	const message = `{"operation":"template","variable":"x","value":"{{name}}"}`
	for _, g := range []Graph{
		formulaTestGraph("true", whole, flag),
		formulaTestGraph("x > 4", message),
		formulaTestGraph("x == true", `{"variable":"x","value":3}`),
		formulaTestGraph("trim(x) == alias", `{"operation":"increment","variable":"x","value":"2"}`),
		formulaTestGraph("true", flag, `{"variable":"x","value":"value"}`),
		formulaTestGraph("true", `{"operation":"expression","variable":"z","resultKind":"int","value":"x + 1"}`, message),
	} {
		kinds := map[string]string{"other": "int"}
		if len(CheckDeclarations(g, kinds)) == 0 || len(ValidateSynthetic(g)) == 0 || len(kinds) != 1 {
			t.Fatalf("inconsistent writes accepted or declarations mutated: %+v, %v", g, kinds)
		}
	}
	g := formulaTestGraph("x > limit", whole, `{"variable":"x","value":5}`)
	if issues := CheckDeclarations(g, nil); len(issues) != 0 {
		t.Fatal("unknown input should stay dynamic", issues)
	}
	if len(CheckDeclarations(g, map[string]string{"limit": "string"})) == 0 {
		t.Fatal("conflict with inferred type")
	}
}
