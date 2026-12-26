package expr

import (
	"fmt"
	"math"
	"math/big"
	"sort"
	"strings"
	"time"
)

// Values are plain Go values: nil (null), bool, int64, Decimal (an exact number with a fraction), string, []any (a list) and map[string]any (a key/value
// list), plus Unset.
//
// Unset is a workflow variable that has no value. It is NOT the same as null, and the difference is what keeps old flows
// working while new data behaves sensibly:
//
//   - an UNSET VARIABLE compared with a number, text or true/false reads as 0, empty text or false, exactly as the original
//     condition language always did (so a counter works before anything has set it: counter == 0 is true);
//   - a MISSING KEY or LIST POSITION (m["Tier"], get(l, 9), json("not json")) is null, which equals only null and is
//     neither greater nor less than anything. So m["Tier"] == 0 is false when there is no Tier. Use has(m, "Tier") or
//     isSet(...) to ask whether something is there.
type unsetType struct{}

// Unset is the value of a workflow variable that holds nothing.
var Unset any = unsetType{}

func isUnset(v any) bool   { _, ok := v.(unsetType); return ok }
func isNothing(v any) bool { return v == nil || isUnset(v) }

// Lookup returns the value of a workflow variable; false means it is not set.
type Lookup func(name string) (any, bool)

// EvalError is a problem found while running an expression. Messages describe the kind of thing that went wrong and never
// contain a variable's value (a value may be personal or secure).
type EvalError struct{ Msg string }

func (e *EvalError) Error() string { return e.Msg }

func evalErr(format string, a ...any) error { return &EvalError{Msg: fmt.Sprintf(format, a...)} }

const (
	maxSteps        = 20000
	MaxTextBytes    = 64 * 1024 // intermediate text, before workflow assignment limits
	maxStringResult = MaxTextBytes
	maxListResult   = 10000
	textStepBytes   = 256
)

type evaluator struct {
	lookup Lookup
	steps  int
	now    time.Time
}

// Option adjusts one evaluation.
type Option func(*evaluator)

// WithNow allows a test to supply an explicit instant. The evaluator never reads the wall clock.
func WithNow(t time.Time) Option { return func(ev *evaluator) { ev.now = t } }

// Eval runs the expression. lookup supplies workflow variables.
func (e *Expr) Eval(lookup Lookup, opts ...Option) (any, error) {
	ev := &evaluator{lookup: lookup}
	for _, o := range opts {
		o(ev)
	}
	if e.UsesClock() && ev.now.IsZero() {
		return nil, evalErr("supply an explicit instant instead of now()")
	}
	return ev.eval(e.root)
}

// EvalBool runs the expression and requires a true/false answer.
func (e *Expr) EvalBool(lookup Lookup, opts ...Option) (bool, error) {
	v, err := e.Eval(lookup, opts...)
	if err != nil {
		return false, err
	}
	switch b := v.(type) {
	case bool:
		return b, nil
	case unsetType:
		return false, nil
	}
	return false, evalErr("the condition gave %s instead of true or false", typeName(v))
}

func typeName(v any) string {
	switch v.(type) {
	case nil:
		return "nothing (null)"
	case unsetType:
		return "an unset variable"
	case bool:
		return "true/false"
	case int64, Decimal:
		return "a number"
	case string:
		return "text"
	case []any:
		return "a list"
	case map[string]any:
		return "a key/value list"
	}
	return "an unknown value"
}

// EXP-3. Charge for each computed node, collection entry and block of text.
// A small syntax tree can otherwise repeat very large splits or replacements.
func (ev *evaluator) eval(n node) (any, error) {
	ev.steps++
	if ev.steps > maxSteps {
		return nil, evalErr("the expression is too expensive to evaluate")
	}
	result, err := ev.compute(n)
	if err != nil {
		return nil, err
	}
	if err := checkSize(result); err != nil {
		return nil, err
	}
	switch v := result.(type) {
	case string:
		ev.steps += len(v) / textStepBytes
	case []any:
		ev.steps += len(v)
	case map[string]any:
		ev.steps += len(v)
	}
	if ev.steps > maxSteps {
		return nil, evalErr("the expression is too expensive to evaluate")
	}
	return result, nil
}

func (ev *evaluator) compute(n node) (any, error) {
	switch n := n.(type) {
	case *litNode:
		return n.v, nil
	case *identNode:
		if ev.lookup == nil {
			return Unset, nil
		}
		if v, ok := ev.lookup(n.name); ok {
			return v, nil
		}
		return Unset, nil
	case *unaryNode:
		x, err := ev.eval(n.x)
		if err != nil {
			return nil, err
		}
		switch n.op {
		case "!":
			b, err := asBool(x, "!")
			return !b, err
		case "-", "+":
			if isUnset(x) {
				x = int64(0)
			}
			switch v := x.(type) {
			case int64:
				if n.op == "-" {
					if v == math.MinInt64 {
						return nil, evalErr("a number is outside the allowed range")
					}
					return -v, nil
				}
				return v, nil
			case Decimal:
				if n.op == "-" {
					return Decimal{new(big.Rat).Neg(v.r)}, nil
				}
				return v, nil
			}
			return nil, evalErr("%q needs a number, not %s", n.op, typeName(x))
		}
	case *binaryNode:
		return ev.binary(n)
	case *indexNode:
		x, err := ev.eval(n.x)
		if err != nil {
			return nil, err
		}
		i, err := ev.eval(n.i)
		if err != nil {
			return nil, err
		}
		return index(x, i)
	case *callNode:
		args := make([]any, len(n.args))
		for k, a := range n.args {
			v, err := ev.eval(a)
			if err != nil {
				return nil, err
			}
			args[k] = v
		}
		var out any
		var err error
		if eb, ok := envBuiltins[n.name]; ok {
			out, err = eb.fn(ev, args)
		} else {
			out, err = builtins[n.name].fn(args)
		}
		if err != nil {
			return nil, evalErr("%s(): %s", n.name, err.Error())
		}
		return out, nil
	case *listNode:
		out := make([]any, 0, len(n.items))
		for _, it := range n.items {
			v, err := ev.eval(it)
			if err != nil {
				return nil, err
			}
			if isUnset(v) {
				v = nil
			}
			out = append(out, v)
		}
		return out, nil
	case *mapNode:
		out := make(map[string]any, len(n.keys))
		for k := range n.keys {
			key, err := ev.eval(n.keys[k])
			if err != nil {
				return nil, err
			}
			ks, ok := key.(string)
			if !ok {
				return nil, evalErr("a key in a key/value list must be text, not %s", typeName(key))
			}
			if _, duplicate := out[ks]; duplicate {
				return nil, evalErr("a key appears more than once")
			}
			v, err := ev.eval(n.vals[k])
			if err != nil {
				return nil, err
			}
			if isUnset(v) {
				v = nil
			}
			out[ks] = v
		}
		return out, nil
	}
	return nil, evalErr("internal error: unknown expression part")
}

func checkSize(v any) error {
	switch v := v.(type) {
	case string:
		if len(v) > maxStringResult {
			return evalErr("a text result is longer than %d characters", maxStringResult)
		}
	case []any:
		if len(v) > maxListResult {
			return evalErr("a list result has more than %d items", maxListResult)
		}
	case map[string]any:
		if len(v) > maxListResult {
			return evalErr("a key/value list result has more than %d entries", maxListResult)
		}
	}
	return nil
}

func asBool(v any, op string) (bool, error) {
	switch b := v.(type) {
	case bool:
		return b, nil
	case unsetType:
		return false, nil
	}
	return false, evalErr("%q needs true/false, not %s", op, typeName(v))
}

func (ev *evaluator) binary(n *binaryNode) (any, error) {
	switch n.op {
	case "&&", "||":
		l, err := ev.eval(n.l)
		if err != nil {
			return nil, err
		}
		lb, err := asBool(l, n.op)
		if err != nil {
			return nil, err
		}
		if (n.op == "&&" && !lb) || (n.op == "||" && lb) {
			return lb, nil // short-circuit: the right side is not run
		}
		r, err := ev.eval(n.r)
		if err != nil {
			return nil, err
		}
		return asBool(r, n.op)
	}
	l, err := ev.eval(n.l)
	if err != nil {
		return nil, err
	}
	r, err := ev.eval(n.r)
	if err != nil {
		return nil, err
	}
	switch n.op {
	case "==":
		return equalValues(l, r), nil
	case "!=":
		return !equalValues(l, r), nil
	case "<", "<=", ">", ">=":
		return ordered(n.op, l, r)
	}
	return arithmetic(n.op, l, r)
}

// zeroLike is what an unset variable reads as when compared with v.
func zeroLike(v any) any {
	switch v.(type) {
	case int64:
		return int64(0)
	case Decimal:
		return Decimal{new(big.Rat)}
	case string:
		return ""
	case bool:
		return false
	case []any:
		return []any{}
	case map[string]any:
		return map[string]any{}
	}
	return nil
}

func equalValues(a, b any) bool {
	if isNothing(a) && isNothing(b) {
		return true
	}
	if isUnset(a) {
		a = zeroLike(b)
	} else if isUnset(b) {
		b = zeroLike(a)
	}
	if a == nil || b == nil {
		return false
	}
	if ar, aok := ratOf(a); aok {
		br, bok := ratOf(b)
		if !bok {
			return false
		}
		return ar.Cmp(br) == 0
	}
	switch av := a.(type) {
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !equalValues(av[i], bv[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, x := range av {
			y, found := bv[k]
			if !found || !equalValues(x, y) {
				return false
			}
		}
		return true
	}
	return false
}

func ordered(op string, a, b any) (any, error) {
	if isUnset(a) {
		a = zeroLike(b)
	} else if isUnset(b) {
		b = zeroLike(a)
	}
	if a == nil || b == nil {
		return false, nil // null is neither greater nor less than anything
	}
	ar, aok := ratOf(a)
	br, bok := ratOf(b)
	if as, ok := a.(string); ok {
		// Text is compared character by character in code-point order: "Apple" comes before "apple" and "10" before "9". Use lower()
		// to ignore case, and compare numbers as numbers (int()).
		if bs, ok := b.(string); ok {
			return compareResult(op, strings.Compare(as, bs)), nil
		}
	}
	if !aok || !bok {
		return nil, evalErr("%q compares two numbers or two texts, not %s and %s (true/false can only be compared with == and !=)", op, typeName(a), typeName(b))
	}
	cmp := ar.Cmp(br)
	return compareResult(op, cmp), nil
}

func compareResult(op string, cmp int) bool {
	switch op {
	case "<":
		return cmp < 0
	case "<=":
		return cmp <= 0
	case ">":
		return cmp > 0
	}
	return cmp >= 0
}

func arithmetic(op string, a, b any) (any, error) {
	// An unset variable takes the zero of the other side, so "counter + 1" works before counter is set.
	switch {
	case isUnset(a) && isUnset(b):
		a, b = int64(0), int64(0)
	case isUnset(a):
		a = zeroLike(b)
	case isUnset(b):
		b = zeroLike(a)
	}
	if op == "+" {
		if as, ok := a.(string); ok {
			bs, ok := b.(string)
			if !ok {
				return nil, evalErr("\"+\" joins text with text; use string() to turn %s into text first", typeName(b))
			}
			if len(as) > maxStringResult-len(bs) {
				return nil, evalErr("a text result is longer than %d characters", maxStringResult)
			}
			return as + bs, nil
		}
	}
	ai, aInt := a.(int64)
	bi, bInt := b.(int64)
	ar, aok := ratOf(a)
	br, bok := ratOf(b)
	if !aok || !bok {
		return nil, evalErr("%q needs numbers, not %s and %s", op, typeName(a), typeName(b))
	}
	if aInt && bInt {
		switch op {
		case "+":
			if (bi > 0 && ai > math.MaxInt64-bi) || (bi < 0 && ai < math.MinInt64-bi) {
				return nil, evalErr("a number is outside the allowed range")
			}
			return ai + bi, nil
		case "-":
			if (bi < 0 && ai > math.MaxInt64+bi) || (bi > 0 && ai < math.MinInt64+bi) {
				return nil, evalErr("a number is outside the allowed range")
			}
			return ai - bi, nil
		case "*":
			if ai != 0 && bi != 0 {
				c := ai * bi
				if c/bi != ai || (ai == -1 && bi == math.MinInt64) || (bi == -1 && ai == math.MinInt64) {
					return nil, evalErr("a number is outside the allowed range")
				}
				return c, nil
			}
			return int64(0), nil
		case "/":
			if bi == 0 {
				return nil, evalErr("cannot divide by zero")
			}
			if ai == math.MinInt64 && bi == -1 {
				return nil, evalErr("a number is outside the allowed range")
			}
			return ai / bi, nil // whole-number division truncates toward zero
		case "%":
			if bi == 0 {
				return nil, evalErr("cannot divide by zero")
			}
			if bi == -1 {
				return int64(0), nil
			}
			return ai % bi, nil
		}
	}
	if op == "%" {
		return nil, evalErr("\"%%\" needs whole numbers")
	}
	// A number with a fraction on either side: exact arithmetic (no binary floating point). Only a quotient is rounded.
	var out *big.Rat
	switch op {
	case "+":
		out = new(big.Rat).Add(ar, br)
	case "-":
		out = new(big.Rat).Sub(ar, br)
	case "*":
		out = new(big.Rat).Mul(ar, br)
	case "/":
		if br.Sign() == 0 {
			return nil, evalErr("cannot divide by zero")
		}
		out = roundScale(new(big.Rat).Quo(ar, br), divisionScale)
	}
	d, err := newDecimal(out)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func index(x, i any) (any, error) {
	if isNothing(x) {
		return nil, nil // indexing into nothing gives nothing, so m["a"]["b"] is null when a is missing
	}
	switch c := x.(type) {
	case map[string]any:
		k, ok := i.(string)
		if !ok {
			return nil, evalErr("a key/value list is indexed by text, not %s", typeName(i))
		}
		return c[k], nil
	case []any:
		n, ok := i.(int64)
		if !ok {
			return nil, evalErr("a list is indexed by a whole number, not %s", typeName(i))
		}
		if n < 0 {
			n += int64(len(c))
		}
		if n < 0 || n >= int64(len(c)) {
			return nil, nil
		}
		return c[n], nil
	case string:
		n, ok := i.(int64)
		if !ok {
			return nil, evalErr("text is indexed by a whole number, not %s", typeName(i))
		}
		r := []rune(c)
		if n < 0 {
			n += int64(len(r))
		}
		if n < 0 || n >= int64(len(r)) {
			return nil, nil
		}
		return string(r[n]), nil
	}
	return nil, evalErr("[ ] needs a list, a key/value list or text, not %s", typeName(x))
}

// sortedKeys returns a map's keys in order, so keys()/values()/toJson() are deterministic.
func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
