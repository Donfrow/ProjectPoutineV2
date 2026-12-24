package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"net/http"
	"net/http/httptest"
	"os"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/mailbox"
	"projectpoutinev2/internal/mailbox/mailboxtest"
	"projectpoutinev2/internal/routing"
	"strings"
	"testing"
)

func TestMailboxSignedInPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	cfg, err := pgx.ParseConfig(dsn)
	if dsn == "" || err != nil || cfg.Database != "ppv2_offer_qa_next" {
		t.Skip("disposable database only")
	}
	ctx := t.Context()
	db := stdlib.OpenDB(*cfg)
	defer db.Close()
	login := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, e := c.Exec(ctx, "SET ROLE v2_identity"); return e }))
	defer login.Close()
	seed := func() (string, string, string) {
		var tenant, user string
		if err := db.QueryRowContext(ctx, "select gen_random_uuid(),gen_random_uuid()").Scan(&tenant, &user); err != nil {
			t.Fatal(err)
		}
		token := tenant + "." + strings.Repeat("a", 43)
		hash := sha256.Sum256([]byte(token))
		exec := func(q string, args ...any) {
			if _, e := db.ExecContext(ctx, q, args...); e != nil {
				t.Fatal(e)
			}
		}
		exec("INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES ($1,$2,'Mailbox',decode('00','hex'))", tenant, "mail-"+tenant)
		exec("INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES ($1,$2,'agent@mail.invalid','Mail agent','agent',decode('00','hex'),decode('00','hex'))", tenant, user)
		exec("INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')", tenant, user, hash[:])
		return tenant, user, token
	}
	tenant, user, token := seed()
	_, _, foreign := seed()
	lab, err := mailboxtest.New(tenant, user)
	if err != nil {
		t.Fatal(err)
	}
	defer lab.Close()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	routerDB := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, err := c.Exec(ctx, "SET ROLE v2_routing"); return err }))
	defer routerDB.Close()
	router := routing.New(routerDB)
	queue, err := router.CreateQueue(ctx, tenant, "Mail")
	check(err)
	check(router.AddMember(ctx, tenant, queue.ID, user))
	lab.Config.Router = router
	lab.Config.Queue = queue.ID
	lab.Config.Assigned = nil
	lab.Inbox(11, mailboxtest.Mail{UID: 8, Arrival: lab.Config.Baseline, Verified: "caller@fixture.invalid", Raw: "From: caller@fixture.invalid\r\nMessage-ID: <a@fixture.invalid>\r\nSubject: help\r\n\r\nhello"})
	box, err := mailbox.Open(t.TempDir(), lab.Config)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	if err = box.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	task := box.FirstTask(ctx)
	if task == "" {
		t.Fatal("missing task")
	}
	app := &application{host: "localhost", origin: "https://localhost", identity: identity.New(login), mailbox: box}
	work, err := router.EnqueueMailbox(ctx, tenant, queue.ID, task)
	check(err)
	h := app.routes()
	send := func(cookie, req, status string, expected int) string {
		r := httptest.NewRequest("POST", fmt.Sprintf("https://localhost/api/agent/email/%s/replies", work.ID), strings.NewReader(fmt.Sprintf(`{"requestId":"%s","text":"Welcome"}`, req)))
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		r.Header.Set("Origin", app.origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var result map[string]string
		if w.Code != expected || expected == 200 && (json.Unmarshal(w.Body.Bytes(), &result) != nil || result["status"] != status) {
			t.Fatalf("reply %d %s", w.Code, w.Body)
		}
		return result["messageId"]
	}
	send(foreign, "req1", "", 404)
	send(token, "req1", "", 404)
	// A committed enqueue with no local response must be reused.
	lab.Inbox(11, mailboxtest.Mail{UID: 9, Arrival: lab.Config.Baseline, Verified: "caller@fixture.invalid", Raw: "From: caller@fixture.invalid\r\nMessage-ID: <before@fixture.invalid>\r\nIn-Reply-To: <a@fixture.invalid>\r\n\r\nmore"})
	if err = box.Poll(ctx); err != mailbox.Busy {
		t.Fatal("advanced beyond uncertain route", err)
	}
	id, err := box.DispatchOne(ctx)
	check(err)
	if id != work.ID {
		t.Fatal("duplicate route")
	}
	if again, err := box.DispatchOne(ctx); err != nil || again != "" {
		t.Fatal("replayed dispatch")
	}
	_, err = router.SetAvailable(ctx, tenant, user, true)
	check(err)
	offer, err := router.Next(ctx, tenant, user)
	check(err)
	if offer.Work == nil || offer.Work.ID != id {
		t.Fatal("mail offer missing")
	}
	send(token, "req1", "", 404)
	active, err := router.Transition(ctx, tenant, user, id, "accept", offer.Work.Revision)
	check(err)
	check(box.Poll(ctx))
	msgsIn, err := box.Read(ctx, tenant, user, id)
	check(err)
	if len(msgsIn) != 2 {
		t.Fatal("pending UID was not recovered")
	}
	first := send(token, "req1", "sent", 200)
	send(token, "req1", "sent", 200)
	_, msgs := lab.Results()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "In-Reply-To: <before@fixture.invalid>") || !strings.Contains(msgs[0], "To: caller@fixture.invalid") {
		t.Fatal("wrong SMTP reply")
	}
	lab.Inbox(11, mailboxtest.Mail{UID: 10, Arrival: lab.Config.Baseline, Verified: "caller@fixture.invalid", Raw: "From: caller@fixture.invalid\r\nMessage-ID: <b@fixture.invalid>\r\nIn-Reply-To: " + first + "\r\nSubject: help\r\n\r\nhello again"})
	if err = box.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	lab.DropAck()
	second := send(token, "req2", "unknown", 200)
	send(token, "req3", "", 409)
	if err = box.Reconcile(ctx, tenant, second, "caller@fixture.invalid"); err != nil {
		t.Fatal(err)
	}
	send(token, "req2", "sent", 200)
	_, msgs = lab.Results()
	if len(msgs) != 2 || !strings.Contains(msgs[1], "In-Reply-To: <b@fixture.invalid>") {
		t.Fatal("unmatched recovery")
	}
	wrap, err := router.Transition(ctx, tenant, user, id, "wrap", active.Work.Revision)
	check(err)
	_, err = router.Transition(ctx, tenant, user, id, "complete", wrap.Work.Revision)
	check(err)
	send(token, "req4", "", 404)
	lab.Inbox(11, mailboxtest.Mail{UID: 11, Arrival: lab.Config.Baseline, Verified: "caller@fixture.invalid", Raw: "From: caller@fixture.invalid\r\nMessage-ID: <c@fixture.invalid>\r\nIn-Reply-To: " + second + "\r\nSubject: again\r\n\r\nmore"})
	check(box.Poll(ctx))
	next, err := box.DispatchOne(ctx)
	check(err)
	if next == "" || next == id {
		t.Fatal("missing successor after terminal thread")
	}
	lab.Inbox(11, mailboxtest.Mail{UID: 12, Arrival: lab.Config.Baseline, Verified: "caller@fixture.invalid", Raw: "From: caller@fixture.invalid\r\nMessage-ID: <d@fixture.invalid>\r\nIn-Reply-To: <a@fixture.invalid>\r\n\r\nagain"})
	check(box.Poll(ctx))
	if extra, e := box.DispatchOne(ctx); extra != "" || e != nil {
		t.Fatal("ancestor routed twice")
	}
}
