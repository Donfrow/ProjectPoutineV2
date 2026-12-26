package expr

import "fmt"

// EXP-4. Check expressions against known declarations at save and before a trial.
// Unknown operands remain dynamic. The evaluator checks their actual values.

// Type is what an expression part is known to give.
type Type int

const (
	// TypeAny: not known. It fits anywhere.
	TypeAny Type = iota
	TypeBool
	// TypeWhole is a whole number; TypeDecimal a number with a fraction. Both are "a number" to a person.
	TypeWhole
	TypeDecimal
	TypeText
	TypeList
	TypeMap
	// TypeNull is the literal null.
	TypeNull
)

// Words names a type the way the evaluator's own messages do.
func (t Type) Words() string {
	switch t {
	case TypeBool:
		return "true/false"
	case TypeWhole, TypeDecimal:
		return "a number"
	case TypeText:
		return "text"
	case TypeList:
		return "a list"
	case TypeMap:
		return "a key/value list"
	case TypeNull:
		return "nothing (null)"
	}
	return "a value"
}

// IsNumber reports whether the type is a whole number or a decimal.
func (t Type) IsNumber() bool { return t == TypeWhole || t == TypeDecimal }

// TypeError is a type mistake found before the expression ever runs.
type TypeError struct{ Msg string }

func (e *TypeError) Error() string { return e.Msg }

func typeErr(format string, a ...any) error { return &TypeError{Msg: fmt.Sprintf(format, a...)} }

// Check reports the type the expression gives and the first type mistake in it, if any. typeOf says what each variable is declared to hold (TypeAny when it is not
// known); it may be nil. The expression must already have parsed.
func (e *Expr) Check(typeOf func(name string) Type) (Type, error) {
	if typeOf == nil {
		typeOf = func(string) Type { return TypeAny }
	}
	c := checker{typeOf: typeOf}
	return c.check(e.root)
}

// checker walks an expression. skippable is true inside the right side of && and ||: it may never run (false && 1 / 0 == 1 works), so what only matters when it runs is not reported there.
type checker struct {
	typeOf    func(string) Type
	skippable bool
}

// ok reports whether t can be accepted where one of want is needed. TypeAny and null always pass: a null is accepted by the text and list helpers, and the rest of
// the evaluator treats it as "nothing", which is not a type error the author can fix by looking at the types.
func ok(t Type, want ...Type) bool {
	if t == TypeAny || t == TypeNull {
		return true
	}
	for _, w := range want {
		if t == w {
			return true
		}
	}
	return false
}

func okNumber(t Type) bool { return t == TypeAny || t == TypeNull || t.IsNumber() }

func (c checker) check(n node) (Type, error) {
	switch n := n.(type) {
	case *litNode:
		switch n.v.(type) {
		case nil:
			return TypeNull, nil
		case bool:
			return TypeBool, nil
		case int64:
			return TypeWhole, nil
		case Decimal:
			return TypeDecimal, nil
		case string:
			return TypeText, nil
		}
		return TypeAny, nil
	case *identNode:
		return c.typeOf(n.name), nil
	case *unaryNode:
		x, err := c.check(n.x)
		if err != nil {
			return TypeAny, err
		}
		if n.op == "!" {
			if x != TypeAny && x != TypeBool {
				return TypeAny, typeErr("\"!\" needs true/false, not %s", x.Words())
			}
			return TypeBool, nil
		}
		if !okNumber(x) || x == TypeNull {
			return TypeAny, typeErr("%q needs a number, not %s", n.op, x.Words())
		}
		return x, nil
	case *binaryNode:
		return c.binary(n)
	case *indexNode:
		x, err := c.check(n.x)
		if err != nil {
			return TypeAny, err
		}
		i, err := c.check(n.i)
		if err != nil {
			return TypeAny, err
		}
		return indexType(x, i)
	case *callNode:
		return c.call(n)
	case *listNode:
		for _, it := range n.items {
			if _, err := c.check(it); err != nil {
				return TypeAny, err
			}
		}
		return TypeList, nil
	case *mapNode:
		for k := range n.keys {
			key, err := c.check(n.keys[k])
			if err != nil {
				return TypeAny, err
			}
			if key != TypeAny && key != TypeText {
				return TypeAny, typeErr("a key in a key/value list must be text, not %s", key.Words())
			}
			if _, err := c.check(n.vals[k]); err != nil {
				return TypeAny, err
			}
		}
		return TypeMap, nil
	}
	return TypeAny, nil
}

func indexType(x, i Type) (Type, error) {
	switch x {
	case TypeAny, TypeNull:
		return TypeAny, nil
	case TypeMap:
		if i != TypeAny && i != TypeText {
			return TypeAny, typeErr("a key/value list is indexed by text, not %s", i.Words())
		}
		return TypeAny, nil
	case TypeList:
		if i != TypeAny && i != TypeWhole {
			return TypeAny, typeErr("a list is indexed by a whole number, not %s", i.Words())
		}
		return TypeAny, nil
	case TypeText:
		if i != TypeAny && i != TypeWhole {
			return TypeAny, typeErr("text is indexed by a whole number, not %s", i.Words())
		}
		return TypeText, nil
	}
	return TypeAny, typeErr("[ ] needs a list, a key/value list or text, not %s", x.Words())
}

func (c checker) binary(n *binaryNode) (Type, error) {
	l, err := c.check(n.l)
	if err != nil {
		return TypeAny, err
	}
	rc := c
	if n.op == "&&" || n.op == "||" {
		rc.skippable = true
	}
	r, err := rc.check(n.r)
	if err != nil {
		return TypeAny, err
	}
	switch n.op {
	case "&&", "||":
		for _, t := range []Type{l, r} {
			if t != TypeAny && t != TypeBool {
				return TypeAny, typeErr("%q needs true/false on both sides, not %s", n.op, t.Words())
			}
		}
		return TypeBool, nil
	case "==", "!=":
		// Never an evaluator error, but two known, different types are never equal: the author has compared the wrong things (a number with text, for example).
		if l != TypeAny && r != TypeAny && l != TypeNull && r != TypeNull && l != r && !(l.IsNumber() && r.IsNumber()) {
			return TypeAny, typeErr("%q compares %s with %s, which are never equal (convert one side first, for example with int() or string())", n.op, l.Words(), r.Words())
		}
		return TypeBool, nil
	case "<", "<=", ">", ">=":
		if l == TypeNull || r == TypeNull {
			return TypeBool, nil
		}
		bad := func(t Type) bool { return t == TypeBool || t == TypeList || t == TypeMap }
		if bad(l) || bad(r) || (l == TypeText && r.IsNumber()) || (r == TypeText && l.IsNumber()) {
			return TypeAny, typeErr("%q compares two numbers or two texts, not %s and %s (true/false can only be compared with == and !=)", n.op, l.Words(), r.Words())
		}
		return TypeBool, nil
	}
	if (n.op == "/" || n.op == "%") && !c.skippable && isZeroLiteral(n.r) {
		// Not a type mistake, but known before it runs: a divisor written as 0 can only fail (a variable that holds 0 cannot be known until it runs).
		return TypeAny, typeErr("%q divides by zero, which always fails", n.op)
	}
	return arithmeticType(n.op, l, r)
}

// isZeroLiteral reports whether the node is the number 0 written out (0, 0.0, -0).
func isZeroLiteral(n node) bool {
	switch v := n.(type) {
	case *litNode:
		switch x := v.v.(type) {
		case int64:
			return x == 0
		case Decimal:
			whole, isWhole := x.IsWhole()
			return isWhole && whole == 0
		}
	case *unaryNode:
		return (v.op == "-" || v.op == "+") && isZeroLiteral(v.x)
	}
	return false
}

func arithmeticType(op string, l, r Type) (Type, error) {
	if op == "+" && (l == TypeText || r == TypeText) {
		if (l != TypeText && l != TypeAny) || (r != TypeText && r != TypeAny) {
			other := l
			if l == TypeText {
				other = r
			}
			return TypeAny, typeErr("\"+\" joins text with text; use string() to turn %s into text first", other.Words())
		}
		return TypeText, nil
	}
	if !okNumber(l) || !okNumber(r) || l == TypeNull || r == TypeNull {
		return TypeAny, typeErr("%q needs numbers, not %s and %s", op, l.Words(), r.Words())
	}
	if op == "%" && (l == TypeDecimal || r == TypeDecimal) {
		return TypeAny, typeErr("\"%%\" needs whole numbers")
	}
	switch {
	case l == TypeAny || r == TypeAny:
		return TypeAny, nil
	case l == TypeWhole && r == TypeWhole:
		return TypeWhole, nil
	}
	return TypeDecimal, nil
}

// param is what one argument of a function accepts; any is every type.
type param struct {
	what string // "text", "a number"... for the message
	ok   func(Type) bool
}

func isType(want ...Type) func(Type) bool {
	return func(t Type) bool { return ok(t, want...) }
}

var (
	pAny    = param{"a value", func(Type) bool { return true }}
	pText   = param{"text", isType(TypeText)}
	pList   = param{"a list", isType(TypeList)}
	pWhole  = param{"a whole number", isType(TypeWhole)}
	pNumber = param{"a number", isType(TypeWhole, TypeDecimal)}
	pMoment = param{"a number of seconds (from now() or time())", isType(TypeWhole, TypeDecimal)}
	pSized  = param{"text, a list or a key/value list", isType(TypeText, TypeList, TypeMap)}
	pHolder = param{"a list or a key/value list", isType(TypeList, TypeMap)}
	pMap    = param{"a key/value list", isType(TypeMap)}
	pFind   = param{"text or a list", isType(TypeText, TypeList)}
	pGetter = param{"a list, a key/value list or text", isType(TypeList, TypeMap, TypeText)}
)

type signature struct {
	params   []param
	optional int // how many trailing params may be left out
	result   Type
}

// signatures mirror funcs.go and timefuncs.go: a param is listed only as strict as the evaluator is.
var signatures = map[string]signature{
	"length":     {[]param{pSized}, 0, TypeWhole},
	"contains":   {[]param{pSized, pAny}, 0, TypeBool},
	"has":        {[]param{pHolder, pAny}, 0, TypeBool},
	"isSet":      {[]param{pAny}, 0, TypeBool},
	"default":    {[]param{pAny, pAny}, 0, TypeAny},
	"get":        {[]param{pGetter, pAny, pAny}, 1, TypeAny},
	"keys":       {[]param{pMap}, 0, TypeList},
	"values":     {[]param{pMap}, 0, TypeList},
	"indexOf":    {[]param{pFind, pAny}, 0, TypeWhole},
	"startsWith": {[]param{pText, pText}, 0, TypeBool},
	"endsWith":   {[]param{pText, pText}, 0, TypeBool},
	"lower":      {[]param{pText}, 0, TypeText},
	"upper":      {[]param{pText}, 0, TypeText},
	"trim":       {[]param{pText}, 0, TypeText},
	"replace":    {[]param{pText, pText, pText}, 0, TypeText},
	"substring":  {[]param{pText, pWhole, pWhole}, 1, TypeText},
	"split":      {[]param{pText, pText}, 0, TypeList},
	"join":       {[]param{pList, pText}, 0, TypeText},
	"json":       {[]param{pText}, 0, TypeAny},
	"toJson":     {[]param{pAny}, 0, TypeText},
	"string":     {[]param{pAny}, 0, TypeText},
	"int":        {[]param{pAny}, 0, TypeWhole},
	"number":     {[]param{pAny}, 0, TypeAny},
	"now":        {nil, 0, TypeWhole},
	"time":       {[]param{pText, pText}, 1, TypeWhole},
	"formatTime": {[]param{pMoment, pText}, 0, TypeText},
	"hour":       {[]param{pMoment, pText}, 0, TypeWhole},
	"minute":     {[]param{pMoment, pText}, 0, TypeWhole},
	"weekday":    {[]param{pMoment, pText}, 0, TypeText},
	"day":        {[]param{pMoment, pText}, 0, TypeWhole},
	"month":      {[]param{pMoment, pText}, 0, TypeWhole},
	"year":       {[]param{pMoment, pText}, 0, TypeWhole},
	"minutes":    {[]param{pNumber}, 0, TypeWhole},
	"hours":      {[]param{pNumber}, 0, TypeWhole},
	"days":       {[]param{pNumber}, 0, TypeWhole},
}

var ordinals = []string{"first", "second", "third"}

func (c checker) call(n *callNode) (Type, error) {
	args := make([]Type, len(n.args))
	for i, a := range n.args {
		t, err := c.check(a)
		if err != nil {
			return TypeAny, err
		}
		args[i] = t
	}
	sig, known := signatures[n.name]
	if !known {
		return TypeAny, nil
	}
	for i, t := range args {
		if i >= len(sig.params) {
			break
		}
		if !sig.params[i].ok(t) {
			return TypeAny, typeErr("%s() needs %s as its %s value, not %s", n.name, sig.params[i].what, ordinals[min(i, len(ordinals)-1)], t.Words())
		}
	}
	// The second value follows the first: text inside text, and the index that suits the container.
	switch n.name {
	case "contains", "indexOf":
		if len(args) == 2 && args[0] == TypeText && !ok(args[1], TypeText) {
			return TypeAny, typeErr("%s() looks for text inside text, but the second value is %s", n.name, args[1].Words())
		}
	case "get":
		if len(args) >= 2 {
			if _, err := indexType(args[0], args[1]); err != nil {
				return TypeAny, typeErr("get(): %s", err.Error())
			}
		}
	}
	if n.name == "get" && len(args) >= 1 && args[0] == TypeText {
		if len(args) == 3 && args[2] != TypeText && args[2] != TypeNull {
			return TypeAny, nil // an absent character yields the fallback's type
		}
		return TypeText, nil
	}
	if n.name == "default" && len(args) == 2 && args[0] == args[1] {
		return args[0], nil
	}
	return sig.result, nil
}
