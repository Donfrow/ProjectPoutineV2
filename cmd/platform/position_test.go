package main

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/queueposition"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

func TestCallbackNextPositionHTTP(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires callback next database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "ppv2_offer_qa_next" {
		t.Skip("requires ppv2_offer_qa_next")
	}
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	open := func(role string) *sql.DB {
		db := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
			_, err := c.Exec(ctx, "SET ROLE "+role)
			return err
		}))
		t.Cleanup(func() { db.Close() })
		return db
	}
	app := &application{router: routing.New(open("v2_routing")), identity: identity.New(open("v2_identity"))}
	mux := http.NewServeMux()
	app.tenantRoutes(mux)
	var tenant, agent, queue, task, call string
	var leg routing.PositionLeg
	err = owner.QueryRowContext(ctx, `SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid()`).Scan(&tenant, &agent, &queue, &task, &call, &leg.Binding, &leg.Observation, &leg.Core, &leg.Leg)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := owner.ExecContext(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES ($1,$2,'Position',decode('00','hex'))`, tenant, "position-"+tenant)
	exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES ($1,$2,'agent@position.invalid','Position agent','agent',decode('00','hex'),decode('00','hex'))`, tenant, agent)
	token := tenant + "." + strings.Repeat("a", 43)
	hash := sha256.Sum256([]byte(token))
	exec(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')`, tenant, agent, hash[:])
	exec(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'Queue')`, tenant, queue)
	exec(`INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id) VALUES($1,$2,$3)`, tenant, queue, agent)
	exec(`INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled) VALUES($1,$2,$3,true)`, tenant, queue, leg.Binding)
	defer exec(`UPDATE v2_voice.bindings SET enabled=false,disabled_at=now() WHERE generation=$1`, leg.Binding)
	exec(`INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES ($1,$2,$3,$4,now())`, tenant, leg.Binding, queue, leg.Observation)
	exec(`INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg) VALUES($1,$2,$3,$4,$5,'parked',now()+interval '20 seconds',$6,$7)`, tenant, leg.Binding, queue, call, leg.Observation, leg.Core, leg.Leg)
	exec(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject,voice_deadline) SELECT tenant_id,queue_id,$2,'voice:'||id::text,'Local voice call',deadline FROM v2_voice.calls WHERE id=$1`, call, task)
	exec(`UPDATE v2_voice.calls SET interaction_id=$2 WHERE id=$1`, call, task)
	check := func(handler http.Handler, path string, payload any, cert string, status int) {
		t.Helper()
		data, _ := json.Marshal(payload)
		r := httptest.NewRequest("POST", "https://"+voicewire.ServerName+path, strings.NewReader(string(data)))
		r.Header.Set("Content-Type", "application/json")
		if cert != "" {
			r.TLS.PeerCertificates = []*x509.Certificate{{DNSNames: []string{cert}}}
		} else {
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s expected %d, got %d %s", path, status, w.Code, w.Body)
		}
		if status == 200 {
			var got queueposition.Result
			if json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Position != 1 || got.State != queueposition.Pending || strings.Contains(w.Body.String(), task) {
				t.Fatalf("unexpected position %s", w.Body)
			}
		}
	}
	ivr := voiceRoleHandler(http.HandlerFunc(app.ivrPosition))
	const path = "/internal/voice/v1/position"
	check(ivr, path, leg, voicewire.SwitchName, 200)
	check(ivr, path, leg, voicewire.BrowserName, 403)
	leg.Core = agent
	check(ivr, path, leg, voicewire.SwitchName, 404)
	req := map[string]string{"taskId": task}
	check(mux, "/api/agent/position", req, "", 200)
	exec(`DELETE FROM v2_routing.queue_members WHERE tenant_id=$1`, tenant)
	check(mux, "/api/agent/position", req, "", 404)
	exec(`UPDATE v2_identity.users SET role='supervisor' WHERE tenant_id=$1`, tenant)
	check(mux, "/api/agent/position", req, "", 403)
	exec(`DELETE FROM v2_identity.sessions WHERE tenant_id=$1`, tenant)
	check(mux, "/api/agent/position", req, "", 401)
}
