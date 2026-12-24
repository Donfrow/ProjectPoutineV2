package voice

import (
	"database/sql"
	"encoding/json"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
)

func TestCallbackNextBookingVoicePostgres(t *testing.T) {
	if os.Getenv("V2_VOICE_TEST_DSN") == "" {
		t.Setenv("V2_VOICE_TEST_DSN", os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	}
	runQueueCallbackPostgres(t, []string{"booked", "past booking", "confirmed"})
}

func TestQueueCallbackPostgres(t *testing.T) {
	runQueueCallbackPostgres(t, []string{"confirmed", "invalid", "early hangup", "dormant capacity", "replay at capacity",
		"native end without release claim", "retired observation", "retrograde terminal", "disabled current observation"})
}

func runQueueCallbackPostgres(t *testing.T, scenarios []string) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires the isolated V2 database and a disabled voice route")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("cannot open the isolated V2 database")
	}
	defer db.Close()

	for _, scenario := range scenarios {
		t.Run(scenario, func(t *testing.T) {
			f := newSettlementFixture(t, db, 5*time.Second)
			f.exec(`UPDATE v2_voice.calls SET interaction_id=NULL WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.call)
			f.exec("RESET ROLE")
			f.exec(`DELETE FROM v2_voice.media_attempts WHERE tenant_id=$1 AND call_id=$2`, f.b.tenant, f.call)
			f.exec(`DELETE FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.interaction)
			target, _ := json.Marshal(map[string]string{"queueId": f.b.queue})
			graph := workflow.Graph{Revision: "1", Channel: "voice", Role: "standard", Nodes: []workflow.Node{
				{ID: "start", Kind: "start", Exits: map[string]string{"next": "menu"}},
				{ID: "menu", Kind: "menu", Config: json.RawMessage(`{"digit":"1"}`), Exits: map[string]string{"digit:1": "return", "noInput": "wait", "error": "wait"}},
				{ID: "return", Kind: "callback", Config: target, Exits: map[string]string{"failure": "wait"}},
				{ID: "wait", Kind: "enqueue", Config: target},
			}}
			booking := f.clock().Add(time.Hour)
			if scenario == "booked" || scenario == "past booking" {
				if scenario == "past booking" {
					booking = booking.Add(-2 * time.Hour)
				}
				graph.Nodes[0].Exits["next"] = "set"
				graph.Nodes[2].Config, _ = json.Marshal(map[string]string{"queueId": f.b.queue, "callAtVariable": "callTime"})
				value, _ := json.Marshal(map[string]string{"variable": "callTime", "value": booking.UTC().Format(time.RFC3339Nano)})
				graph.Nodes = append(graph.Nodes, workflow.Node{ID: "set", Kind: "setVariable", Config: value, Exits: map[string]string{"next": "menu"}})
			}
			pinWorkflowFixture(t, f, graph, true)
			f.exec(`UPDATE v2_voice.workflow_bindings SET callback_enabled=true WHERE tenant_id=$1 AND binding=$2`, f.b.tenant, f.b.id)
			if scenario == "dormant capacity" || scenario == "replay at capacity" {
				count := 1000
				if scenario == "replay at capacity" {
					count--
				}
				f.exec(`INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
					SELECT $1,$2,$3,gen_random_uuid(),$4,'parked',clock_timestamp()+interval '1 minute',$5,gen_random_uuid()
					FROM generate_series(1,$6::integer)`, f.b.tenant, f.b.id, f.b.queue, f.observation, f.core, count)
				f.exec(`WITH sources AS (
					INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject,state,voice_deadline)
					SELECT tenant_id,queue_id,'voice:' || id,'Local voice call','callback_converted',deadline
					FROM v2_voice.calls WHERE tenant_id=$1 AND id<>$2 RETURNING tenant_id,queue_id,id,enqueued_at
				) INSERT INTO v2_routing.interactions (tenant_id,queue_id,external_id,subject,state,work_kind,callback_source_id,enqueued_at)
				SELECT tenant_id,queue_id,'callback:' || gen_random_uuid(),'Local queue callback','callback_waiting','callback',id,enqueued_at
					FROM sources`, f.b.tenant, f.call)
				f.exec(`UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup'
					WHERE tenant_id=$1 AND id<>$2`, f.b.tenant, f.call)
			}
			f.exec("SET LOCAL ROLE v2_routing")
			f.advance()
			var source, operation string
			var queuedAt time.Time
			f.scan(`SELECT id,enqueued_at FROM v2_routing.interactions WHERE tenant_id=$1 AND external_id=$2 AND state='pending'`,
				[]any{f.b.tenant, "voice:" + f.call}, &source, &queuedAt)
			f.scan(`UPDATE v2_voice.workflow_effects SET claimed_at=clock_timestamp()
				WHERE tenant_id=$1 AND call_id=$2 AND kind='menu' AND callback_queue_id=$3 RETURNING operation`,
				[]any{f.b.tenant, f.call, f.b.queue}, &operation)
			fact := func(kind, reason, leg, want string, at time.Time) {
				t.Helper()
				event := f.fact(kind, leg, "", at)
				event.Workflow, event.Reason = operation, reason
				got, err := receiveFact(f.ctx, f.tx, f.b, true, event, f.clock())
				if got != want || err != nil {
					t.Fatalf("%s %s: got %q, %v, want %q", kind, reason, got, err, want)
				}
			}
			beforeArm := f.clock()
			fact("workflow_effect", "chosen", f.caller, "retired", beforeArm)
			fact("workflow_armed", "", f.caller, "accepted", f.clock())
			fact("workflow_effect", "chosen", f.caller, "retired", beforeArm)
			fact("workflow_effect", "chosen", f.station, "retired", f.clock())
			var wantInboundEnd time.Time
			converted := false
			if scenario == "early hangup" {
				f.receive("end", f.caller, "", f.clock(), "accepted")
				fact("workflow_effect", "chosen", f.caller, "retired", f.clock())
			} else if scenario == "invalid" {
				fact("workflow_effect", "invalid", f.caller, "accepted", f.clock())
				f.advance()
			} else if scenario == "dormant capacity" || scenario == "past booking" {
				fact("workflow_effect", "chosen", f.caller, "accepted", f.clock())
				f.advance()
			} else {
				converted = true
				fact("workflow_effect", "chosen", f.caller, "accepted", f.clock())
				fact("workflow_effect", "chosen", f.caller, "retired", f.clock())
				if scenario == "confirmed" || scenario == "replay at capacity" {
					claim := voicewire.Claim{Version: voicewire.Version, Binding: f.b.id, Core: f.core, Observation: f.observation}
					command, err := claimCallbackRelease(f.ctx, f.tx, f.b, claim)
					if err != nil || !command.Valid() || command.Kind != voicewire.WorkflowCallbackRelease ||
						command.Caller != f.caller || command.PriorOperation != operation {
						t.Fatalf("invalid inbound release command: %+v, %v", command, err)
					}
					if command, err := claimCallbackRelease(f.ctx, f.tx, f.b, claim); err != nil || command.Operation != "" {
						t.Fatalf("inbound release replayed: %+v, %v", command, err)
					}
				}
				if scenario == "confirmed" {
					f.receive("end", f.station, "", f.clock(), "accepted")
				}
				var beforeEnd sql.NullTime
				f.scan(`SELECT inbound_ended_at FROM v2_voice.callback_requests WHERE tenant_id=$1 AND id=$2`,
					[]any{f.b.tenant, operation}, &beforeEnd)
				if beforeEnd.Valid {
					t.Fatal("a release claim or another native leg proved the original inbound End")
				}
				switch scenario {
				case "retired observation":
					f.receive("retire", "", "", f.clock(), "accepted")
					f.receive("end", f.caller, "", f.clock(), "retired")
				case "retrograde terminal":
					f.receive("end", f.caller, "", beforeArm.Add(-time.Microsecond), "accepted")
				case "native end without release claim":
					f.scan(`SELECT confirmed_at FROM v2_voice.callback_requests WHERE tenant_id=$1 AND id=$2`,
						[]any{f.b.tenant, operation}, &wantInboundEnd)
					f.receive("end", f.caller, "", wantInboundEnd, "accepted")
				default:
					if scenario == "disabled current observation" {
						f.disable()
						f.advance()
						var state string
						f.scan(`SELECT state FROM v2_voice.calls WHERE tenant_id=$1 AND id=$2`, []any{f.b.tenant, f.call}, &state)
						if state != "closed" {
							t.Fatal("test must observe a logical close before native End")
						}
					}
					wantInboundEnd = f.clock()
					f.receive("end", f.caller, "", wantInboundEnd, "accepted")
					f.receive("end", f.caller, "", wantInboundEnd, "accepted")
					f.receive("end", f.caller, "", f.clock(), "accepted")
				}
			}
			var sourceState string
			var attached sql.NullString
			f.scan(`SELECT i.state,c.interaction_id FROM v2_routing.interactions i JOIN v2_voice.calls c USING (tenant_id)
				WHERE c.tenant_id=$1 AND c.id=$2 AND i.id=$3 AND i.enqueued_at=$4`,
				[]any{f.b.tenant, f.call, source, queuedAt}, &sourceState, &attached)
			var requests, callbacks int
			f.scan(`SELECT count(*) FROM v2_voice.callback_requests WHERE tenant_id=$1 AND call_id=$2`, []any{f.b.tenant, f.call}, &requests)
			f.scan(`SELECT count(*) FROM v2_routing.interactions WHERE tenant_id=$1 AND work_kind='callback' AND state='callback_waiting'
				AND callback_source_id=$2 AND enqueued_at=$3`, []any{f.b.tenant, source, queuedAt}, &callbacks)
			if converted {
				var due sql.NullTime
				f.scan(`SELECT booked_for FROM v2_voice.callback_requests WHERE tenant_id=$1 AND id=$2`, []any{f.b.tenant, operation}, &due)
				if due.Valid != (scenario == "booked") || (due.Valid && !due.Time.Equal(booking)) {
					t.Fatalf("wrong booked instant %v", due)
				}
				if sourceState != "callback_converted" || attached.Valid || requests != 1 || callbacks != 1 {
					t.Fatalf("conversion state %s attachment %v requests %d callbacks %d", sourceState, attached, requests, callbacks)
				}
				var variablesSaved bool
				var inboundEnd sql.NullTime
				f.scan(`SELECT variables_saved,inbound_ended_at FROM v2_voice.callback_requests WHERE tenant_id=$1 AND id=$2`,
					[]any{f.b.tenant, operation}, &variablesSaved, &inboundEnd)
				if !variablesSaved {
					t.Fatal("workflow variable snapshot was not saved")
				}
				if inboundEnd.Valid != !wantInboundEnd.IsZero() || (inboundEnd.Valid && !inboundEnd.Time.Equal(wantInboundEnd)) {
					t.Fatalf("wrong inbound terminal proof: got %v want %v", inboundEnd, wantInboundEnd)
				}
				if scenario == "confirmed" {
					f.exec(`DELETE FROM v2_voice.calls WHERE tenant_id=$1 AND id=$2`, f.b.tenant, f.call)
					f.scan(`SELECT inbound_ended_at FROM v2_voice.callback_requests WHERE tenant_id=$1 AND id=$2`,
						[]any{f.b.tenant, operation}, &inboundEnd)
					if !inboundEnd.Valid || !inboundEnd.Time.Equal(wantInboundEnd) {
						t.Fatal("pruning the inbound call removed its exact callback terminal proof")
					}
				}
				if scenario == "replay at capacity" {
					var callbackID string
					f.scan(`SELECT id FROM v2_routing.interactions WHERE tenant_id=$1 AND callback_source_id=$2`,
						[]any{f.b.tenant, source}, &callbackID)
					oldSource, oldCallback, err := routing.ConvertQueueCallback(f.ctx, f.tx, f.b.tenant, f.b.queue, f.call, operation)
					if err != nil || oldSource.ID != source || oldCallback.ID != callbackID {
						t.Fatalf("exact replay at dormant capacity lost its lineage: %s %s %v", oldSource.ID, oldCallback.ID, err)
					}
				}
			} else if requests != 0 || callbacks != 0 ||
				((scenario == "invalid" || scenario == "dormant capacity" || scenario == "past booking") && (sourceState != "pending" || attached.String != source)) ||
				(scenario == "early hangup" && (sourceState != "abandoned" || attached.Valid)) {
				t.Fatalf("non-conversion state %s attachment %v requests %d callbacks %d", sourceState, attached, requests, callbacks)
			}
			if scenario == "dormant capacity" || scenario == "replay at capacity" {
				var dormant int
				f.scan(`SELECT count(*) FROM v2_routing.interactions WHERE tenant_id=$1 AND state='callback_waiting'`,
					[]any{f.b.tenant}, &dormant)
				if dormant != 1000 {
					t.Fatalf("dormant queue changed outside its cap: %d", dormant)
				}
			}
		})
	}
}
