package expr

import (
	"math"
	"math/big"
	"strings"
	"testing"
)

func TestConfigurationComputedDecimalsKeepEveryFiniteDigit(t *testing.T) {
	for _, power := range []int{150, 480, 1000} {
		d := Decimal{new(big.Rat).SetFrac(big.NewInt(1), pow10(power))}
		want := "0." + strings.Repeat("0", power-1) + "1"
		if got := d.String(); got != want {
			t.Fatalf("1e-%d lost precision: %q", power, got)
		}
		encoded, err := ToJSONLimited(map[string]any{"value": d})
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := FromJSON(encoded)
		if err != nil {
			t.Fatalf("a computed decimal cannot be read back: %v", err)
		}
		if !equalValues(decoded.(map[string]any)["value"], d) {
			t.Fatal("JSON changed an exact computed decimal")
		}
	}
	for _, tc := range []struct {
		num, den int64
		want     string
	}{{1, 8, "0.125"}, {-1, 125, "-0.008"}, {19, 20, "0.95"}, {3, 2, "1.5"}} {
		if got := (Decimal{new(big.Rat).SetFrac(big.NewInt(tc.num), big.NewInt(tc.den))}).String(); got != tc.want {
			t.Fatalf("finite formatting: %q, want %q", got, tc.want)
		}
	}
	if _, ok := ParseDecimal("0." + strings.Repeat("0", 150) + "1"); ok {
		t.Fatal("source text bound was widened with stored JSON")
	}
	e, err := Parse(strings.TrimSuffix(strings.Repeat(`number("1e-60") * `, 8), " * "))
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.Eval(nil)
	if err != nil || v.(Decimal).String() != "0."+strings.Repeat("0", 479)+"1" {
		t.Fatalf("computed product was rounded: %v %v", v, err)
	}
}

func TestFurtherComputedJSONNumbersKeepTheirExponent(t *testing.T) {
	for _, value := range []float64{1e-100, -1e-100, 1e100, math.SmallestNonzeroFloat64, math.MaxFloat64} {
		encoded, err := ToJSONLimited(map[string]any{"number": value})
		if err != nil {
			t.Fatal(err)
		}
		decoded, err := FromJSON(encoded)
		if err != nil {
			t.Fatalf("valid finite JSON number became unreadable: %v", err)
		}
		d, ok := decoded.(map[string]any)["number"].(Decimal)
		if !ok {
			t.Fatal("expected an exact decimal")
		}
		if f, _ := d.r.Float64(); f != value {
			t.Fatalf("numeric JSON changed value: %g -> %v", value, decoded)
		}
	}
	for _, text := range []string{"1e1025", "1e-1025"} {
		if _, ok := ParseDecimal(text); ok {
			t.Fatal("source exponent bound was widened")
		}
	}
	for _, text := range []string{"1e99999999999999999", "1e4097", "1e-4097"} {
		if _, err := FromJSON(text); err == nil {
			t.Fatal("unbounded JSON exponent was accepted")
		}
	}
}

func TestConfigurationSubstringLengthCannotOverflow(t *testing.T) {
	for _, tc := range []struct {
		start, length int64
		want          string
	}{
		{1, math.MaxInt64, "bc"}, {math.MaxInt64, math.MaxInt64, ""},
		{math.MinInt64, math.MaxInt64, "abc"}, {-1, math.MaxInt64, "c"}, {1, 0, ""},
	} {
		got, err := fnSubstring([]any{"abc", tc.start, tc.length})
		if err != nil || got != tc.want {
			t.Fatalf("start=%d length=%d: %v (%v), want %q", tc.start, tc.length, got, err, tc.want)
		}
	}
	e, err := Parse(`substring("abc", 1, 9223372036854775807)`)
	if err != nil {
		t.Fatal(err)
	}
	if value, err := e.Eval(nil); err != nil || value != "bc" {
		t.Fatalf("runtime overflow: %v %v", value, err)
	}
}

func TestConfigurationTextBuildersEnforceTheirOwnSizeLimit(t *testing.T) {
	private := strings.Repeat("PRIVATE", 150)
	if v, err := fnReplace([]any{strings.Repeat("a", 1024), "a", private}); err == nil || v != nil || strings.Contains(err.Error(), "PRIVATE") {
		t.Fatalf("oversized replacement returned a result or unsafe error: %T %v", v, err)
	}
	items := make([]any, 1024)
	for i := range items {
		items[i] = private
	}
	for _, tc := range []struct {
		items     []any
		separator string
	}{{items, ","}, {[]any{"a", "b"}, strings.Repeat("x", MaxTextBytes)}} {
		if v, err := fnJoin([]any{tc.items, tc.separator}); err == nil || v != nil || strings.Contains(err.Error(), "PRIVATE") {
			t.Fatalf("oversized join returned a result or unsafe error: %T %v", v, err)
		}
	}
	boundary := strings.Repeat("x", MaxTextBytes)
	if v, err := fnReplace([]any{"ab", "ab", boundary}); err != nil || v != boundary {
		t.Fatalf("replacement boundary: %T %v", v, err)
	}
	if v, err := fnJoin([]any{[]any{boundary}, strings.Repeat("unused", MaxTextBytes)}); err != nil || v != boundary {
		t.Fatalf("one-item join boundary: %T %v", v, err)
	}
	if v, err := fnReplace([]any{boundary, "x", ""}); err != nil || v != "" {
		t.Fatalf("shrinking replacement: %v %v", v, err)
	}
}

func TestConfigurationJSONIsBoundedBeforeEncodingAndRemainsReadable(t *testing.T) {
	large := map[string]any{"text": strings.Repeat("p", MaxJSONBytes/2)}
	if out, err := ToJSONLimited([]any{large, large, large}); err == nil || out != "" {
		t.Fatal("amplified JSON was encoded")
	}
	if out, err := ToJSONLimited(strings.Repeat("\x00", MaxJSONBytes/2)); err == nil || out != "" {
		t.Fatal("JSON escaping bypassed the byte limit")
	}
	for _, s := range []string{strings.Repeat("x", MaxJSONBytes-2), strings.Repeat("\u2028", (MaxJSONBytes-2)/6), "<>&\n\t\"\\😀"} {
		got, err := ToJSONLimited(s)
		if err != nil {
			t.Fatal(err)
		}
		want, err := encodeJSON(s)
		if err != nil || got != want {
			t.Fatalf("encoding changed: %q %v", got, err)
		}
		if _, err := FromJSON(got); err != nil {
			t.Fatalf("writer emitted an unreadable value: %v", err)
		}
	}
	var nested any = int64(1)
	for i := 0; i < maxJSONDepth; i++ {
		nested = []any{nested}
	}
	if out, err := ToJSONLimited(nested); err != nil {
		t.Fatalf("allowed depth: %s %v", out, err)
	}
	if out, err := ToJSONLimited([]any{nested}); err == nil || out != "" {
		t.Fatal("writer exceeded the reader's depth limit")
	}
	cycle := map[string]any{}
	cycle["self"] = cycle
	if _, err := ToJSONLimited(cycle); err == nil {
		t.Fatal("cyclic input was encoded")
	}
}
