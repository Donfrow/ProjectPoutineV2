package expr

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

// EXP-2 shares the vectors with cmd/tenantportal/expression-parser.test.cjs.
func TestSyntaxVectors(t *testing.T) {
	raw, err := os.ReadFile("testdata/syntax_vectors.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors []struct {
		Src   string   `json:"src"`
		OK    bool     `json:"ok"`
		Vars  []string `json:"vars"`
		Clock *bool    `json:"clock"`
	}
	if err := json.Unmarshal(raw, &vectors); err != nil {
		t.Fatal(err)
	}
	if len(vectors) < 40 {
		t.Fatalf("only %d vectors - did the file change shape?", len(vectors))
	}
	for _, v := range vectors {
		e, err := Parse(v.Src)
		if (err == nil) != v.OK {
			t.Errorf("%q: valid=%v, want %v (%v)", v.Src, err == nil, v.OK, err)
			continue
		}
		if v.OK {
			if v.Clock != nil && e.UsesClock() != *v.Clock {
				t.Errorf("clock detection disagrees for %q", v.Src)
			}
			got := e.Variables()
			if got == nil {
				got = []string{}
			}
			if !reflect.DeepEqual(got, v.Vars) {
				t.Errorf("%q: variables %v, want %v", v.Src, got, v.Vars)
			}
		}
	}
}

func vars(m map[string]any) Lookup {
	return func(name string) (any, bool) { v, ok := m[name]; return v, ok }
}

func mustEval(t *testing.T, src string, m map[string]any) (any, error) {
	t.Helper()
	e, err := Parse(src)
	if err != nil {
		t.Fatalf("%q: %v", src, err)
	}
	return e.Eval(vars(m))
}

func TestEvaluation(t *testing.T) {
	attrs := map[string]any{"Tier": int64(2), "Spanish": int64(50), "VIP": true, "Rating": mustDecimal("2.5"), "Sales VIP": true}
	base := map[string]any{
		"count": int64(5), "name": "Ada Lovelace", "flag": true, "attrs": attrs, "names": []any{"spanish", "tier1", "vip"},
		"csv": "a,b,,c", "payload": `{"user":{"id":7,"tags":["x","y"]},"ok":true,"ratio":0.5}`,
	}
	cases := []struct {
		src  string
		want any
	}{
		// --- the original language, unchanged ---
		{`count >= 3`, true}, {`count == 5`, true}, {`count != 5`, false}, {`count < 5`, false},
		{`name == "Ada Lovelace"`, true}, {`flag == true`, true}, {`flag != false`, true},
		{`unsetcounter == 0`, true},  // an unset variable reads as 0 against a number,
		{`unsetcounter >= 3`, false}, // so a counter works before anything has set it,
		{`unsettext == ""`, true},    // as empty text against text,
		{`unsetflag == false`, true}, // and as false against true/false.
		{`unsetcounter != 0`, false},
		// --- logic and precedence ---
		{`count > 1 && flag`, true}, {`count > 9 || flag`, true}, {`!flag`, false}, {`!(count > 9)`, true},
		{`1 + 2 * 3 == 7`, true}, {`(1 + 2) * 3 == 9`, true}, {`10 / 3 == 3`, true}, {`10 % 3 == 1`, true}, {`-count == -5`, true},
		{`7 / 2.0 == 3.5`, true}, {`1.5 + 1.5 == 3`, true}, {`2 < 2.5`, true},
		{`count + 1 == 6 && count - 1 == 4`, true}, {`unsetcounter + 1 == 1`, true},
		// --- key/value lists: missing is null, which equals only null ---
		{`attrs["Tier"] == 2`, true}, {`attrs["Tier"] >= 2`, true}, {`attrs["VIP"] == true`, true}, {`attrs["Rating"] > 2`, true},
		{`attrs["Sales VIP"]`, true},
		{`attrs["Nope"] == 0`, false}, {`attrs["Nope"] == null`, true}, {`attrs["Nope"] != 0`, true}, {`attrs["Nope"] > 0`, false}, {`attrs["Nope"] < 0`, false},
		{`has(attrs, "Spanish")`, true}, {`has(attrs, "Nope")`, false}, {`has(attrs, "spanish")`, false}, // keys are case sensitive
		{`contains(attrs, "Tier")`, true}, {`length(attrs)`, int64(5)},
		{`keys(attrs)[0]`, "Rating"}, {`get(attrs, "Spanish", 0)`, int64(50)}, {`get(attrs, "Nope", 0)`, int64(0)},
		{`attrs["Nope"]["deeper"] == null`, true}, {`isSet(attrs["Tier"])`, true}, {`isSet(attrs["Nope"])`, false},
		{`isSet(unsetcounter)`, false}, {`default(attrs["Nope"], 7)`, int64(7)}, {`default(attrs["Tier"], 7)`, int64(2)},
		{`{"a": 1, "b": count}["b"]`, int64(5)},
		// --- lists ---
		{`names[0]`, "spanish"}, {`names[-1]`, "vip"}, {`names[9] == null`, true}, {`get(names, 1)`, "tier1"}, {`get(names, 9, "none")`, "none"},
		{`has(names, "vip")`, true}, {`has(names, "gold")`, false}, {`contains(names, "tier1")`, true}, {`length(names)`, int64(3)},
		{`indexOf(names, "vip")`, int64(2)}, {`indexOf(names, "x")`, int64(-1)}, {`[1, 2, 3][1]`, int64(2)}, {`length([])`, int64(0)},
		{`names == ["spanish", "tier1", "vip"]`, true}, {`names != ["a"]`, true}, {`[1, [2, 3]] == [1, [2, 3]]`, true},
		{`join(names, "+")`, "spanish+tier1+vip"}, {`join(split(csv, ","), "|")`, "a|b||c"}, {`length(split(csv, ","))`, int64(4)},
		{`values({"b": 2, "a": 1})`, []any{int64(1), int64(2)}}, {`keys({"b": 2, "a": 1})`, []any{"a", "b"}},
		// --- text ---
		{`contains(name, "Love")`, true}, {`contains(name, "love")`, false}, {`startsWith(name, "Ada")`, true}, {`endsWith(name, "lace")`, true},
		{`lower(name) == "ada lovelace"`, true}, {`upper("ab")`, "AB"}, {`trim("  x ")`, "x"}, {`replace(name, " ", "_")`, "Ada_Lovelace"},
		{`substring(name, 0, 3)`, "Ada"}, {`substring(name, 4)`, "Lovelace"}, {`substring(name, -4)`, "lace"}, {`substring(name, 50)`, ""},
		{`indexOf(name, "Love")`, int64(4)}, {`length(name)`, int64(12)}, {`length("héé")`, int64(3)}, {`"a" + "b"`, "ab"}, {`name[0]`, "A"},
		{`"say \"hi\""`, `say "hi"`}, {`"C:\temp"`, `C:\temp`},
		// --- JSON ---
		{`json(payload)["user"]["id"]`, int64(7)}, {`json(payload)["user"]["tags"][1]`, "y"}, {`json(payload)["ok"] == true`, true},
		{`json(payload)["ratio"] < 1`, true}, {`json("not json") == null`, true}, {`isSet(json("{"))`, false}, {`has(json(payload), "ok")`, true},
		{`toJson(attrs["Tier"])`, "2"}, {`toJson({"b": [1, "x"], "a": true})`, `{"a":true,"b":[1,"x"]}`}, {`toJson("q")`, `"q"`},
		{`json(toJson({"k": 3}))["k"] == 3`, true},
		// --- conversion ---
		{`string(5) + "x"`, "5x"}, {`string(2.5)`, "2.5"}, {`string(true)`, "true"}, {`int("42") + 1`, int64(43)}, {`int(" 7 ")`, int64(7)}, {`int("4.9")`, int64(4)},
		{`int("abc") == null`, true}, {`int(true)`, int64(1)}, {`int(unsetcounter)`, int64(0)},
		// number() keeps the decimals int() drops: a web request stores 22.5 as its text.
		{`string(number("22.5") * 2)`, "45"}, {`number("22.5") > 20`, true},
		// --- exact decimals: no binary floating-point error ---
		{`0.1 + 0.2 == 0.3`, true}, {`string(0.1 + 0.2)`, "0.3"}, {`string(19.99 * 100)`, "1999"}, {`string(1.1 * 1.1)`, "1.21"}, {`string(0.3 - 0.1)`, "0.2"},
		{`string(number("0.1") + number("0.2"))`, "0.3"}, {`number("0.1") + number("0.2") == 0.3`, true}, {`string(10 / 4.0)`, "2.5"}, {`string(1 / 3.0)`, "0.33333333333333333333"},
		{`string(2 / 3.0)`, "0.66666666666666666667"}, {`string(-1.5 * 2)`, "-3"}, {`string(-0.25)`, "-0.25"}, {`1 == 1.0`, true}, {`2.50 == 2.5`, true}, {`0.1 < 0.2`, true},
		{`string(100.10 * 3)`, "300.3"}, {`string(0.07 * 100)`, "7"}, {`int(2.9) + int(-2.9)`, int64(0)}, {`string(5 * 0.5)`, "2.5"}, {`toJson(0.1 + 0.2)`, "0.3"}, {`toJson([1.5, 2])`, "[1.5,2]"},
		{`json("[0.1, 0.2]")[0] + json("[0.1, 0.2]")[1] == 0.3`, true}, {`string(json("{\"p\": 19.99}")["p"] * 3)`, "59.97"}, {`number(" 7 ")`, int64(7)}, {`number("abc") == null`, true}, {`number("0x10") == null`, true},
		{`number(true)`, int64(1)}, {`number(unsetcounter)`, int64(0)}, {`int("22.5")`, int64(22)},
		// --- short-circuit: the right side is not evaluated ---
		{`false && 1 / 0 == 1`, false}, {`true || 1 / 0 == 1`, true},
	}
	for _, c := range cases {
		got, err := mustEval(t, c.src, base)
		if err != nil {
			t.Errorf("%s: %v", c.src, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s = %#v, want %#v", c.src, got, c.want)
		}
	}
}

// Problems found only while running. The message names the kind of problem and never a value (values can be personal).
func TestEvaluationErrors(t *testing.T) {
	m := map[string]any{"count": int64(5), "name": "Secret Person", "names": []any{"a"}, "attrs": map[string]any{"k": int64(1)}}
	for _, src := range []string{
		`1 / 0`, `5 % 0`, `name > 3`, `name - 1`, `"a" + 1`, `count[0]`, `names["x"]`, `attrs[0]`, `!count`, `count && true`, `-name`,
		`length(count)`, `has(name, "x")`, `join(5, ",")`, `split(name, "")`, `replace(name, "", "x")`, `substring(name, "x")`, `keys(names)`,
		`9223372036854775807 + 1`, `9223372036854775807 * 2`, `-(-9223372036854775807 - 1)`, `[1, 2] < [3]`, `{1: 2}`, `join([[1]], ",")`,
	} {
		_, err := mustEval(t, src, m)
		if err == nil {
			t.Errorf("%s: want an error", src)
			continue
		}
		if strings.Contains(err.Error(), "Secret") {
			t.Errorf("%s: the error leaked a value: %v", src, err)
		}
	}
	// A condition must give true or false.
	e, _ := Parse(`count + 1`)
	if _, err := e.EvalBool(vars(m)); err == nil {
		t.Error("a condition that gives a number must be an error")
	}
	e, _ = Parse(`unsetflag`)
	if b, err := e.EvalBool(vars(m)); err != nil || b {
		t.Errorf("an unset variable as a whole condition reads as false: %v %v", b, err)
	}
}

func TestLimits(t *testing.T) {
	if _, err := Parse(strings.Repeat("a", MaxSourceLength+1)); err == nil {
		t.Error("an over-long expression must be refused")
	}
	if _, err := Parse(strings.Repeat("(", 100) + "1" + strings.Repeat(")", 100)); err == nil {
		t.Error("deep nesting must be refused")
	}
	if _, err := Parse(strings.Repeat("1 + ", 500) + "1"); err == nil {
		t.Error("an expression with too many parts must be refused")
	}
	big := map[string]any{"a": strings.Repeat("x", 40000)}
	if _, err := mustEval(t, `a + a`, big); err == nil {
		t.Error("a text result over 64 KB must be refused")
	}
	deep := strings.Repeat("[", 30) + strings.Repeat("]", 30)
	if v, _ := mustEval(t, `json("`+deep+`")`, nil); v != nil {
		t.Error("JSON nested deeper than allowed must decode to null")
	}
	if v, _ := mustEval(t, `json("[1] [2]")`, nil); v != nil {
		t.Error("JSON with trailing data must decode to null")
	}
}

func TestJSONRoundTripIsCanonical(t *testing.T) {
	v, err := FromJSON(`{"b": 2, "a": [1, 2.5, "x", null, true], "c": {"z": 1}}`)
	if err != nil {
		t.Fatal(err)
	}
	s, err := encodeJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	if s != `{"a":[1,2.5,"x",null,true],"b":2,"c":{"z":1}}` {
		t.Fatalf("keys must come out sorted and whole numbers stay whole: %s", s)
	}
	for _, bad := range []string{"", "{", `{"a":1} x`, "nope"} {
		if _, err := FromJSON(bad); err == nil {
			t.Errorf("%q is not JSON", bad)
		}
	}
}

func mustDecimal(text string) Decimal {
	d, ok := ParseDecimal(text)
	if !ok {
		panic("not a decimal: " + text)
	}
	return d
}

func TestDecimalTextAndLimits(t *testing.T) {
	for in, want := range map[string]string{"22.5": "22.5", "0.30": "0.3", "-0.5": "-0.5", "100": "100", "1e3": "1000", "1.5e-2": "0.015", ".5": "0.5", "007.250": "7.25"} {
		d, ok := ParseDecimal(in)
		if !ok || d.String() != want {
			t.Errorf("ParseDecimal(%q) = %q ok=%v, want %q", in, d.String(), ok, want)
		}
	}
	for _, bad := range []string{"", "abc", "0x10", "NaN", "Inf", "1e1025", "1e-1025", "1,5", "1_000", "--1", "1.2.3", strings.Repeat("9", 200)} {
		if _, ok := ParseDecimal(bad); ok {
			t.Errorf("ParseDecimal(%q) must be refused", bad)
		}
	}
	e, err := Parse("a * a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Eval(vars(map[string]any{"a": mustDecimal("1e1024")})); err == nil {
		t.Fatal("an oversized decimal product must be refused")
	}
}
