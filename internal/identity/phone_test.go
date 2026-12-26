package identity

import (
	"strings"
	"testing"
)

func TestPhoneRequestBoundToGeneration(t *testing.T) {
	holder := strings.Repeat("a", 64)
	generation := "e772dc60-c34a-4e82-ac3a-988c75e96f1f"
	for _, item := range []struct {
		op       string
		expected string
	}{
		{"status", ""}, {"acquire", ""}, {"renew", generation}, {"release", generation}, {"takeover", generation},
	} {
		request := PhoneRequest{Action: item.op, Holder: holder, Generation: item.expected}
		if !request.valid() {
			t.Errorf("%s rejected", item.op)
		}
		for _, bad := range []string{"", strings.ToUpper(holder), holder[1:], holder + "a", strings.Repeat("z", 64)} {
			request.Holder = bad
			if request.valid() {
				t.Errorf("%s accepted invalid holder", item.op)
			}
		}
		request.Holder = holder
		request.Generation = generation
		if item.expected != "" {
			request.Generation = ""
		}
		if request.valid() {
			t.Errorf("%s accepted wrong generation requirement", item.op)
		}
		request.Generation = "invalid"
		if request.valid() {
			t.Errorf("%s accepted malformed generation", item.op)
		}
	}
	if (PhoneRequest{Action: "force", Holder: holder}).valid() {
		t.Fatal("arbitrary operation accepted")
	}
}
