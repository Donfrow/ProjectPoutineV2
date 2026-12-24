package voice

import (
	"database/sql"
	"os"
	"projectpoutinev2/internal/voicewire"
	"strings"
	"testing"
	"time"
)

// Requires the disposable --extended database. Commit across pooled
// connections to exercise service transactions under the routing role.
func TestNativeVoiceControlsPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if os.Getenv("V2_NATIVE_CONTROLS_TEST") != "1" || dsn != "host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable" {
		t.Skip("requires isolated extended database")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := newSettlementFixture(t, db, 5*time.Second)
	f.receive("bridged", f.caller, f.station, f.dispatch, "accepted")
	f.exec("RESET ROLE")
	sup, review := settlementUUID(t), settlementUUID(t)
	var session [32]byte
	f.exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
 VALUES ($1,$2,'monitor@example.test','Monitor','supervisor',decode('00','hex'),decode('00','hex')),
 ($1,$3,'review@example.test','Review','quality',decode('00','hex'),decode('00','hex'))`, f.b.tenant, sup, review)
	f.exec("INSERT INTO v2_identity.sessions VALUES($1,$2,$3,now()+interval '1 hour')", f.b.tenant, session[:], sup)
	f.exec("INSERT INTO v2_routing.queue_members VALUES($1,$2,$3)", f.b.tenant, f.b.queue, f.agent)
	f.exec("INSERT INTO v2_operations.supervisor_queues VALUES($1,$2,$3)", f.b.tenant, sup, f.b.queue)
	var rev int64
	f.scan("SELECT revision FROM v2_routing.interactions WHERE id=$1", []any{f.interaction}, &rev)
	if err = f.tx.Commit(); err != nil {
		t.Fatal(err)
	}
	defer db.Exec("UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp() WHERE generation=$1", f.b.id)
	restricted, err := sql.Open("pgx", dsn+" role=v2_routing")
	if err != nil {
		t.Fatal(err)
	}
	defer restricted.Close()
	s := New(restricted)
	ctx := f.ctx
	admin := settlementUUID(t)
	if err = s.MediaGrant(ctx, f.b.tenant, admin, sup, f.b.queue, "listen", true); err != nil {
		t.Fatal(err)
	}
	if err = s.MediaGrant(ctx, f.b.tenant, admin, review, f.b.queue, "survey", true); err != nil {
		t.Fatal(err)
	}
	choices, err := s.MonitorChoices(ctx, f.b.tenant, sup)
	if err != nil || len(choices) != 1 {
		t.Fatal(choices, err)
	}
	attempt := choices[0].Attempt
	digest := strings.Repeat("c", 64)
	if s.Monitor(ctx, f.b.tenant, sup, attempt, "coach", digest, session) == nil {
		t.Fatal("privilege escalation")
	}
	if err = s.Monitor(ctx, f.b.tenant, sup, attempt, "listen", digest, session); err != nil {
		t.Fatal(err)
	}
	station := f.fact("station", settlementUUID(t), "", time.Now())
	station.TokenDigest = digest
	if r, err := s.Receive(ctx, station); err != nil || r.Outcome != "accepted" {
		t.Fatal(r, err)
	}
	q := voicewire.Claim{Version: 1, Binding: f.b.id, Observation: f.observation, Core: f.core}
	for _, start := range []bool{true, false} {
		v, err := s.MonitorClaim(ctx, q)
		if err != nil || !v.Valid() || v.Start != start || v.Observer != station.Leg {
			t.Fatal(v, err)
		}
	}
	if _, err = db.Exec("DELETE FROM v2_operations.supervisor_queues WHERE supervisor_id=$1", sup); err != nil {
		t.Fatal(err)
	}
	if v, err := s.MonitorClaim(ctx, q); err != nil || v.Valid() {
		t.Fatal("revoked", v, err)
	}
	req := settlementUUID(t)
	if !s.SurveyAvailable(ctx, f.b.tenant, f.agent, f.interaction) {
		t.Fatal("survey unavailable")
	}
	if err = s.EndWithSurvey(ctx, f.b.tenant, f.agent, f.interaction, rev, req, true); err != nil {
		t.Fatal(err)
	}
	if err = s.EndWithSurvey(ctx, f.b.tenant, f.agent, f.interaction, rev, req, false); err == nil {
		t.Fatal("changed consent")
	}
	if v, err := s.ClaimEnd(ctx, q); err != nil || !v.Survey {
		t.Fatal(v, err)
	}
	if _, err = s.Receive(ctx, f.fact("station_end", f.station, "", time.Now())); err != nil {
		t.Fatal(err)
	}
	e := f.fact("end", f.caller, "", time.Now())
	e.Survey = "2"
	for i := 0; i < 2; i++ {
		if _, err = s.Receive(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if rows, err := s.SurveyReviews(ctx, f.b.tenant, review); err != nil || len(rows) != 1 || rows[0].Outcome != "Needs review" {
		t.Fatal(rows, err)
	}
	if rows, err := s.SurveyReviews(ctx, f.b.tenant, sup); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if s.ReviewSurvey(ctx,f.b.tenant,sup,f.interaction)==nil{t.Fatal("foreign review")}
	if err=s.ReviewSurvey(ctx,f.b.tenant,review,f.interaction);err!=nil{t.Fatal(err)}
	if s.ReviewSurvey(ctx,f.b.tenant,review,f.interaction)==nil{t.Fatal("duplicate review")}
	if rows,err:=s.SurveyReviews(ctx,f.b.tenant,review);err!=nil||len(rows)!=1||rows[0].Outcome!="Reviewed"{t.Fatal(rows,err)}
}
