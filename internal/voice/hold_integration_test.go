package voice

import (
	"database/sql"
	"os"
	"testing"
	"time"
)

func TestHoldSettlementPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires an isolated V2 database with the voice route disabled")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal("could not open the isolated test database")
	}
	defer db.Close()
	f := newSettlementFixture(t, db, 5*time.Second)
	f.receive("bridged", f.caller, f.station, f.dispatch, "accepted")
	f.exec("RESET ROLE")
	f.exec(`UPDATE v2_voice.bindings SET hold_enabled=true WHERE generation=$1`, f.b.id)
	f.exec("SET LOCAL ROLE v2_routing")
	expired := settlementUUID(t)
	f.exec(`INSERT INTO v2_voice.hold_requests (tenant_id,request_id,attempt_id,interaction_id,agent_id,revision,desired,requested_at)
		SELECT m.tenant_id,$3,m.id,c.interaction_id,m.agent_id,i.revision,true,clock_timestamp()-interval '4 seconds'
		FROM v2_voice.media_attempts m JOIN v2_voice.calls c ON c.id=m.call_id
		JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
		WHERE m.tenant_id=$1 AND c.id=$2`, f.b.tenant, f.call, expired)
	var revision int64
	f.scan(`SELECT revision FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, []any{f.b.tenant, f.interaction}, &revision)
	if status, _, err := readHold(f.ctx, f.tx, f.b.tenant, f.agent, f.interaction, revision); status.State != "active" || err != nil {
		t.Fatalf("expired unclaimed hold blocked the active call: %v, %v", status, err)
	}
	newRequest := func(held bool) string {
		request := settlementUUID(t)
		f.exec(`INSERT INTO v2_voice.hold_requests (tenant_id,request_id,attempt_id,interaction_id,agent_id,revision,desired,claimed_at,claim_deadline)
			SELECT m.tenant_id,$3,m.id,c.interaction_id,m.agent_id,i.revision,$4,clock_timestamp(),clock_timestamp()+interval '2 seconds'
			FROM v2_voice.media_attempts m JOIN v2_voice.calls c ON c.id=m.call_id
			JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
			WHERE m.tenant_id=$1 AND c.id=$2`, f.b.tenant, f.call, request, held)
		return request
	}
	hold := f.fact("held", f.caller, f.station, f.clock())
	hold.Hold = newRequest(true)
	hold.At = f.clock()
	wrong := hold
	wrong.Peer = settlementUUID(t)
	if status, err := receiveFact(f.ctx, f.tx, f.b, true, wrong, f.clock()); status != "retired" || err != nil {
		t.Fatalf("wrong station settled the request: %q, %v", status, err)
	}
	if status, err := receiveFact(f.ctx, f.tx, f.b, true, hold, f.clock()); status != "accepted" || err != nil {
		t.Fatalf("hold stayed unconfirmed: %q, %v", status, err)
	}
	var held bool
	f.scan(`SELECT held FROM v2_voice.media_attempts WHERE tenant_id=$1 AND call_id=$2`, []any{f.b.tenant, f.call}, &held)
	if !held || f.snapshot().work != "active" {
		t.Fatal("held media released or changed the active interaction")
	}
	resume := f.fact("resumed", f.caller, f.station, f.clock())
	resume.Hold = newRequest(false)
	f.receive("end", f.caller, "", f.clock(), "accepted")
	resume.At = f.clock()
	if status, err := receiveFact(f.ctx, f.tx, f.b, true, resume, f.clock()); status != "retired" || err != nil {
		t.Fatalf("late resume overrode a terminal call: %q, %v", status, err)
	}
	var resolution string
	f.scan(`SELECT resolution FROM v2_voice.hold_requests WHERE tenant_id=$1 AND request_id=$2`, []any{f.b.tenant, resume.Hold}, &resolution)
	if resolution != "superseded" {
		t.Fatal("caller terminal did not settle the pending resume")
	}
}
