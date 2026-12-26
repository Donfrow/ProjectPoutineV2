package voice

import (
	"bytes"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/routing"
	vm "projectpoutinev2/internal/voicemailreturn"
	"projectpoutinev2/internal/voicewire"
)

func TestReturnPostgres(t *testing.T) {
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
	tenant, agent, asset, id := f.b.tenant, settlementUUID(t), settlementUUID(t), settlementUUID(t)
	fp := bytes.Repeat([]byte{65}, 32)
	digest, _ := voicewire.StationDigest(strings.Repeat("b", 32))
	f.exec("RESET ROLE")
	f.exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
 VALUES ($1,$2,'return@example.test','Return','agent',decode('00','hex'),decode('00','hex'))`, tenant, agent)
	f.exec(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES ($1,$2,$3,clock_timestamp()+interval '1 minute')`, tenant, agent, fp)
	f.exec(`INSERT INTO v2_voice.voicemail_assets
 (tenant_id,id,call_id,binding,queue_id,observation_id,digest,nonce,sealed,recorded_at)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,clock_timestamp())`, tenant, asset, f.call, f.b.id, f.b.queue, f.observation, bytes.Repeat([]byte{34}, 32), bytes.Repeat([]byte{56}, 12), make([]byte, 16060))
	f.exec(`INSERT INTO v2_routing.interactions (tenant_id,id,queue_id,external_id,subject,state,revision,assigned_agent_id,work_kind)
 VALUES ($1,$2,$3,$4,'Local voicemail','active',3,$5,'voicemail')`, tenant, id, f.b.queue, "voicemail:"+asset, agent)
	f.exec(`UPDATE v2_voice.voicemail_assets SET interaction_id=$3 WHERE tenant_id=$1 AND id=$2`, tenant, asset, id)
	if err = f.tx.Commit(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		for _, query := range []string{
			"UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp() WHERE tenant_id=$1 AND enabled",
			"DELETE FROM v2_voice.voicemail_returns WHERE tenant_id=$1",
			"DELETE FROM v2_identity.sessions WHERE tenant_id=$1",
			"UPDATE v2_voice.voicemail_assets SET sealed=NULL,purged_at=clock_timestamp() WHERE tenant_id=$1 AND sealed IS NOT NULL",
		} {
			if _, err := db.Exec(query, tenant); err != nil {
				t.Error(err)
			}
		}
	}()
	restricted, err := sql.Open("pgx", dsn+" role=v2_routing")
	if err != nil {
		t.Fatal(err)
	}
	defer restricted.Close()
	s := New(restricted)
	ctx := f.ctx
	for _, bad := range []struct {
		agent    string
		revision int64
		key      []byte
	}{
		{f.agent, 3, fp}, {agent, 2, fp}, {agent, 3, bytes.Repeat([]byte{42}, 32)},
	} {
		if _, err := s.ReturnVoicemail(ctx, tenant, bad.agent, id, bad.revision, bad.key, digest); err != routing.ErrNotFound {
			t.Fatalf("wrong assignment or session %v", err)
		}
	}
	for range 2 {
		if state, err := s.ReturnVoicemail(ctx, tenant, agent, id, 3, fp, digest); err != nil || state != "requested" {
			t.Fatalf("request: %s %v", state, err)
		}
	}
	if _, err := s.ReturnVoicemail(ctx, tenant, agent, id, 2, fp, digest); err != routing.ErrNotFound {
		t.Fatalf("return replay ignored a stale acceptance: %v", err)
	}
	if _, err := s.ReturnVoicemail(ctx, tenant, agent, id, 3, fp, strings.Repeat("c", 64)); err != routing.ErrNotFound {
		t.Fatalf("return replay changed its station: %v", err)
	}
	claim := vm.Exchange{Binding: f.b.id, Observation: f.observation}
	p, err := s.ReturnExchange(ctx, claim)
	if err != nil || !p.ValidDial(time.Now()) || p.Recipient != f.call {
		t.Fatalf("dial permit: %v %v", p, err)
	}
	if duplicate, err := s.ReturnExchange(ctx, claim); err != nil || duplicate.Attempt != "" {
		t.Fatalf("second dial: %v %v", duplicate, err)
	}
	e := claim
	e.Attempt, e.RecipientLeg, e.Result = p.Attempt, p.RecipientLeg, "waiting"
	if q, err := s.ReturnExchange(ctx, e); err != nil || q.State != "waiting" {
		t.Fatalf("answer: %v %v", q, err)
	}
	e.Result = "poll"
	if q, err := s.ReturnExchange(ctx, e); err != nil || q.State != "waiting" || q.Station != "" {
		t.Fatalf("premature pickup: %v %v", q, err)
	}
	leg := settlementUUID(t)
	station := f.fact("station", leg, "", time.Now().UTC().Truncate(time.Microsecond))
	station.TokenDigest = digest
	if r, err := s.Receive(ctx, station); err != nil || r.Outcome != "accepted" {
		t.Fatalf("station: %v %v", r, err)
	}
	if q, err := s.ReturnExchange(ctx, e); err != nil || q.State != "joining" || q.Station != leg {
		t.Fatalf("join: %v %v", q, err)
	}
	e.Result, e.Station = "connected", f.station
	if _, err := s.ReturnExchange(ctx, e); err != routing.ErrConflict {
		t.Fatalf("wrong leg: %v", err)
	}
	e.Result = "unknown"
	if _, err := s.ReturnExchange(ctx, e); err != routing.ErrConflict {
		t.Fatalf("wrong station fenced the real attempt: %v", err)
	}
	e.Result = "connected"
	e.Station = leg
	if q, err := s.ReturnExchange(ctx, e); err != nil || q.State != "connected" {
		t.Fatalf("pickup: %v %v", q, err)
	}
	if state, err := s.ReturnVoicemail(ctx, tenant, agent, id, 3, fp, digest); err != nil || state != "connected" {
		t.Fatalf("replay: %s %v", state, err)
	}
	if duplicate, err := s.ReturnExchange(ctx, claim); err != nil || duplicate.Attempt != "" {
		t.Fatalf("redial: %v %v", duplicate, err)
	}
	if _, err := db.Exec("DELETE FROM v2_identity.sessions WHERE tenant_id=$1", tenant); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"", digest} {
		var revision int64
		if code != "" {
			revision = 3
		}
		if _, err := s.ReturnVoicemail(ctx, tenant, agent, id, revision, fp, code); err != routing.ErrNotFound {
			t.Fatalf("revoked session read a return attempt: %v", err)
		}
	}
}
