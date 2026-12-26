package voice

import (
	"database/sql"
	"encoding/json"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/inbound"
	"projectpoutinev2/internal/workflow"
)

func TestTenantInboundCalendar(t *testing.T) {
	r := inbound.Routing{Zone: "America/Toronto", Weekly: []inbound.Window{{Day: 1, Start: "22:00", End: "02:00"}}, Routes: []inbound.InboundRoute{{ResourceID: "did", Revision: "1", Open: inbound.Destination{Kind: "queue", ID: "q"}, Closed: inbound.Destination{Kind: "workflow", ID: "w", Revision: "2"}}}}
	at := time.Date(2026, 12, 22, 6, 0, 0, 0, time.UTC)
	check := func(want string) {
		t.Helper()
		raw, _ := json.Marshal(r)
		if got := chooseInbound(raw, "did", "q", "w", "2", at); got != want {
			t.Fatalf("got %s want %s", got, want)
		}
	}
	check("queue")
	r.Holidays = []inbound.Holiday{{Date: "2026-12-21", Name: "Closed"}}
	check("workflow")
	r.Routes[0].Closed.Revision = "1"
	check("deny")
	r.Routes[0].Closed = inbound.Destination{}
	check("deny")
	r.Holidays = nil
	r.Routes[0].Open.ID = "other"
	check("deny")
}

func TestTenantInboundPostgres(t *testing.T) {
	dsn := os.Getenv("V2_INBOUND_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated V2 database with tenant-inbound.sql")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, scenario := range []string{"queue", "workflow", "stale", "skills", "wrong tenant", "DID changed", "callback"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSettlementFixture(t, db, 5*time.Second)
			f.exec("RESET ROLE")
			did := settlementUUID(t)
			pinWorkflowFixture(t, f, workflow.Graph{Revision: "1", Channel: "voice", Role: "standard", Nodes: []workflow.Node{
				{ID: "start", Kind: "start", Exits: map[string]string{"next": "finish"}}, {ID: "finish", Kind: "disconnect"},
			}}, true)
			var wf string
			f.scan("SELECT workflow_id FROM v2_voice.workflow_bindings WHERE binding=$1", []any{f.b.id}, &wf)
			f.exec("UPDATE v2_voice.bindings SET tenant_did_id=$1,tenant_setup_revision=1 WHERE generation=$2", did, f.b.id)
			f.exec(`INSERT INTO v2_identity.console_telecom(tenant_id,id,kind,name,settings) VALUES($1,$2,'did','Inbound test','{"number":"+12025550199"}')`, f.b.tenant, did)
			r := inbound.Routing{Routes: []inbound.InboundRoute{{ResourceID: did, Revision: "1", Open: inbound.Destination{Kind: "queue", ID: f.b.queue}, Closed: inbound.Destination{Kind: "workflow", ID: wf, Revision: "1"}}}}
			if scenario == "workflow" {
				r.Zone = "UTC"
			}
			// Simulate an inconsistent legacy restore. Normal edits are now
			// blocked once a route pins the number (TestStationControlHTTP).
			// Admission must still refuse the stale revision independently.
			if scenario == "DID changed" {
				f.exec("UPDATE v2_identity.console_telecom SET revision=2 WHERE id=$1", did)
			}
			raw, _ := json.Marshal(map[string]any{"Routing": r})
			f.exec("INSERT INTO v2_tenantadmin.setup(tenant_id,owner_id,revision,config) VALUES($1,$2,1,$3)", f.b.tenant, f.agent, raw)
			switch scenario {
			case "stale":
				f.exec("UPDATE v2_tenantadmin.setup SET revision=2 WHERE tenant_id=$1", f.b.tenant)
			case "skills":
				f.exec(`UPDATE v2_tenantadmin.setup SET config=config||jsonb_build_object('People',jsonb_build_object('Skills',jsonb_build_array(jsonb_build_object('Queues',jsonb_build_array($2::text))))) WHERE tenant_id=$1`, f.b.tenant, f.b.queue)
			case "callback":
				f.exec("UPDATE v2_voice.workflow_bindings SET callback_enabled=true WHERE binding=$1", f.b.id)
			case "wrong tenant":
				f.exec("SET LOCAL ROLE v2_routing")
				f.exec("SELECT set_config('app.current_tenant',$1,true)", settlementUUID(t))
				var n int
				f.scan("SELECT count(*) FROM v2_voice.inbound_settings($1,$2)", []any{f.b.tenant, f.b.id}, &n)
				if n != 0 {
					t.Fatal("cross-tenant read")
				}
				return
			}
			f.exec("SET LOCAL ROLE v2_routing")
			leg := settlementUUID(t)
			at := f.clock()
			call := f.fact("park", leg, "", at).CallID()
			f.receive("park", leg, "", at, "accepted")
			f.exec("RESET ROLE")
			f.exec("UPDATE v2_tenantadmin.setup SET revision=3 WHERE tenant_id=$1", f.b.tenant)
			f.exec("SET LOCAL ROLE v2_routing")
			f.receive("park", leg, "", at, "retired")
			f.advance()
			f.advance()
			var decision, state, run string
			var queued bool
			f.scan(`SELECT c.tenant_decision,c.state,c.interaction_id IS NOT NULL,coalesce(w.status,'') FROM v2_voice.calls c LEFT JOIN v2_voice.workflow_runs w ON c.id=w.call_id AND c.tenant_id=w.tenant_id WHERE c.id=$1`, []any{call}, &decision, &state, &queued, &run)
			if scenario == "queue" && decision == "queue" && queued && run == "" {
				return
			}
			if scenario == "workflow" && decision == "workflow" && !queued && run == "declined" {
				return
			}
			if scenario != "queue" && scenario != "workflow" && decision == "deny" && state == "closed" && !queued && run == "" {
				return
			}
			t.Fatalf("decision=%s state=%s queued=%t run=%s", decision, state, queued, run)
		})
	}
}
