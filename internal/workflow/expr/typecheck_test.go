package expr

import (
	"strings"
	"testing"
)

// The variables of the evaluator tests, declared the way the editor would declare them.
var declared = map[string]Type{
	"count": TypeWhole, "name": TypeText, "flag": TypeBool, "attrs": TypeMap, "names": TypeList, "csv": TypeText, "payload": TypeText,
}

func typeOf(name string) Type { return declared[name] } // everything else: not declared, TypeAny

func TestEXP5SignatureParity(t *testing.T) {
	if len(signatures) != len(builtins)+len(envBuiltins) {
		t.Fatal("the evaluator and type checker have different function counts")
	}
	for name, s := range signatures {
		a, ok := functionArity(name)
		if !ok || a.min != len(s.params)-s.optional || a.max != len(s.params) {
			t.Errorf("check the signature of %s", name)
		}
	}
}

func check(t *testing.T, src string) (Type, error) {
	t.Helper()
	e, err := Parse(src)
	if err != nil {
		t.Fatalf("%q does not parse: %v", src, err)
	}
	return e.Check(typeOf)
}

// The most important property: an expression that RUNS fine is never refused by the checker. Every working case of the evaluator's own test is run through it with
// the variables properly declared.
func TestCheckNeverRefusesAnExpressionThatRuns(t *testing.T) {
	good := []string{
		`count >= 3`, `count == 5`, `name == "Ada Lovelace"`, `flag == true`, `unsetcounter == 0`, `unsettext == ""`, `unsetflag == false`,
		`count > 1 && flag`, `!flag`, `!(count > 9)`, `1 + 2 * 3 == 7`, `10 / 3 == 3`, `10 % 3 == 1`, `-count == -5`, `7 / 2.0 == 3.5`, `2 < 2.5`, `unsetcounter + 1 == 1`,
		`attrs["Tier"] == 2`, `attrs["Rating"] > 2`, `attrs["Nope"] == null`, `has(attrs, "Spanish")`, `contains(attrs, "Tier")`, `length(attrs)`, `keys(attrs)[0]`,
		`get(attrs, "Spanish", 0)`, `attrs["Nope"]["deeper"] == null`, `isSet(attrs["Tier"])`, `default(attrs["Nope"], 7)`, `{"a": 1, "b": count}["b"]`,
		`names[0]`, `names[-1]`, `get(names, 1)`, `has(names, "vip")`, `contains(names, "tier1")`, `indexOf(names, "vip")`, `[1, 2, 3][1]`, `length([])`,
		`names == ["spanish", "tier1", "vip"]`, `join(names, "+")`, `join(split(csv, ","), "|")`, `values({"b": 2, "a": 1})`, `keys({"b": 2, "a": 1})`,
		`contains(name, "Love")`, `startsWith(name, "Ada")`, `lower(name) == "ada lovelace"`, `replace(name, " ", "_")`, `substring(name, 0, 3)`, `substring(name, -4)`,
		`indexOf(name, "Love")`, `length(name)`, `"a" + "b"`, `name[0]`, `"say \"hi\""`,
		`json(payload)["user"]["id"]`, `json(payload)["ok"] == true`, `json("not json") == null`, `toJson(attrs["Tier"])`, `toJson({"b": [1, "x"], "a": true})`,
		`string(5) + "x"`, `string(2.5)`, `int("42") + 1`, `int(true)`, `int(unsetcounter)`, `string(number("22.5") * 2)`, `number("22.5") > 20`,
		`0.1 + 0.2 == 0.3`, `string(19.99 * 100)`, `1 == 1.0`, `int(2.9) + int(-2.9)`, `json("[0.1, 0.2]")[0] + json("[0.1, 0.2]")[1] == 0.3`,
		`false && 1 / 0 == 1`, `count + 1 == 6 && count - 1 == 4`, `count == null`, `attrs == null`,
		`hour(now(), "America/Toronto") >= 9`, `weekday(time("2026-11-10T14:00"), "UTC") == "Tuesday"`, `now() + minutes(30) > now()`, `formatTime(now() + hours(2), "UTC")`,
		`year(now(), name) > 2000`, `default(count, 0) + 1`, `get(names, 0, "x") == "a"`, `get(name, 0) == "A"`,
	}
	for _, src := range good {
		if _, err := check(t, src); err != nil {
			t.Errorf("%s: a working expression was refused: %v", src, err)
		}
	}
}

// The evaluator's own error cases that the types alone reveal are found at save time; the ones that depend on a value (1 / 0, an empty separator, overflow) cannot be.
func TestCheckFindsWhatWouldFailAtRunTime(t *testing.T) {
	bad := map[string]string{
		`name > 3`: "compares two numbers or two texts", `name - 1`: "needs numbers", `"a" + 1`: "joins text with text", `count + "a"`: "joins text with text",
		`count[0]`: "needs a list", `names["x"]`: "indexed by a whole number", `attrs[0]`: "indexed by text", `!count`: "needs true/false", `count && true`: "true/false on both sides",
		`-name`: "needs a number", `length(count)`: "needs text, a list or a key/value list", `has(name, "x")`: "needs a list or a key/value list", `join(5, ",")`: "needs a list",
		`substring(name, "x")`: "whole number", `keys(names)`: "needs a key/value list", `[1, 2] < [3]`: "compares two numbers or two texts", `{1: 2}`: "must be text",
		`flag < 2`: "true/false can only be compared", `count % 2.5`: "whole numbers", `lower(count)`: "needs text", `contains(name, 5)`: "looks for text inside text",
		`formatTime("2026-11-10", "UTC")`: "number of seconds", `hour(now(), 5)`: "needs text", `get(names, "x")`: "indexed by a whole number", `minutes(name)`: "needs a number",
		`count / 0`: "divides by zero", `count % 0`: "divides by zero", `count / 0.0`: "divides by zero", `count / -0`: "divides by zero", `10 / (0)`: "divides by zero",
		`name == 5`: "never equal", `count != "5"`: "never equal", `flag == 1`: "never equal", `names == name`: "never equal", `count == name`: "never equal",
	}
	for src, want := range bad {
		_, err := check(t, src)
		if err == nil {
			t.Errorf("%s: a mistake was not found", src)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%s: the message %q should mention %q", src, err.Error(), want)
		}
		if _, ok := err.(*TypeError); !ok {
			t.Errorf("%s: want a *TypeError, got %T", src, err)
		}
	}
}

// The type an expression gives, which the caller uses to demand true/false from a Condition and to fit a Set Variable result to its variable.
func TestCheckReportsTheResultType(t *testing.T) {
	for src, want := range map[string]Type{
		`count + 1`: TypeWhole, `count / 2.0`: TypeDecimal, `count > 1`: TypeBool, `name + "x"`: TypeText, `string(count)`: TypeText, `int(name)`: TypeWhole, `[1]`: TypeList,
		`{"a": 1}`: TypeMap, `null`: TypeNull, `unknown_var`: TypeAny, `unknown_var + 1`: TypeAny, `get(name, 0)`: TypeText, `name[0]`: TypeText, `split(name, ",")`: TypeList,
		`default(count, 0)`: TypeWhole, `default(count, "x")`: TypeAny, `now()`: TypeWhole, `weekday(now(), "UTC")`: TypeText, `isSet(count)`: TypeBool, `length(name)`: TypeWhole,
	} {
		got, err := check(t, src)
		if err != nil || got != want {
			t.Errorf("%s: got %v (%v), want %v", src, got, err, want)
		}
	}
}

// A variable that is not declared never produces a complaint, however it is used.
func TestUndeclaredVariablesAreNeverComplainedAbout(t *testing.T) {
	for _, src := range []string{`x > 3`, `x + "a"`, `x[0]`, `!x`, `length(x)`, `x == "a" && x > 2`, `x + 1 > y`, `substring(x, y)`, `hour(x, y)`} {
		e, err := Parse(src)
		if err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if _, err := e.Check(nil); err != nil {
			t.Errorf("%s: an undeclared variable was complained about: %v", src, err)
		}
	}
}

// Only a divisor WRITTEN as zero is refused; one that depends on a value cannot be known before it runs, so it is accepted.
func TestCheckOnlyRefusesALiteralZeroDivisor(t *testing.T) {
	for _, src := range []string{`count / 2`, `0 / count`, `count / count`, `count / (1 - 1)`, `count % count`, `count / length(names)`, `count / 10 + 0`, `count == 0 || 5 / 0 > 1`, `count != 0 && 5 % 0 == 1`} {
		if _, err := check(t, src); err != nil {
			t.Errorf("%s was refused: %v", src, err)
		}
	}
}
