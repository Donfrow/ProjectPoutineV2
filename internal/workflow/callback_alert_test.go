package workflow

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

func alertGraphFixture() Graph {
	next := func(id string) map[string]string { return map[string]string{"next": id} }
	return Graph{Revision: "1", Role: "callbackAlert", Channel: "digital", Nodes: []Node{
		{ID: "begin", Kind: "start", Config: json.RawMessage(`{"scheduleId":"da613f3a-9e0d-440e-9d77-08709e427560"}`), Exits: next("info")},
		{ID: "info", Kind: "queueInfo", Exits: next("stats")},
		{ID: "stats", Kind: "queueStats", Exits: next("hours")},
		{ID: "hours", Kind: "schedule", Config: json.RawMessage(`{"mode":"weekly","zone":"UTC","checkAtVariable":"when","intervals":[{"day":1,"start":"09:00","end":"17:00"}]}`), Exits: map[string]string{"open": "gate", "otherwise": "end"}},
		{ID: "gate", Kind: "condition", Config: json.RawMessage(`{"branches":[{"exit":"branch:deferred","variable":"system.qcb_deferred"},{"exit":"branch:near","expression":"system.qcb_position <= 2"}]}`), Exits: map[string]string{"branch:deferred": "end", "branch:near": "count", "otherwise": "end"}},
		{ID: "count", Kind: "setVariable", Config: json.RawMessage(`{"variable":"counter","operation":"increment","value":"1"}`), Exits: next("log")},
		{ID: "log", Kind: "logEntry", Exits: next("end")},
		{ID: "end", Kind: "disconnect"},
	}}
}

func TestCallbackAlertPrivateDelta(t *testing.T) {
	g := alertGraphFixture()
	if issues := ValidateCallbackAlert(g); len(issues) != 0 {
		t.Fatal(issues)
	}
	now := time.Date(2026, 12, 21, 16, 59, 0, 0, time.UTC)
	vars := map[string]json.RawMessage{"counter": []byte("7"), "operand1": []byte("99"), "secret": []byte(`{"kind":"token","secure":true}`), "when": []byte(`"2001-01-01T00:00:00Z"`)}
	facts := map[string]any{"system.qcb_position": 2, "system.qcb_deferred": false, "system.qcb_ewt_seconds": 0}
	result, err := RunCallbackAlert(context.Background(), g, vars, facts, now)
	if err != nil || len(result) != 1 || string(result["counter"]) != "8" || string(vars["counter"]) != "7" {
		t.Fatal(result, err)
	}
	for _, tc := range []struct {
		at       time.Time
		pos      int
		deferred bool
	}{{now.Add(time.Minute), 2, false}, {now, 3, false}, {now, 2, true}} {
		facts["system.qcb_position"], facts["system.qcb_deferred"] = tc.pos, tc.deferred
		if delta, err := RunCallbackAlert(context.Background(), g, vars, facts, tc.at); err != nil || len(delta) != 0 {
			t.Fatal(delta, err)
		}
	}
}

func TestCallbackAlertFailClosed(t *testing.T) {
	for _, edit := range []func(*Graph){
		func(g *Graph) { g.Role = "standard" },
		func(g *Graph) { g.Nodes[0].Config = nil },
		func(g *Graph) { g.Nodes[6].Kind = "webRequest" },
		func(g *Graph) { g.Nodes[6].Config = []byte(`{"message":"private"}`) },
		func(g *Graph) { g.Nodes[5].Config = []byte(`{"variable":"system.qcb_deferred","value":true}`) },
		func(g *Graph) {
			g.Nodes[4].Config = []byte(`{"branches":[{"exit":"branch:near","expression":"system.other <= 1"},{"exit":"branch:deferred","literal":false}]}`)
		},
	} {
		g := alertGraphFixture()
		edit(&g)
		if len(ValidateCallbackAlert(g)) == 0 {
			t.Fatalf("accepted unsupported workflow %+v", g)
		}
	}
	now := time.Date(2026, 12, 21, 16, 59, 0, 0, time.UTC)
	facts := map[string]any{"system.qcb_position": 2, "system.qcb_deferred": false, "system.qcb_ewt_seconds": 0}
	g := alertGraphFixture()
	for _, field := range []string{"counter", "secret"} {
		if field == "secret" {
			g.Nodes[4].Config = []byte(`{"branches":[{"exit":"branch:deferred","variable":"secret"},{"exit":"branch:near","literal":false}]}`)
			g.Nodes[4].Exits["error"] = "end"
		}
		values := map[string]json.RawMessage{field: []byte(`{"kind":"token","secure":true}`)}
		if delta, err := RunCallbackAlert(context.Background(), g, values, facts, now); err == nil || delta != nil {
			t.Fatal("secure variable accepted")
		}
	}
	g = alertGraphFixture()
	g.Nodes[5].Exits["next"] = "gate"
	g.Nodes[5].Exits["error"] = "log"
	if delta, err := RunCallbackAlert(context.Background(), g, nil, facts, now); err == nil || delta != nil {
		t.Fatal("unbounded graph returned effects")
	}
}
