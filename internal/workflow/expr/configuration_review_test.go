package expr

import (
	"strings"
	"testing"
)

func TestReviewTimeZoneErrorsNeverIncludeVariableValues(t *testing.T) {
	e, err := Parse(`hour(0, zone)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.Eval(func(string) (any, bool) { return "PRIVATE_CUSTOMER_VALUE", true })
	if err == nil || strings.Contains(err.Error(), "PRIVATE_CUSTOMER_VALUE") {
		t.Fatalf("unsafe error: %v", err)
	}
}

func TestReviewTextGetWithDifferentFallbackHasUnknownType(t *testing.T) {
	e, err := Parse(`get("abc", 10, false)`)
	if err != nil {
		t.Fatal(err)
	}
	typ, err := e.Check(nil)
	if err != nil || typ != TypeAny {
		t.Fatalf("a boolean fallback cannot be inferred as text: %v %v", typ, err)
	}
	value, err := e.Eval(nil)
	if err != nil || value != false {
		t.Fatalf("the actual fallback is boolean: %v %v", value, err)
	}
}
