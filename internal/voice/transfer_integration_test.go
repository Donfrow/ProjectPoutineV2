package voice

import (
	"database/sql"
	"os"
	"testing"
	"time"
)

func TestVoiceTransferPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated V2 database with the voice route disabled")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("could not open the isolated test database")
	}
	defer db.Close()

	for _, scenario := range []string{"qualified release", "caller ended first", "retired observation"} {
		t.Run(scenario, func(t *testing.T) {
			f := newSettlementFixture(t, db, 5*time.Second)
			f.receive("bridged", f.caller, f.station, f.dispatch, "accepted")
			original := f.snapshot().mediaDeadline.Time
			queue, request := settlementUUID(t), settlementUUID(t)
			f.exec("INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'Target')", f.b.tenant, queue)
			f.exec("RESET ROLE")
			f.exec("UPDATE v2_voice.bindings SET transfer_agent_id=$2,transfer_queue_id=$3 WHERE generation=$1", f.b.id, f.agent, queue)
			f.exec("SET LOCAL ROLE v2_routing")
			f.exec(`INSERT INTO v2_voice.transfers(tenant_id,call_id,request_id,source_id,source_revision,agent_id,
				attempt_id,target_queue_id,claimed_at,dispatch_deadline)
				SELECT tenant_id,call_id,$3,$4,3,agent_id,id,$5,$6,$6::timestamptz+interval '3 seconds'
				FROM v2_voice.media_attempts WHERE tenant_id=$1 AND call_id=$2`,
				f.b.tenant, f.call, request, f.interaction, queue, f.now)
			// The switch timestamp can precede the database claim even when the
			// station terminal is delivered after it. Its receipt cannot settle the caller.
			f.receive("station_end", f.station, "", f.now.Add(-time.Millisecond), "accepted")
			afterStation := f.snapshot()
			if afterStation.state != "bridged" || afterStation.work != "active" {
				t.Fatalf("source station ended before paired transfer evidence: %+v", afterStation)
			}
			proofAt := f.clock()
			proof := f.fact("transfer_released", f.caller, f.station, proofAt)
			proof.Transfer = request
			beforeClaim := proof
			beforeClaim.At = f.now.Add(-time.Millisecond)
			got, err := receiveFact(f.ctx, f.tx, f.b, true, beforeClaim, f.clock())
			if err != nil || got != "retired" {
				t.Fatalf("premature caller repark: %s, %v", got, err)
			}
			invalid := proof
			invalid.Peer = settlementUUID(t)
			got, err = receiveFact(f.ctx, f.tx, f.b, true, invalid, f.clock())
			if err != nil || got != "retired" {
				t.Fatalf("wrong old station: %s, %v", got, err)
			}
			want := "accepted"
			switch scenario {
			case "caller ended first":
				f.receive("end", f.caller, "", f.clock(), "accepted")
				want = "retired"
			case "retired observation":
				f.receive("retire", "", "", f.clock(), "accepted")
				want = "retired"
			}
			got, err = receiveFact(f.ctx, f.tx, f.b, true, proof, f.clock())
			if err != nil || got != want {
				t.Fatalf("transfer release got %s, %v, want %s", got, err, want)
			}
			var child sql.NullString
			f.scan("SELECT target_id FROM v2_voice.transfers WHERE tenant_id=$1 AND call_id=$2",
				[]any{f.b.tenant, f.call}, &child)
			if !child.Valid {
				if scenario == "qualified release" {
					t.Fatal("timely proof did not admit a destination task")
				}
				if scenario == "retired observation" && f.snapshot().work != "active" {
					t.Fatal("retirement prematurely released the uncertain source")
				}
				return
			}
			if scenario != "qualified release" {
				t.Fatal("a terminal or retired observation admitted a destination")
			}
			var visit int
			var state, routed, childState, parent, sourceState string
			var deadline, hard time.Time
			f.scan(`SELECT c.visit,c.state,c.routed_queue_id,c.deadline,c.media_deadline,i.state,i.voice_source_id
				FROM v2_voice.calls c JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
				WHERE c.tenant_id=$1 AND c.id=$2`, []any{f.b.tenant, f.call},
				&visit, &state, &routed, &deadline, &hard, &childState, &parent)
			f.scan("SELECT state FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2",
				[]any{f.b.tenant, f.interaction}, &sourceState)
			if visit != 2 || state != "parked" || childState != "pending" || routed != queue ||
				parent != f.interaction || !hard.Equal(original) || !deadline.Equal(proofAt.Add(8*time.Second)) ||
				sourceState != "transferred" {
				t.Fatal("transfer changed root ownership, deadline or destination lifecycle")
			}
			f.receive("station_end", f.station, "", f.clock(), "accepted")
			got, err = receiveFact(f.ctx, f.tx, f.b, true, proof, f.clock())
			if err != nil || got != "retired" {
				t.Fatalf("proof replay after linked admission got %s, %v", got, err)
			}
		})
	}
}
