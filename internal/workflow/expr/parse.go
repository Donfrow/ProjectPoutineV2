// Package expr implements EXP-1 through EXP-5 for digital workflow conditions
// and computed assignments. Expressions are side-effect free. The editor and
// server parsers share testdata/syntax_vectors.json.
//
// The grammar (lowest to highest precedence):
//
//	||   &&   == !=   < <= > >=   + -   * / %   unary ! - +   postfix [index] and name(args)
//
// Literals: 12, 3.5, "text" (a backslash only escapes \" and \\; any other backslash is kept as written), true, false, null,
// lists [1, "a"] and key/value lists {"k": 1}. A bare name is a workflow variable. Names may contain letters, digits,
// underscore, and '.' or '-' BETWEEN word characters (system.caller_ani, my-var), so write a space around a minus
// ("a - b") when you mean subtraction. A variable whose name has spaces or other punctuation is written between backticks:
// `my var`, `order-total`.
package expr

import (
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Limits keep one expression cheap to parse and to run.
const (
	MaxSourceLength = 2000
	maxNodes        = 400
	maxDepth        = 40
)

type tokKind int

const (
	tEOF tokKind = iota
	tNumber
	tString
	tIdent
	tOp // punctuation and operators
)

type token struct {
	kind       tokKind
	text       string // number digits, string CONTENT (escapes resolved), ident name, or operator
	start, end int    // byte offsets in the source, [start,end)
	quoted     bool   // an identifier written between backticks: always a variable, never a keyword or a function
}

// SyntaxError is a problem in the text of an expression, with the byte position it was found at.
type SyntaxError struct {
	Pos int
	Msg string
}

func (e *SyntaxError) Error() string { return fmt.Sprintf("%s (at character %d)", e.Msg, e.Pos+1) }

func isIdentStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isWordChar(c byte) bool { return isIdentStart(c) || (c >= '0' && c <= '9') }

func lex(src string) ([]token, error) {
	var toks []token
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c >= '0' && c <= '9':
			j := i
			for j < len(src) && src[j] >= '0' && src[j] <= '9' {
				j++
			}
			if j+1 < len(src) && src[j] == '.' && src[j+1] >= '0' && src[j+1] <= '9' {
				j++
				for j < len(src) && src[j] >= '0' && src[j] <= '9' {
					j++
				}
			}
			if j < len(src) && isWordChar(src[j]) {
				return nil, &SyntaxError{i, "a number is followed by letters"}
			}
			toks = append(toks, token{tNumber, src[i:j], i, j, false})
			i = j
		case c == '"':
			j := i + 1
			var b strings.Builder
			closed := false
			for j < len(src) {
				ch := src[j]
				if ch == '\\' && j+1 < len(src) && (src[j+1] == '"' || src[j+1] == '\\') {
					b.WriteByte(src[j+1])
					j += 2
					continue
				}
				if ch == '"' {
					closed = true
					j++
					break
				}
				b.WriteByte(ch)
				j++
			}
			if !closed {
				return nil, &SyntaxError{i, "a quoted text is not closed"}
			}
			toks = append(toks, token{tString, b.String(), i, j, false})
			i = j
		case c == '`':
			j := i + 1
			for j < len(src) && src[j] != '`' && src[j] != '\n' {
				j++
			}
			if j >= len(src) || src[j] != '`' {
				return nil, &SyntaxError{i, "a quoted name is not closed (write it between two backticks)"}
			}
			if j == i+1 {
				return nil, &SyntaxError{i, "a quoted name is empty"}
			}
			toks = append(toks, token{kind: tIdent, text: src[i+1 : j], start: i, end: j + 1, quoted: true})
			i = j + 1
		case isIdentStart(c):
			j := i + 1
			for j < len(src) {
				if isWordChar(src[j]) {
					j++
					continue
				}
				if (src[j] == '.' || src[j] == '-') && j+1 < len(src) && isWordChar(src[j+1]) {
					j += 2
					continue
				}
				break
			}
			toks = append(toks, token{tIdent, src[i:j], i, j, false})
			i = j
		default:
			two := ""
			if i+1 < len(src) {
				two = src[i : i+2]
			}
			switch two {
			case "==", "!=", "<=", ">=", "&&", "||":
				toks = append(toks, token{tOp, two, i, i + 2, false})
				i += 2
				continue
			}
			switch c {
			case '<', '>', '!', '+', '-', '*', '/', '%', '(', ')', '[', ']', '{', '}', ',', ':':
				toks = append(toks, token{tOp, string(c), i, i + 1, false})
				i++
			case '=':
				return nil, &SyntaxError{i, `use "==" to compare (a single "=" does not assign)`}
			case '&', '|':
				return nil, &SyntaxError{i, fmt.Sprintf("use %q to combine tests", string(c)+string(c))}
			default:
				return nil, &SyntaxError{i, "unexpected character"}
			}
		}
	}
	toks = append(toks, token{tEOF, "", len(src), len(src), false})
	return toks, nil
}

// --- syntax tree ---

type node interface{}

type litNode struct{ v any } // nil, bool, int64, Decimal or string
type identNode struct {
	name string
}
type unaryNode struct {
	op string
	x  node
}
type binaryNode struct {
	op   string
	l, r node
}
type indexNode struct{ x, i node }
type callNode struct {
	name string
	args []node
}
type listNode struct{ items []node }
type mapNode struct{ keys, vals []node }

// Expr is a parsed expression.
type Expr struct {
	usesClock bool
	variables []string
	root      node
}

// UsesClock includes calls in unevaluated branches and nested structures.
func (e *Expr) UsesClock() bool { return e.usesClock }

type parser struct {
	toks      []token
	pos       int
	nodes     int
	depth     int
	usesClock bool
}

func (p *parser) peek() token { return p.toks[p.pos] }
func (p *parser) next() token {
	t := p.toks[p.pos]
	if t.kind != tEOF {
		p.pos++
	}
	return t
}
func (p *parser) isOp(s string) bool              { t := p.peek(); return t.kind == tOp && t.text == s }
func (p *parser) errAt(t token, msg string) error { return &SyntaxError{t.start, msg} }
func (p *parser) expectOp(s string) error {
	if !p.isOp(s) {
		t := p.peek()
		if t.kind == tEOF {
			return p.errAt(t, fmt.Sprintf("expected %q but the expression ends", s))
		}
		return p.errAt(t, fmt.Sprintf("expected %q", s))
	}
	p.next()
	return nil
}
func (p *parser) count() error {
	p.nodes++
	if p.nodes > maxNodes {
		return &SyntaxError{p.peek().start, "the expression is too long to evaluate"}
	}
	return nil
}

// Parse reads an expression. Besides the grammar it checks what can be checked without running it: function names and
// argument counts.
func Parse(src string) (*Expr, error) {
	if strings.TrimSpace(src) == "" {
		return nil, &SyntaxError{0, "the expression is empty"}
	}
	if len(src) > utf8.UTFMax*MaxSourceLength || utf8.RuneCountInString(src) > MaxSourceLength {
		return nil, &SyntaxError{MaxSourceLength, fmt.Sprintf("the expression is longer than %d characters", MaxSourceLength)}
	}
	toks, err := lex(src)
	if err != nil {
		return nil, err
	}
	p := &parser{toks: toks}
	root, err := p.parseBinary(1)
	if err != nil {
		return nil, err
	}
	if t := p.peek(); t.kind != tEOF {
		return nil, p.errAt(t, "unexpected "+describe(t))
	}
	e := &Expr{usesClock: p.usesClock, root: root}
	if !e.analyze() {
		return nil, &SyntaxError{0, "the expression is nested too deeply"}
	}
	return e, nil
}

func describe(t token) string {
	switch t.kind {
	case tEOF:
		return "end of the expression"
	case tNumber:
		return "number"
	case tString:
		return "text"
	case tIdent:
		return "name"
	}
	return strconv.Quote(t.text)
}

var binaryPrec = map[string]int{
	"||": 1, "&&": 2, "==": 3, "!=": 3, "<": 4, "<=": 4, ">": 4, ">=": 4, "+": 5, "-": 5, "*": 6, "/": 6, "%": 6,
}

func (p *parser) parseBinary(minPrec int) (node, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxDepth {
		return nil, &SyntaxError{p.peek().start, "the expression is nested too deeply"}
	}
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for {
		t := p.peek()
		prec, ok := binaryPrec[t.text]
		if t.kind != tOp || !ok || prec < minPrec {
			return left, nil
		}
		p.next()
		right, err := p.parseBinary(prec + 1)
		if err != nil {
			return nil, err
		}
		if err := p.count(); err != nil {
			return nil, err
		}
		left = &binaryNode{op: t.text, l: left, r: right}
	}
}

func (p *parser) parseUnary() (node, error) {
	t := p.peek()
	if t.kind == tOp && (t.text == "!" || t.text == "-" || t.text == "+") {
		p.next()
		// A sign directly before a number is part of the number, so -3 is the literal -3 (and the smallest int64 is writable).
		if n := p.peek(); (t.text == "-" || t.text == "+") && n.kind == tNumber && n.start == t.end {
			p.next()
			lit, err := numberLiteral(n, t.text == "-")
			if err != nil {
				return nil, err
			}
			if err := p.count(); err != nil {
				return nil, err
			}
			return p.parsePostfix(&litNode{lit})
		}
		if p.depth >= maxDepth {
			return nil, p.errAt(t, "the expression is nested too deeply")
		}
		p.depth++
		x, err := p.parseUnary()
		p.depth--
		if err != nil {
			return nil, err
		}
		if err := p.count(); err != nil {
			return nil, err
		}
		return &unaryNode{op: t.text, x: x}, nil
	}
	prim, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	return p.parsePostfix(prim)
}

func numberLiteral(t token, negative bool) (any, error) {
	txt := t.text
	if negative {
		txt = "-" + txt
	}
	if strings.Contains(txt, ".") {
		d, ok := ParseDecimal(txt)
		if !ok {
			return nil, &SyntaxError{t.start, "this number is too large"}
		}
		return d, nil
	}
	n, err := strconv.ParseInt(txt, 10, 64)
	if err != nil {
		return nil, &SyntaxError{t.start, "this whole number is outside the allowed range"}
	}
	return n, nil
}

func (p *parser) parsePostfix(x node) (node, error) {
	for p.isOp("[") {
		p.next()
		idx, err := p.parseBinary(1)
		if err != nil {
			return nil, err
		}
		if err := p.expectOp("]"); err != nil {
			return nil, err
		}
		if err := p.count(); err != nil {
			return nil, err
		}
		x = &indexNode{x: x, i: idx}
	}
	return x, nil
}

func (p *parser) parsePrimary() (node, error) {
	t := p.next()
	if err := p.count(); err != nil {
		return nil, err
	}
	switch t.kind {
	case tNumber:
		lit, err := numberLiteral(t, false)
		if err != nil {
			return nil, err
		}
		return &litNode{lit}, nil
	case tString:
		return &litNode{t.text}, nil
	case tIdent:
		if !t.quoted {
			switch t.text {
			case "true":
				return &litNode{true}, nil
			case "false":
				return &litNode{false}, nil
			case "null":
				return &litNode{nil}, nil
			}
		}
		if p.isOp("(") {
			if t.quoted {
				return nil, p.errAt(t, "a quoted name is a variable and cannot be called like a function")
			}
			return p.parseCall(t)
		}
		return &identNode{name: t.text}, nil
	case tOp:
		switch t.text {
		case "(":
			inner, err := p.parseBinary(1)
			if err != nil {
				return nil, err
			}
			if err := p.expectOp(")"); err != nil {
				return nil, err
			}
			return inner, nil
		case "[":
			l := &listNode{}
			for !p.isOp("]") {
				if len(l.items) > 0 {
					if err := p.expectOp(","); err != nil {
						return nil, err
					}
				}
				item, err := p.parseBinary(1)
				if err != nil {
					return nil, err
				}
				l.items = append(l.items, item)
			}
			p.next()
			return l, nil
		case "{":
			m := &mapNode{}
			for !p.isOp("}") {
				if len(m.keys) > 0 {
					if err := p.expectOp(","); err != nil {
						return nil, err
					}
				}
				k, err := p.parseBinary(1)
				if err != nil {
					return nil, err
				}
				if err := p.expectOp(":"); err != nil {
					return nil, err
				}
				v, err := p.parseBinary(1)
				if err != nil {
					return nil, err
				}
				m.keys, m.vals = append(m.keys, k), append(m.vals, v)
			}
			p.next()
			return m, nil
		}
	}
	return nil, p.errAt(t, "unexpected "+describe(t))
}

func (p *parser) parseCall(name token) (node, error) {
	if name.text == "now" {
		p.usesClock = true
	}
	fn, ok := functionArity(name.text)
	if !ok {
		return nil, p.errAt(name, "unknown function")
	}
	p.next() // (
	call := &callNode{name: name.text}
	for !p.isOp(")") {
		if len(call.args) > 0 {
			if err := p.expectOp(","); err != nil {
				return nil, err
			}
		}
		a, err := p.parseBinary(1)
		if err != nil {
			return nil, err
		}
		call.args = append(call.args, a)
	}
	p.next()
	if len(call.args) < fn.min || len(call.args) > fn.max {
		want := fmt.Sprint(fn.min)
		if fn.max != fn.min {
			want = fmt.Sprintf("%d to %d", fn.min, fn.max)
		}
		return nil, p.errAt(name, fmt.Sprintf("%s() takes %s argument(s), not %d", name.text, want, len(call.args)))
	}
	return call, nil
}
