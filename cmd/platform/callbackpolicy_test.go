package main

import (
	"projectpoutinev2/internal/wirejson"
	"slices"
	"strings"
	"testing"
)

func TestCallbackPolicyEffectiveReasons(t *testing.T) {
	const a = "1f5f4113-0bf6-4590-a7f7-84b167e30cc1"
	const b = "1f5f4113-0bf6-4590-a7f7-84b167e30cc2"
	const l = "1f5f4113-0bf6-4590-a7f7-84b167e30cc3"
	p := pausePolicy{
		Reasons: []pauseReason{{ID: a, Name: "First"}, {ID: b, Name: "Second"}},
		Lists:   []pauseList{{ID: l, Name: "List", Reasons: []string{b, a}}},
		Queues:  []pauseQueue{{Queue: "queue", Lists: []string{l}, Reasons: []string{a}, AllowText: true, AllowNote: true}}, Notes: []string{"agent"}, Times: []string{"agent"}}
	valid := func() bool { return p.valid(p, map[string]bool{"agent": true}, map[string]bool{"queue": true}) }
	if !valid() {
		t.Fatal("valid registration denied")
	}
	var options callbackCallLaterOptions
	p.options("queue", "agent", &options)
	if !slices.Equal(options.Reasons, []pauseChoice{{b, "Second"}, {a, "First"}}) || !options.AllowNote || options.AllowTime || options.AllowText {
		t.Fatal("order or authorization mismatch")
	}
	p.Reasons[1].Name = "FIRST"
	if valid() {
		t.Fatal("duplicate active reason accepted")
	}
	p.Reasons[1].Deleted = true
	if !valid() {
		t.Fatal("soft delete rejected")
	}
	p.options("queue", "agent", &options)
	if !slices.Equal(options.Reasons, []pauseChoice{{a, "First"}}) {
		t.Fatal("deleted reason is selectable")
	}
	p.Queues[0].Reasons = []string{"foreign"}
	if valid() {
		t.Fatal("unknown reason accepted")
	}
}
func TestCallbackPolicyRequest(t *testing.T) {
	o := callbackCallLaterOptions{Reasons: []pauseChoice{{"id", "label"}}, AllowText: true, AllowNote: true}
	var i callbackManualDeferralRequest
	if !wirejson.Decode([]byte(`{"reasonId":"id","note":"hello","delayMinutes":12}`), &i) {
		t.Fatal("canonical payload rejected")
	}
	if _, _, err := i.reason(o); err != errAccess {
		t.Fatal("custom time bypass")
	}
	i.DelayMinutes = nil
	if kind, name, err := i.reason(o); err != nil || kind != "registry" || name != "label" {
		t.Fatal("snapshot missing")
	}
	for _, bad := range []callbackManualDeferralRequest{
		{}, {ReasonCode: "callback_unreachable"}, {ReasonCode: "callback_platform_fault"}, {ReasonID: "foreign"},
		{ReasonID: "id", FreeText: "both"}, {FreeText: "bad\nline"}, {FreeText: strings.Repeat("x", 201)},
		{ReasonID: "id", Note: strings.Repeat("x", 1001)}, {ReasonID: "id", Note: "bad\x00note"},
	} {
		if _, _, err := bad.reason(o); err == nil {
			t.Fatal("illegal option accepted")
		}
	}
	i = callbackManualDeferralRequest{FreeText: strings.Repeat("é", 200), Note: "one\ntwo\tthree"}
	if kind, _, err := i.reason(o); kind != "free_text" || err != nil {
		t.Fatal("valid note rejected")
	}
	if _, name, err := (callbackManualDeferralRequest{}).reason(callbackCallLaterOptions{}); err != nil || name != "customer_requested" {
		t.Fatal("legacy default changed")
	}
}
