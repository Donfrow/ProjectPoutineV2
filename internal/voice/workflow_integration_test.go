package voice

import (
	"database/sql"
	"encoding/json"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/workflow"
)

func TestPublishedVoiceRoutingPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated V2 database with the voice route disabled")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("could not open the isolated test database")
	}
	defer db.Close()

	for _, scenario := range []struct {
		name, decision, status string
		wantAdmission          bool
	}{
		{"same queue", "enqueue", "enqueued", true},
		{"disconnect", "disconnect", "declined", false},
		{"different queue", "other", "queue_unavailable", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newSettlementFixture(t, db, 5*time.Second)
			f.exec(`UPDATE v2_voice.calls SET interaction_id=NULL WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.call)
			f.exec("RESET ROLE")
			f.exec(`DELETE FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.interaction)
			target := f.b.queue
			if scenario.decision == "other" {
				target = settlementUUID(t)
			}
			end := workflow.Node{ID: "finish", Kind: "disconnect"}
			if scenario.decision != "disconnect" {
				end.Kind = "enqueue"
				end.Config, err = json.Marshal(map[string]string{"queueId": target})
				if err != nil {
					t.Fatal(err)
				}
			}
			graph := workflow.Graph{Revision: "1", Channel: "voice", Role: "standard", Nodes: []workflow.Node{
				{ID: "start", Kind: "start", Exits: map[string]string{"next": "finish"}}, end,
			}}
			pinWorkflowFixture(t, f, graph, false)
			f.exec("SET LOCAL ROLE v2_routing")
			f.advance()
			f.advance()
			var status string
			var entries, runs int
			f.scan(`SELECT min(status),count(*) FROM v2_voice.workflow_runs WHERE tenant_id=$1 AND call_id=$2`,
				[]any{f.b.tenant, f.call}, &status, &runs)
			f.scan(`SELECT count(*) FROM v2_routing.interactions WHERE tenant_id=$1 AND external_id=$2`,
				[]any{f.b.tenant, "voice:" + f.call}, &entries)
			if status != scenario.status || runs != 1 || (entries == 1) != scenario.wantAdmission || entries > 1 {
				t.Fatalf("observed workflow result %s, %d runs, %d admissions", status, runs, entries)
			}
		})
	}
}

func pinWorkflowFixture(t *testing.T, f *settlementFixture, graph workflow.Graph, effects bool) {
	t.Helper()
	digest, err := workflow.Digest(graph)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	id := settlementUUID(t)
	f.exec(`INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active)
		VALUES ($1,$2,'Voice routing QA','voice','standard',1,1)`, f.b.tenant, id)
	f.exec(`INSERT INTO v2_workflow.revisions (tenant_id,workflow_id,number,digest,snapshot,author_id)
		VALUES ($1,$2,1,$3,$4,$5)`, f.b.tenant, id, digest, snapshot, f.agent)
	f.exec(`INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id)
		VALUES ($1,$2,1,0,$3)`, f.b.tenant, id, f.agent)
	f.exec(`INSERT INTO v2_voice.workflow_bindings (tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled)
		VALUES ($1,$2,$3,$4,1,$5,$6,$7)`, f.b.tenant, f.b.id, f.b.queue, id, digest, snapshot, effects)
}

func TestVoiceWorkflowEffectsPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated V2 database with the voice route disabled")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, scenario := range []string{"chosen", "no input", "unarmed", "caller ended"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSettlementFixture(t, db, 5*time.Second)
			f.exec(`UPDATE v2_voice.calls SET interaction_id=NULL WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.call)
			f.exec("RESET ROLE")
			f.exec(`DELETE FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.interaction)
			queue, _ := json.Marshal(map[string]string{"queueId": f.b.queue})
			pinWorkflowFixture(t, f, workflow.Graph{Revision: "1", Channel: "voice", Role: "standard", Nodes: []workflow.Node{
				{ID: "start", Kind: "start", Exits: map[string]string{"next": "prompt"}},
				{ID: "prompt", Kind: "audio", Config: json.RawMessage(`{}`), Exits: map[string]string{"next": "menu"}},
				{ID: "menu", Kind: "menu", Config: json.RawMessage(`{"digit":"1"}`), Exits: map[string]string{
					"digit:1": "accept", "noInput": "stop", "error": "stop"}},
				{ID: "accept", Kind: "enqueue", Config: queue},
				{ID: "stop", Kind: "disconnect"},
			}}, true)
			f.exec("SET LOCAL ROLE v2_routing")
			f.advance()
			claim := func(node string) string {
				var operation string
				f.scan(`UPDATE v2_voice.workflow_effects SET claimed_at=clock_timestamp()
					WHERE tenant_id=$1 AND call_id=$2 AND node_id=$3 RETURNING operation`, []any{f.b.tenant, f.call, node}, &operation)
				return operation
			}
			fact := func(kind, op, reason, leg, want string) {
				event := f.fact(kind, leg, "", f.clock())
				event.Workflow, event.Reason = op, reason
				if got, err := receiveFact(f.ctx, f.tx, f.b, true, event, f.clock()); got != want || err != nil {
					t.Fatalf("%s: got %q, %v, want %q", kind, got, err, want)
				}
			}
			audio := claim("prompt")
			fact("workflow_effect", audio, "played", f.station, "retired")
			fact("workflow_effect", audio, "played", f.caller, "accepted")
			f.advance()
			menu := claim("menu")
			fact("workflow_effect", audio, "played", f.caller, "retired")
			if scenario != "unarmed" {
				fact("workflow_armed", menu, "", f.caller, "accepted")
			}
			want := "declined"
			switch scenario {
			case "chosen":
				fact("workflow_effect", menu, "chosen", f.caller, "accepted")
				want = "enqueued"
			case "caller ended":
				f.receive("end", f.caller, "", f.clock(), "accepted")
				fact("workflow_effect", menu, "chosen", f.caller, "retired")
				want = "interrupted"
			default:
				f.exec("RESET ROLE")
				age := "100 milliseconds"
				if scenario == "unarmed" {
					age = "1 second"
				}
				f.exec(`UPDATE v2_voice.workflow_effects SET deadline=clock_timestamp()-$3::interval
					WHERE tenant_id=$1 AND operation=$2`, f.b.tenant, menu, age)
				f.exec("SET LOCAL ROLE v2_routing")
				if scenario == "unarmed" {
					want = "evaluation_error"
					fact("workflow_effect", menu, "no_input", f.caller, "retired")
				} else {
					fact("workflow_effect", menu, "no_input", f.caller, "accepted")
				}
			}
			f.advance()
			var status string
			f.scan(`SELECT status FROM v2_voice.workflow_runs WHERE tenant_id=$1 AND call_id=$2`, []any{f.b.tenant, f.call}, &status)
			if status != want {
				t.Fatalf("workflow status %q, want %q", status, want)
			}
		})
	}
}

func TestTimedVoiceParkPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated V2 database with the voice route disabled")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := newSettlementFixture(t, db, 5*time.Second)
	f.exec(`UPDATE v2_voice.calls SET interaction_id=NULL WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.call)
	f.exec("RESET ROLE")
	f.exec(`DELETE FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.interaction)
	queue, _ := json.Marshal(map[string]string{"queueId": f.b.queue})
	pinWorkflowFixture(t, f, workflow.Graph{Revision: "1", Channel: "voice", Role: "standard", Nodes: []workflow.Node{
		{ID: "start", Kind: "start", Exits: map[string]string{"next": "hold"}},
		{ID: "hold", Kind: "musicOnHold", Config: json.RawMessage(`{"seconds":2}`), Exits: map[string]string{"next": "route"}},
		{ID: "route", Kind: "enqueue", Config: queue},
	}}, true)
	f.exec("SET LOCAL ROLE v2_routing")
	f.advance()
	var operation string
	var due time.Time
	f.scan(`UPDATE v2_voice.workflow_effects SET claimed_at=clock_timestamp()-interval '2 seconds'
		WHERE tenant_id=$1 AND call_id=$2 RETURNING operation,resume_at`, []any{f.b.tenant, f.call}, &operation, &due)
	proof := f.fact("workflow_effect", f.caller, "", f.clock())
	proof.Workflow, proof.Reason = operation, "elapsed"
	if got, err := receiveFact(f.ctx, f.tx, f.b, true, proof, f.clock()); got != "accepted" || err != nil {
		t.Fatalf("exact completion got %q, %v", got, err)
	}
	f.advance()
	var state string
	f.scan(`SELECT status FROM v2_voice.workflow_runs WHERE tenant_id=$1 AND call_id=$2`, []any{f.b.tenant, f.call}, &state)
	if state != "running" || !due.After(f.clock()) {
		t.Fatal("native completion resumed the cursor before the durable due time")
	}
	time.Sleep(time.Until(due) + 20*time.Millisecond)
	f.advance()
	f.advance()
	var visits int
	f.scan(`SELECT count(*) FROM v2_routing.interactions WHERE tenant_id=$1 AND external_id=$2`, []any{f.b.tenant, "voice:" + f.call}, &visits)
	if visits != 1 {
		t.Fatalf("due wake admitted %d tasks", visits)
	}
}
