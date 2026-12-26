package expr

import (
	"encoding/json"
	"unicode/utf8"
)

// ToJSONLimited checks size and depth before encoding/json builds its buffer.
func ToJSONLimited(v any) (string, error) {
	b := jsonBudget{remaining: MaxJSONBytes}
	if err := b.value(v, 0); err != nil {
		return "", err
	}
	return encodeJSON(v)
}

type jsonBudget struct{ remaining int }

func (b *jsonBudget) take(n int) error {
	if n > b.remaining {
		return evalErr("the JSON result is longer than %d bytes", MaxJSONBytes)
	}
	b.remaining -= n
	return nil
}

// Match Encoder.SetEscapeHTML(false), including JSON control escapes and the
// U+2028/U+2029 escapes that encoding/json always emits. No text is copied.
func (b *jsonBudget) text(s string) error {
	if err := b.take(2); err != nil {
		return err
	}
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		s = s[n:]
		size := n
		switch r {
		case '"', '\\', '\b', '\f', '\n', '\r', '\t':
			size = 2
		case '\u2028', '\u2029':
			size = 6
		default:
			if r < 0x20 || (r == utf8.RuneError && n == 1) {
				size = 6
			}
		}
		if err := b.take(size); err != nil {
			return err
		}
	}
	return nil
}

func (b *jsonBudget) value(v any, depth int) error {
	if depth > maxJSONDepth {
		return evalErr("the JSON result is nested more than %d levels deep", maxJSONDepth)
	}
	switch x := v.(type) {
	case string:
		return b.text(x)
	case []any:
		if x == nil {
			return b.take(4)
		}
		if depth >= maxJSONDepth || len(x) > maxListResult {
			return evalErr("list exceeds JSON limits")
		}
		if err := b.take(2 + max(0, len(x)-1)); err != nil {
			return err
		}
		for _, item := range x {
			if err := b.value(item, depth+1); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		if x == nil {
			return b.take(4)
		}
		if depth >= maxJSONDepth || len(x) > maxListResult {
			return evalErr("object exceeds JSON limits")
		}
		if err := b.take(2 + len(x) + max(0, len(x)-1)); err != nil {
			return err
		}
		for key, item := range x {
			if err := b.text(key); err != nil {
				return err
			}
			if err := b.value(item, depth+1); err != nil {
				return err
			}
		}
		return nil
	case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, Decimal, json.Number:
		raw, err := json.Marshal(x)
		if err != nil {
			return evalErr("the result cannot be written as JSON")
		}
		return b.take(len(raw))
	default:
		return evalErr("the result cannot be written as JSON")
	}
}
