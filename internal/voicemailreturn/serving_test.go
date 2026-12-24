package voicemailreturn

import (
	"encoding/json"
	"testing"
	"time"

	"projectpoutinev2/internal/wirejson"
)

func TestReturnWireContract(t *testing.T) {
	const a = "0a333333-3333-4333-8333-333333333333"
	const b = "0b333333-3333-4333-8333-333333333333"
	e := Exchange{Binding: a, Observation: b, Attempt: a, RecipientLeg: b, Result: "waiting"}
	p := Permit{Attempt: a, RecipientLeg: b, Recipient: a, State: "waiting", Deadline: time.Now().UTC()}
	raw, _ := json.Marshal(e)
	var got Exchange
	if !wirejson.Decode(raw, &got) || got != e || !got.Valid() {
		t.Fatal("exchange rejected")
	}
	raw, _ = json.Marshal(p)
	var permitted Permit
	if !wirejson.Decode(raw, &permitted) || permitted != p {
		t.Fatal("permit rejected")
	}
}
