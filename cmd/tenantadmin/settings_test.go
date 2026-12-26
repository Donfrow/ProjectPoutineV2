package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// VAR-1, VKD-1/2/4/6. A definition is not a workflow assignment.
func TestVariableRegistry(t *testing.T) {
	var cfg Config
	apply := func(raw string) error { return cfg.changeVariable([]byte(raw), nil) }
	if len(variableKinds) != 18 {
		t.Fatal(len(variableKinds))
	}
	for _, k := range variableKinds {
		if err := apply(fmt.Sprintf(`{"Action":"create","Variable":{"Name":"my_%s","Kind":"%s"}}`, k.Kind, k.Kind)); err != nil {
			t.Fatal(k.Kind, err)
		}
	}
	if len(cfg.Variables) != 18 {
		t.Fatal(len(cfg.Variables))
	}
	for _, name := range []string{"system_override_timer", "system_default_time_zone", "System.error", "schedule.time_zone", "queue_ref", "a b", "", strings.Repeat("a", 65), "MY_INT"} {
		if apply(fmt.Sprintf(`{"Action":"create","Variable":{"Name":"%s","Kind":"bool"}}`, name)) == nil {
			t.Fatalf("accepted %q", name)
		}
	}
	for _, body := range []string{
		`"Kind":"queue_ref","Default":"abc"`, `"Kind":"bool","Default":"false"`, `"Kind":"string","Default":null`,
		`"Kind":"int","Default":1e3`, `"Kind":"int","Default":9007199254740992`, `"Kind":"int","Default":0.1`, `"Kind":"string","Secure":true`,
		`"Kind":"bool","Reported":true`, `"Kind":"other"`, `"Kind":"string","Default":"\u0000"`, `"Kind":"int","ID":"foreign"`,
	} {
		if apply(`{"Action":"create","Variable":{"Name":"candidate",`+body+`}}`) == nil {
			t.Fatal(body)
		}
	}
	for _, body := range []string{`"Name":"flag","Kind":"bool","Default":false`, `"Name":"count","Kind":"int","Default":0`, `"Name":"note","Kind":"string","Default":""`} {
		if err := apply(`{"Action":"create","Variable":{` + body + `}}`); err != nil {
			t.Fatal(err)
		}
		if len(cfg.Variables[len(cfg.Variables)-1].Default) == 0 {
			t.Fatalf("lost zero %s", body)
		}
	}
	uses := map[string][]VariableUse{"flag": {{Kind: "bool", Name: "Welcome", Step: "accept"}}}
	id := cfg.Variables[18].ID
	if len(id) != 36 {
		t.Fatal("missing UUID")
	}
	change := func(k, n string) json.RawMessage {
		return []byte(fmt.Sprintf(`{"Action":"update","Variable":{"ID":"%s","Name":"%s","Kind":"%s","Description":"Flag"}}`, id, n, k))
	}
	del := []byte(`{"Action":"delete","ID":"` + id + `"}`)
	for _, bad := range []json.RawMessage{change("int", "flag"), change("bool", "renamed"), del} {
		if err := cfg.changeVariable(bad, uses); !errors.Is(err, errVariableUsage) {
			t.Fatalf("dependency not enforced %v", err)
		}
	}
	if err := cfg.changeVariable(change("bool", "flag"), uses); err != nil {
		t.Fatal(err)
	}
	if err := cfg.changeVariable(change("int", "renamed"), nil); err != nil || cfg.Variables[18].ID != id {
		t.Fatal(err)
	}
	if err := cfg.changeVariable(change("queue_ref", "renamed"), nil); err == nil {
		t.Fatal("kind changed")
	}
	if err := cfg.changeVariable(del, nil); err != nil {
		t.Fatal(err)
	}
	if err := cfg.changeVariable(del, nil); err == nil {
		t.Fatal("deleted unknown")
	}
}

func TestTenantDefaultsAndPrecedence(t *testing.T) {
	var cfg Config
	if len(settingCatalog) != 14 {
		t.Fatal(len(settingCatalog))
	}
	for _, d := range settingCatalog {
		if !d.valid(d.Fallback) {
			t.Fatal(d.Key)
		}
		if d.valid([]byte("null")) {
			t.Fatal("null", d.Key)
		}
		if d.Kind == "int" {
			for _, n := range []int{d.Min, d.Max, d.Min - 1, d.Max + 1} {
				if d.valid([]byte(fmt.Sprint(n))) != (d.Min <= n && n <= d.Max) {
					t.Fatal(d.Key, n)
				}
			}
		}
	}
	for _, bad := range []string{
		`{"Key":"time_zone","Value":"Local"}`, `{"Key":"time_zone","Value":"Not/AZone"}`, `{"Key":"system_default_time_zone","Value":"UTC"}`,
		`{"Key":"qcb_max_attempts","Value":0}`, `{"Key":"qcb_max_attempts","Value":"3"}`, `{"Key":"qcb_max_attempts","Value":1e1}`,
		`{"Key":"allow_multi_workspace_sign_in","Value":"true"}`, `{"Key":"chat_display_name_format","Value":"random"}`,
		`{"Key":"time_zone","Value":"UTC","Reset":true}`, `{"Key":"allow_call_waiting","Value":false,"Value":true}`,
	} {
		if err := cfg.changeDefault([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	check := func(raw, source, value string) {
		t.Helper()
		got, err := cfg.previewSetting([]byte(raw))
		if err != nil || got.Source != source || string(got.Value) != value {
			t.Fatal(raw, err, got.Source, string(got.Value))
		}
	}
	check(`{"Key":"disposition_timer"}`, "Built-in", "0")
	if err := cfg.changeDefault([]byte(`{"Key":"disposition_timer","Value":90}`)); err != nil {
		t.Fatal(err)
	}
	check(`{"Key":"disposition_timer"}`, "Tenant", "90")
	check(`{"Key":"disposition_timer","Queue":0}`, "Queue", "0")
	check(`{"Key":"disposition_timer","Queue":30,"Campaign":0}`, "Campaign", "0")
	check(`{"Key":"disposition_timer","Queue":30,"Campaign":60,"Workflow":10}`, "Workflow", "10")
	check(`{"Key":"secure_pause_enabled","Workflow":false}`, "Workflow", "false")
	for _, bad := range []string{`{"Key":"qcb_alert_position","Workflow":4}`, `{"Key":"qcb_alert_position","Queue":1}`, `{"Key":"allow_call_waiting","Campaign":true}`, `{"Key":"time_zone","Workflow":"UTC","Campaign":"nope"}`} {
		if _, err := cfg.previewSetting([]byte(bad)); err == nil {
			t.Fatal(bad)
		}
	}
	if err := cfg.changeDefault([]byte(`{"Key":"disposition_timer","Reset":true}`)); err != nil || len(cfg.Defaults) != 0 {
		t.Fatal(err, cfg.Defaults)
	}
	if err := cfg.changeDefault([]byte(`{"Key":"time_zone","Value":"America/Toronto"}`)); err != nil || cfg.businessZone() != "America/Toronto" {
		t.Fatal(err)
	}
}
