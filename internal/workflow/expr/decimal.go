package expr

import (
	"math/big"
	"regexp"
	"strconv"
	"strings"
)

// EXP-4. Decimal arithmetic is exact except for division.
type Decimal struct{ r *big.Rat }

const (
	// divisionScale is how many decimal places a quotient keeps.
	divisionScale = 20
	// maxDecimalBits bounds the numerator and denominator, so a loop of multiplications cannot grow without limit.
	maxDecimalBits = 4096
	// maxExponent bounds the power of ten a number written like 1e30 may use.
	maxExponent = 1024
	// maxDecimalText bounds the length of a number written as text.
	maxDecimalText = 120
)

var (
	plainNumber = regexp.MustCompile(`^[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?$`)
	ten         = big.NewInt(10)
)

func pow10(n int) *big.Int { return new(big.Int).Exp(ten, big.NewInt(int64(n)), nil) }

// ParseDecimal reads a plain number written as text (digits, an optional fraction and exponent; no words, hex, NaN or Inf) exactly.
func ParseDecimal(text string) (Decimal, bool) {
	return parseDecimal(text, maxDecimalText, maxExponent)
}

func parseDecimal(text string, textLimit, exponentLimit int) (Decimal, bool) {
	t := strings.TrimSpace(text)
	if len(t) > textLimit || !plainNumber.MatchString(t) {
		return Decimal{}, false
	}
	if i := strings.IndexAny(t, "eE"); i >= 0 {
		exp := strings.TrimLeft(t[i+1:], "+-")
		exp = strings.TrimLeft(exp, "0")
		if exp == "" {
			exp = "0"
		}
		magnitude, err := strconv.ParseUint(exp, 10, 32)
		if err != nil || magnitude > uint64(exponentLimit) {
			return Decimal{}, false
		}
	}
	r, ok := new(big.Rat).SetString(t)
	if !ok || tooBig(r) {
		return Decimal{}, false
	}
	return Decimal{r}, true
}

func tooBig(r *big.Rat) bool {
	return r.Num().BitLen() > maxDecimalBits || r.Denom().BitLen() > maxDecimalBits
}

// newDecimal wraps a result, refusing one that has grown beyond what is allowed.
func newDecimal(r *big.Rat) (Decimal, error) {
	if tooBig(r) {
		return Decimal{}, evalErr("a number is outside the allowed range")
	}
	return Decimal{r}, nil
}

// String is the number written without a trailing zero or an exponent: 22.5, 0.3, 45.
func (d Decimal) String() string {
	if d.r == nil {
		return "0"
	}
	places, finite := d.r.FloatPrec()
	if !finite {
		places = divisionScale
	}
	return d.r.FloatString(places)
}

// MarshalJSON writes the number as a JSON number with every digit.
func (d Decimal) MarshalJSON() ([]byte, error) { return []byte(d.String()), nil }

// IsWhole reports whether the value has no fraction, and its value when it also fits in a whole number.
func (d Decimal) IsWhole() (int64, bool) {
	if !d.r.IsInt() || !d.r.Num().IsInt64() {
		return 0, false
	}
	return d.r.Num().Int64(), true
}

// Truncated is the whole number part, dropping the fraction toward zero; ok is false when it does not fit in a whole number.
func (d Decimal) Truncated() (int64, bool) {
	q := new(big.Int).Quo(d.r.Num(), d.r.Denom())
	if !q.IsInt64() {
		return 0, false
	}
	return q.Int64(), true
}

// ratOf is the exact value of a whole number or a Decimal; ok is false for anything else.
func ratOf(v any) (*big.Rat, bool) {
	switch n := v.(type) {
	case int64:
		return new(big.Rat).SetInt64(n), true
	case Decimal:
		return n.r, true
	}
	return nil, false
}

// roundScale rounds r to scale decimal places, half away from zero.
func roundScale(r *big.Rat, scale int) *big.Rat {
	p := pow10(scale)
	n := new(big.Int).Mul(r.Num(), p)
	neg := n.Sign() < 0
	n.Abs(n)
	d := r.Denom()
	n.Lsh(n, 1)
	n.Add(n, d)
	q := n.Quo(n, new(big.Int).Lsh(d, 1))
	if neg {
		q.Neg(q)
	}
	return new(big.Rat).SetFrac(q, p)
}
