package expr

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
)

type builtin struct {
	min, max int
	fn       func(args []any) (any, error)
}

type arity struct{ min, max int }

// functionArity is how many arguments a function takes, and whether it exists.
func functionArity(name string) (arity, bool) {
	if b, ok := builtins[name]; ok {
		return arity{b.min, b.max}, true
	}
	if b, ok := envBuiltins[name]; ok {
		return arity{b.min, b.max}, true
	}
	return arity{}, false
}

const (
	// MaxJSONBytes bounds stored JSON values that the expression reader can consume.
	MaxJSONBytes = 64 * 1024
	maxJSONDepth = 20
)

var builtins map[string]builtin

func init() {
	builtins = map[string]builtin{
		// --- size and membership ---
		"length":   {1, 1, fnLength},   // length(text | list | key/value list)
		"contains": {2, 2, fnContains}, // contains(text, part) | contains(list, item) | contains(key/value list, key)
		"has":      {2, 2, fnHas},      // has(list, item) | has(key/value list, key): is it in there?
		"isSet":    {1, 1, fnIsSet},    // isSet(x): false for an unset variable or null
		"default":  {2, 2, fnDefault},  // default(x, fallback)
		// --- lists and key/value lists ---
		"get":     {2, 3, fnGet},     // get(list, position[, fallback]) | get(key/value list, key[, fallback]); a negative position counts from the end
		"keys":    {1, 1, fnKeys},    // keys(key/value list): the keys, sorted
		"values":  {1, 1, fnValues},  // values(key/value list): the values, in key order
		"indexOf": {2, 2, fnIndexOf}, // indexOf(text, part) | indexOf(list, item): position, or -1
		// --- text ---
		"startsWith": {2, 2, fnStartsWith},
		"endsWith":   {2, 2, fnEndsWith},
		"lower":      {1, 1, fnLower},
		"upper":      {1, 1, fnUpper},
		"trim":       {1, 1, fnTrim},
		"replace":    {3, 3, fnReplace},   // replace(text, old, new)
		"substring":  {2, 3, fnSubstring}, // substring(text, start[, length])
		"split":      {2, 2, fnSplit},     // split(text, separator): a list of text
		"join":       {2, 2, fnJoin},      // join(list, separator): text
		// --- conversion ---
		"json":   {1, 1, fnJSON},   // json(text): decode JSON text; null if it is not valid JSON
		"toJson": {1, 1, fnToJSON}, // toJson(x): JSON text
		"string": {1, 1, fnString},
		"int":    {1, 1, fnInt},    // int(x): whole number from text or a decimal; null if it is not a number
		"number": {1, 1, fnNumber}, // number(x): the number written in text (decimals kept); null if it is not a number
	}
}

func text(v any, what string) (string, error) {
	switch s := v.(type) {
	case string:
		return s, nil
	case unsetType, nil:
		return "", nil
	}
	return "", evalErr("%s must be text, not %s", what, typeName(v))
}

func fnLength(a []any) (any, error) {
	switch v := a[0].(type) {
	case string:
		return int64(len([]rune(v))), nil
	case []any:
		return int64(len(v)), nil
	case map[string]any:
		return int64(len(v)), nil
	case unsetType, nil:
		return int64(0), nil
	}
	return nil, evalErr("needs text, a list or a key/value list, not %s", typeName(a[0]))
}

func fnContains(a []any) (any, error) {
	switch c := a[0].(type) {
	case string:
		part, err := text(a[1], "the second value")
		if err != nil {
			return nil, err
		}
		return strings.Contains(c, part), nil
	case []any:
		for _, it := range c {
			if equalValues(it, a[1]) {
				return true, nil
			}
		}
		return false, nil
	case map[string]any:
		k, ok := a[1].(string)
		if !ok {
			return false, nil
		}
		_, found := c[k]
		return found, nil
	case unsetType, nil:
		return false, nil
	}
	return nil, evalErr("needs text, a list or a key/value list, not %s", typeName(a[0]))
}

func fnHas(a []any) (any, error) {
	switch a[0].(type) {
	case []any, map[string]any, unsetType, nil:
		return fnContains(a)
	}
	return nil, evalErr("needs a list or a key/value list, not %s (use contains() to look inside text)", typeName(a[0]))
}

func fnIsSet(a []any) (any, error) { return !isNothing(a[0]), nil }

func fnDefault(a []any) (any, error) {
	if isNothing(a[0]) {
		if isUnset(a[1]) {
			return nil, nil
		}
		return a[1], nil
	}
	return a[0], nil
}

func fnGet(a []any) (any, error) {
	v, err := index(a[0], a[1])
	if err != nil {
		return nil, err
	}
	if v == nil && len(a) == 3 {
		if isUnset(a[2]) {
			return nil, nil
		}
		return a[2], nil
	}
	return v, nil
}

func fnKeys(a []any) (any, error) {
	switch m := a[0].(type) {
	case map[string]any:
		out := make([]any, 0, len(m))
		for _, k := range sortedKeys(m) {
			out = append(out, k)
		}
		return out, nil
	case unsetType, nil:
		return []any{}, nil
	}
	return nil, evalErr("needs a key/value list, not %s", typeName(a[0]))
}

func fnValues(a []any) (any, error) {
	switch m := a[0].(type) {
	case map[string]any:
		out := make([]any, 0, len(m))
		for _, k := range sortedKeys(m) {
			out = append(out, m[k])
		}
		return out, nil
	case unsetType, nil:
		return []any{}, nil
	}
	return nil, evalErr("needs a key/value list, not %s", typeName(a[0]))
}

func fnIndexOf(a []any) (any, error) {
	switch c := a[0].(type) {
	case string:
		part, err := text(a[1], "the second value")
		if err != nil {
			return nil, err
		}
		i := strings.Index(c, part)
		if i < 0 {
			return int64(-1), nil
		}
		return int64(len([]rune(c[:i]))), nil
	case []any:
		for i, it := range c {
			if equalValues(it, a[1]) {
				return int64(i), nil
			}
		}
		return int64(-1), nil
	case unsetType, nil:
		return int64(-1), nil
	}
	return nil, evalErr("needs text or a list, not %s", typeName(a[0]))
}

func twoTexts(a []any) (string, string, error) {
	s, err := text(a[0], "the first value")
	if err != nil {
		return "", "", err
	}
	t, err := text(a[1], "the second value")
	return s, t, err
}

func fnStartsWith(a []any) (any, error) {
	s, p, err := twoTexts(a)
	return strings.HasPrefix(s, p), err
}

func fnEndsWith(a []any) (any, error) {
	s, p, err := twoTexts(a)
	return strings.HasSuffix(s, p), err
}

func fnLower(a []any) (any, error) {
	s, err := text(a[0], "the value")
	return strings.ToLower(s), err
}

func fnUpper(a []any) (any, error) {
	s, err := text(a[0], "the value")
	return strings.ToUpper(s), err
}

func fnTrim(a []any) (any, error) {
	s, err := text(a[0], "the value")
	return strings.TrimSpace(s), err
}

func fnReplace(a []any) (any, error) {
	s, err := text(a[0], "the first value")
	if err != nil {
		return nil, err
	}
	old, err := text(a[1], "the second value")
	if err != nil {
		return nil, err
	}
	repl, err := text(a[2], "the third value")
	if err != nil {
		return nil, err
	}
	if old == "" {
		return nil, evalErr("the text to replace cannot be empty")
	}
	if len(s) > maxStringResult {
		return nil, evalErr("a text is longer than %d characters", maxStringResult)
	}
	// Check expansion before ReplaceAll allocates it. Small allowed inputs
	// can otherwise multiply into gigabytes before evaluator.checkSize runs.
	if growth := len(repl) - len(old); growth > 0 && strings.Count(s, old) > (maxStringResult-len(s))/growth {
		return nil, evalErr("a text result is longer than %d characters", maxStringResult)
	}
	return strings.ReplaceAll(s, old, repl), nil
}

func fnSubstring(a []any) (any, error) {
	s, err := text(a[0], "the first value")
	if err != nil {
		return nil, err
	}
	start, ok := a[1].(int64)
	if !ok {
		return nil, evalErr("the start must be a whole number, not %s", typeName(a[1]))
	}
	r := []rune(s)
	if start < 0 {
		start += int64(len(r))
	}
	if start < 0 {
		start = 0
	}
	if start > int64(len(r)) {
		start = int64(len(r))
	}
	end := int64(len(r))
	if len(a) == 3 {
		n, ok := a[2].(int64)
		if !ok || n < 0 {
			return nil, evalErr("the length must be a whole number of zero or more")
		}
		// start is clamped into [0,end]; compare remaining length before
		// adding an arbitrary int64 length supplied by the workflow.
		if n < end-start {
			end = start + n
		}
	}
	return string(r[start:end]), nil
}

func fnSplit(a []any) (any, error) {
	s, sep, err := twoTexts(a)
	if err != nil {
		return nil, err
	}
	if sep == "" {
		return nil, evalErr("the separator cannot be empty")
	}
	if strings.Count(s, sep) >= maxListResult {
		return nil, evalErr("a list result has more than %d items", maxListResult)
	}
	parts := strings.Split(s, sep)
	out := make([]any, len(parts))
	for i, p := range parts {
		out[i] = p
	}
	return out, nil
}

func fnJoin(a []any) (any, error) {
	l, ok := a[0].([]any)
	if !ok {
		if isNothing(a[0]) {
			return "", nil
		}
		return nil, evalErr("needs a list, not %s", typeName(a[0]))
	}
	sep, err := text(a[1], "the separator")
	if err != nil {
		return nil, err
	}
	parts := make([]string, len(l))
	size := 0
	for i, it := range l {
		switch it.(type) {
		case []any, map[string]any:
			return nil, evalErr("a list inside the list cannot be joined; use toJson() on it first")
		}
		parts[i] = scalarText(it)
		if i > 0 {
			if len(sep) > maxStringResult-size {
				return nil, evalErr("a text result is longer than %d characters", maxStringResult)
			}
			size += len(sep)
		}
		if len(parts[i]) > maxStringResult-size {
			return nil, evalErr("a text result is longer than %d characters", maxStringResult)
		}
		size += len(parts[i])
	}
	return strings.Join(parts, sep), nil
}

func fnJSON(a []any) (any, error) {
	s, ok := a[0].(string)
	if !ok {
		if isNothing(a[0]) {
			return nil, nil
		}
		return nil, evalErr("needs text, not %s", typeName(a[0]))
	}
	v, err := FromJSON(s)
	if err != nil {
		return nil, nil // not JSON: null, so a Flow can test isSet(json(x)) without a failure
	}
	return v, nil
}

func fnToJSON(a []any) (any, error) {
	if isUnset(a[0]) {
		return "null", nil
	}
	s, err := ToJSONLimited(a[0])
	if err != nil {
		return nil, evalErr("this value cannot be written as JSON")
	}
	return s, nil
}

func fnString(a []any) (any, error) {
	switch a[0].(type) {
	case []any, map[string]any:
		return fnToJSON(a)
	}
	return scalarText(a[0]), nil
}

// fnNumber reads a number from text EXACTLY and WITHOUT dropping the decimals (int() truncates; there is no binary floating point, so 0.1 + 0.2 is 0.3). A web request stores a decimal such as 22.5 as its text because a
// variable has no decimal kind; number(price) turns it back into a number for arithmetic and comparisons.
func fnNumber(a []any) (any, error) {
	switch v := a[0].(type) {
	case int64, Decimal:
		return v, nil
	case bool:
		if v {
			return int64(1), nil
		}
		return int64(0), nil
	case string:
		s := strings.TrimSpace(v)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, nil
		}
		if d, ok := ParseDecimal(s); ok {
			return d, nil
		}
		return nil, nil
	case unsetType:
		return int64(0), nil
	}
	return nil, nil
}

func fnInt(a []any) (any, error) {
	switch v := a[0].(type) {
	case int64:
		return v, nil
	case Decimal:
		if n, ok := v.Truncated(); ok {
			return n, nil
		}
		return nil, nil
	case bool:
		if v {
			return int64(1), nil
		}
		return int64(0), nil
	case string:
		s := strings.TrimSpace(v)
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			return n, nil
		}
		if d, ok := ParseDecimal(s); ok {
			if n, ok := d.Truncated(); ok {
				return n, nil
			}
		}
		return nil, nil
	case unsetType:
		return int64(0), nil
	}
	return nil, nil
}

// scalarText is the text of a number, true/false or text; null and unset are empty.
func scalarText(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case int64:
		return strconv.FormatInt(s, 10)
	case Decimal:
		return s.String()
	case bool:
		return strconv.FormatBool(s)
	}
	return ""
}

// encodeJSON writes a value as compact JSON with the keys of every key/value list in sorted order, so the same data always
// gives the same text.
func encodeJSON(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}

// FromJSON decodes JSON text into a value: numbers become whole numbers when they are whole and decimals otherwise. It
// accepts exactly one JSON value, at most 64 KB and nested at most 20 deep.
func FromJSON(s string) (any, error) {
	if len(s) > MaxJSONBytes {
		return nil, evalErr("the JSON is longer than %d characters", MaxJSONBytes)
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()

	v, ok := readJSON(dec, 0)
	if !ok {
		return nil, evalErr("invalid JSON or value exceeds input limits")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, evalErr("not valid JSON: more than one value")
	}
	return v, nil
}

// EXP-3. Stop at the depth/size limit while reading, before allocating an
// arbitrarily deep tree or normalizing its numbers. Duplicate keys are
// ambiguous even if their spellings differ only by JSON escapes.
func readJSON(dec *json.Decoder, depth int) (any, bool) {
	if depth > maxJSONDepth {
		return nil, false
	}
	token, err := dec.Token()
	if err != nil {
		return nil, false
	}
	switch x := token.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i, true
		}
		// The exact stored spelling may be longer than a source literal.
		return parseDecimal(x.String(), maxDecimalBits+4, maxDecimalBits)
	case json.Delim:
		if depth == maxJSONDepth {
			return nil, false
		}
		switch x {
		case '[':
			items := []any{}
			for dec.More() {
				if len(items) >= maxListResult {
					return nil, false
				}
				value, ok := readJSON(dec, depth+1)
				if !ok {
					return nil, false
				}
				items = append(items, value)
			}
			end, err := dec.Token()
			return items, err == nil && end == json.Delim(']')
		case '{':
			fields := map[string]any{}
			for dec.More() {
				k, err := dec.Token()
				key, ok := k.(string)
				if !ok || err != nil || len(fields) >= maxListResult {
					return nil, false
				}
				if _, duplicate := fields[key]; duplicate {
					return nil, false
				}
				value, ok := readJSON(dec, depth+1)
				if !ok {
					return nil, false
				}
				fields[key] = value
			}
			end, err := dec.Token()
			return fields, err == nil && end == json.Delim('}')
		default:
			return nil, false
		}
	}
	return token, true
}
