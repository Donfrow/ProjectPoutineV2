package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"net/http"
	"net/http/httptest"
	"os"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/sms"
	"strings"
	"testing"
	"time"
)

func TestDigitalSMSHTTP(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated database only")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Database != "ppv2_offer_qa_next" {
		t.Skip("isolated database only")
	}
	owner := stdlib.OpenDB(*cfg)
	defer owner.Close()
	role := func(name string) *sql.DB {
		db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, e := c.Exec(ctx, "SET ROLE "+name); return e }))
		t.Cleanup(func() { db.Close() })
		return db
	}
	app := application{sms: sms.New(role("v2_sms")), identity: identity.New(role("v2_identity")), smsKey: []byte(strings.Repeat("a", 32))}
	mux := http.NewServeMux()
	app.smsRoutes(mux)
	server := httptest.NewServer(mux)
	defer server.Close()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	var tenant, queue, actor, task string
	check(owner.QueryRow("SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid()").Scan(&tenant, &queue, &actor, &task))
	exec := func(q string, args ...any) { t.Helper(); _, e := owner.Exec(q, args...); check(e) }
	exec("INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES($1,$2,'Thread','x')", tenant, "http-"+tenant)
	exec("INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES($1,$2,'agent@lab.invalid','Agent','agent','x','x')", tenant, actor)
	exec("INSERT INTO v2_routing.queues VALUES($1,$2,'Thread')", tenant, queue)
	token := tenant + "." + strings.Repeat("a", 43)
	hash := sha256.Sum256([]byte(token))
	exec("INSERT INTO v2_identity.sessions VALUES ($1,$2,$3,now()+interval '1 hour')", tenant, hash[:], actor)
	b, e := app.sms.Create(t.Context(), tenant, actor, queue, "lab-one", "lab-number", true)
	check(e)
	path := smsHookPrefix + b.ID
	post := func(id, body, account string, signed bool, want int) string {
		t.Helper()
		payload, e := json.Marshal(sms.Delivery{Account: account, Destination: b.Destination, DeliveryID: id, Sender: "lab-contact", Text: body})
		check(e)
		request, e := http.NewRequest("POST", server.URL+path, strings.NewReader(string(payload)))
		check(e)
		stamp := fmt.Sprint(time.Now().Unix())
		mac := hmac.New(sha256.New, smsSigningKey(app.smsKey, b.ID))
		fmt.Fprintf(mac, "sms-fixture/v1\nPOST\n%s\n%s\n", path, stamp)
		if signed {
			mac.Write(payload)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("X-Poutine-Timestamp", stamp)
		request.Header.Set("X-Poutine-Signature", hex.EncodeToString(mac.Sum(nil)))
		res, e := server.Client().Do(request)
		check(e)
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("want %d got %d", want, res.StatusCode)
		}
		var receipt sms.Receipt
		if want == 202 {
			check(json.NewDecoder(res.Body).Decode(&receipt))
		}
		return receipt.ID
	}
	post("a", "hi", b.Account, false, 401)
	post("a", "hi", "lab-other", true, 404)
	root := post("a", "hi", b.Account, true, 202)
	if root == "" || post("a", "hi", b.Account, true, 202) != root {
		t.Fatal("lost retry")
	}
	post("a", "changed", b.Account, true, 409)
	exec("INSERT INTO v2_routing.interactions (tenant_id,id,queue_id,external_id,subject,state,assigned_agent_id) VALUES ($1,$2,$3,$4,'SMS','active',$5)", tenant, task, queue, "sms:"+root, actor)
	exec("UPDATE v2_sms.receipts SET interaction_id=$1 WHERE id=$2", task, root)
	post("b", "follow-up", b.Account, true, 202)
	read := func(want int) {
		req, e := http.NewRequest("GET", server.URL+"/api/agent/sms/"+task, nil)
		check(e)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		res, e := server.Client().Do(req)
		check(e)
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("agent read %d want %d", res.StatusCode, want)
		}
		if want == 200 {
			var v sms.Evidence
			check(json.NewDecoder(res.Body).Decode(&v))
			if len(v.Messages) != 2 || v.Messages[1].Text != "follow-up" {
				t.Fatal("transcript")
			}
		}
	}
	read(200)
	exec("DELETE FROM v2_identity.sessions WHERE tenant_id=$1", tenant)
	read(401)
}
