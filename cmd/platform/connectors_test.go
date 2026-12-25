package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/mailbox/mailboxtest"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/whatsapp"
	"strings"
	"testing"
	"time"
)

func TestStandaloneConnectorsPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	cfg, err := pgx.ParseConfig(dsn)
	if dsn == "" || err != nil || cfg.Database != "ppv2_offer_qa_next" {
		t.Skip("disposable database only")
	}
	ctx := t.Context()
	db := stdlib.OpenDB(*cfg)
	defer func() { db.Close() }()
	login := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, e := c.Exec(ctx, "SET ROLE v2_identity"); return e }))
	defer func() { login.Close() }()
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
	otherTenant, _, foreign := seed()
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
	defer func() { routerDB.Close() }()
	router := routing.New(routerDB)
	queue, err := router.CreateQueue(ctx, tenant, "Mail")
	check(err)
	check(router.AddMember(ctx, tenant, queue.ID, user))
	otherQueue, err := router.CreateQueue(ctx, otherTenant, "Independent inbox")
	check(err)
	admin := tenant + "." + strings.Repeat("z", 43)
	adminHash := sha256.Sum256([]byte(admin))
	_, err = db.ExecContext(ctx, `WITH u AS (INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
	VALUES ($1,gen_random_uuid(),'admin@mail.invalid','Mailbox admin','admin',decode('00','hex'),decode('00','hex')) RETURNING id)
	INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) SELECT $1,id,$2,now()+interval '1 hour' FROM u`, tenant, adminHash[:])
	check(err)

	app := &application{host: "localhost", origin: "https://localhost", identity: identity.New(login), router: router, routingDB: routerDB}
	root := t.TempDir()
	check(os.Chmod(root, 0700))
	archives := t.TempDir()
	file := filepath.Join(t.TempDir(), "config.json")
	restore := func(t *testing.T) {
		j := jointFixture{cfg: cfg, db: &db, login: &login, work: &routerDB, file: file, sessions: []*string{&token, &foreign, &admin}}
		root = restoreStandaloneState(t, archives, root, j)
		router = routing.New(routerDB)
		app.identity, app.router, app.routingDB = identity.New(login), router, routerDB
	}
	defer app.closeConnectors()
	activate := func(config string) {
		check(os.WriteFile(file, []byte(config), 0600))
		check(app.loadConnectors(file, root))
	}
	secret := strings.Repeat("x", 32)
	var configs []map[string]any
	for i, kind := range []string{"whatsapp", "customApi", "mail"} {
		t.Run(kind, func(t *testing.T) {
			defer app.closeConnectors()
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
			var body, signature, prefix string
			var options any
			switch kind {
			case "whatsapp":
				options = map[string]string{"business": "123", "phone": "456", "secret": secret, "verifyToken": strings.Repeat("v", 32)}
				signature = "X-Hub-Signature-256"
				body = fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"123","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"456"},"messages":[{"id":"m1","from":"99","timestamp":"%d","type":"text","text":{"body":"hello"}}]}}]}]}`, time.Now().Unix())
			case "customApi":
				options = map[string]string{"account": "account", "taskType": "support", "keyHex": hex.EncodeToString([]byte(secret))}
				signature = "X-Custom-Signature"
				prefix = "v1\nPOST\n/webhooks/custom-api/" + tenant + "/" + id + "\naccount\nsupport\n"
				body = fmt.Sprintf(`{"version":1,"recipient":"account","events":[{"kind":"message","id":"one","customer":"a","timestamp":%d,"text":"hello"}]}`, time.Now().Unix())
			case "mail":
				server := httptest.NewTLSServer(nil)
				ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
				server.Close()
				m := lab.Config
				options = map[string]any{"address": "inbox@example.org", "user": m.User, "password": m.Password, "imap": m.IMAP, "imapServerName": "example.com", "smtp": m.SMTP, "smtpServerName": "example.com", "baseline": m.Baseline, "caPEM": string(ca)}
				lab.Inbox(11, mailboxtest.Mail{UID: 1, Arrival: m.Baseline, Raw: "From: sender@example.org\r\nMessage-ID: <1@example.org>\r\nSubject: Help\r\n\r\nhello"})
			}
			bindings := []any{map[string]any{"tenant": tenant, "id": id, "queue": queue.ID, kind: options}}
			otherSecret := strings.Repeat("y", 32)
			if kind != "mail" {
				second := map[string]string{"account": "second", "taskType": "support", "keyHex": hex.EncodeToString([]byte(otherSecret))}
				if kind == "whatsapp" {
					second = map[string]string{"business": "321", "phone": "654", "secret": otherSecret, "verifyToken": strings.Repeat("z", 32)}
				}
				bindings = append(bindings, map[string]any{"tenant": otherTenant, "id": fmt.Sprintf("00000000-0000-4000-8000-%012d", i+10), "queue": otherQueue.ID, kind: second})
			}
			raw, err := json.Marshal(map[string]any{"version": 1, "bindings": bindings})
			check(err)
			if kind == "mail" {
				// Use a separate state root so the refused identity never
				// shares a cursor with the trusted mailbox.
				rejected := t.TempDir()
				check(os.Chmod(rejected, 0700))
				check(os.WriteFile(file, []byte(strings.Replace(string(raw), `"imapServerName":"example.com"`, `"imapServerName":"wrong.example.org"`, 1)), 0600))
				check(app.loadConnectors(file, rejected))
				if app.connectors[0].cycle(ctx, app) != "mail polling failed" {
					t.Fatal("untrusted mailbox accepted")
				}
				app.closeConnectors()
				if fetched, sent := lab.Results(); len(fetched)+len(sent) != 0 {
					t.Fatal("mail effect before TLS verification")
				}
			}
			activate(string(raw))
			c := app.connectors[0]
			if !c.enabled(ctx, app) {
				t.Fatal("unavailable tenant or queue")
			}
			req := func(method, path, cookie, key string, want int) string {
				t.Helper()
				server := httptest.NewTLSServer(app.routes())
				defer server.Close()
				r, err := http.NewRequestWithContext(ctx, method, server.URL+path, strings.NewReader(body))
				check(err)
				r.Host = app.host
				if cookie != "" {
					r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
					if method == "POST" && key == "" {
						r.Header.Set("Origin", "https://localhost")
						r.Header.Set("Content-Type", "application/json")
					}
				}
				if key != "" {
					mac := hmac.New(sha256.New, []byte(key))
					mac.Write([]byte(prefix + body))
					r.Header.Set(signature, "sha256="+hex.EncodeToString(mac.Sum(nil)))
				}
				client := server.Client()
				client.Timeout = 10 * time.Second
				client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
				response, err := client.Do(r)
				check(err)
				defer response.Body.Close()
				if response.StatusCode != want {
					t.Fatalf("%s %s got %d want %d", method, path, response.StatusCode, want)
				}
				data, err := io.ReadAll(response.Body)
				check(err)
				return string(data)
			}
			secondAccount := func() {
				t.Helper()
				peer := app.connectors[1]
				original, originalPrefix := body, prefix
				if kind == "whatsapp" {
					body = strings.Replace(body, `"456"`, `"654"`, 1)
					req("POST", c.path, "", secret, 403)
					body = strings.Replace(body, `"123"`, `"321"`, 1)
				} else {
					body = strings.Replace(body, `"account"`, `"second"`, 1)
					req("POST", c.path, "", secret, 403)
					prefix = "v1\nPOST\n" + peer.path + "\nsecond\nsupport\n"
				}
				req("POST", peer.path, "", secret, 403)
				req("POST", peer.path, "", otherSecret, 200)
				body, prefix = original, originalPrefix
				if peer.cycle(ctx, app) != "ready" {
					t.Fatal("peer routing failed")
				}
			}
			req("GET", "/api/admin/connectors", token, "", 403)
			if len(app.connectors) > 1 {
				app.connectors[1].status.Store("foreign")
			}
			expected := map[string]string{"mail": "not configured", "whatsapp": "not configured", "customApi": "not configured"}
			expected[kind] = "starting"
			statusJSON, err := json.Marshal(expected)
			check(err)
			if strings.TrimSpace(req("GET", "/api/admin/connectors", admin, "", 200)) != string(statusJSON) {
				t.Fatal("unexpected admin status")
			}
			if c.inbox != nil {
				req("POST", c.path, "", "bad", 403)
				req("POST", c.path, token, secret, 403)
				req("POST", c.path+"/extra", "", secret, 404)
				req("POST", "/api/admin/interactions", "", secret, 403)
				_, err = db.ExecContext(ctx, "UPDATE v2_identity.tenants SET active=false WHERE id=$1", tenant)
				check(err)
				req("POST", c.path, "", secret, 503)
				_, err = db.ExecContext(ctx, "UPDATE v2_identity.tenants SET active=true WHERE id=$1", tenant)
				check(err)
				req("POST", c.path, "", secret, 200)
				secondAccount()
				app.closeConnectors()
				activate(string(raw))
				c = app.connectors[0]
				req("POST", c.path, "", secret, 200)
				secondAccount()
			}
			configs = append(configs, map[string]any{"tenant": tenant, "id": id, "queue": queue.ID, kind: options})
			run, stop := context.WithTimeout(ctx, 5*time.Second)
			go c.run(run, app)
			for c.status.Load() == "starting" && run.Err() == nil {
				time.Sleep(10 * time.Millisecond)
			}
			stop()
			<-c.done
			if status := c.status.Load(); status != "ready" {
				t.Fatal(status)
			}
			app.closeConnectors()
			restore(t)
			activate(string(raw))
			c = app.connectors[0]
			if c.inbox != nil {
				req("POST", c.path, "", secret, 200)
				secondAccount()
				var count int
				check(db.QueryRowContext(ctx, "SELECT count(*) FROM v2_routing.interactions WHERE tenant_id=$1 AND queue_id=$2 AND external_id LIKE $3", otherTenant, otherQueue.ID, strings.ToLower(kind)+":%").Scan(&count))
				if count != 1 {
					t.Fatalf("peer routed %d tasks after replay", count)
				}
			}
			if status := c.cycle(ctx, app); status != "ready" {
				t.Fatal(status)
			}
			_, err = router.SetAvailable(ctx, tenant, user, true)
			check(err)
			offer, err := router.Next(ctx, tenant, user)
			check(err)
			if offer.Work == nil {
				t.Fatal("missing work")
			}
			task := offer.Work.ID
			path := "/api/agent/connectors/" + kind + "/" + task
			if kind == "mail" {
				path = "/api/agent/email/" + task
			}
			req("GET", path, token, "", 404)
			active, err := router.Transition(ctx, tenant, user, task, "accept", offer.Work.Revision)
			check(err)
			req("GET", path, foreign, "", 404)
			if !strings.Contains(req("GET", path, token, "", 200), "hello") {
				t.Fatal("missing transcript")
			}
			original := body
			if kind == "mail" {
				reply := func(id, text string, want int) string {
					t.Helper()
					body = fmt.Sprintf(`{"requestId":%q,"subject":"Help","text":%q}`, id, text)
					return req("POST", path+"/replies", token, "", want)
				}
				lab.DropAck()
				unknown := reply("req1", "response", 200)
				var result struct{ MessageID, Status string }
				check(json.Unmarshal([]byte(unknown), &result))
				if result.Status != "unknown" || result.MessageID == "" {
					t.Fatal("missing ambiguous send")
				}
				app.closeConnectors()
				restore(t)
				activate(string(raw))
				c = app.connectors[0]
				if c.cycle(ctx, app) != "ready" || reply("req1", "response", 200) != unknown {
					t.Fatal("lost pending SMTP outcome")
				}
				reply("req1", "changed", 409)
				reply("req2", "another", 409)
				check(c.box.Reconcile(ctx, tenant, result.MessageID, "sender@example.org"))
				if !strings.Contains(reply("req1", "response", 200), `"sent"`) {
					t.Fatal("SMTP reconciliation failed")
				}
				if fetched, sent := lab.Results(); len(fetched) != 1 || len(sent) != 1 {
					t.Fatalf("IMAP fetches %d SMTP sends %d", len(fetched), len(sent))
				}
			}
			if kind == "whatsapp" {
				replies := path + "/replies"
				if !strings.Contains(req("GET", replies, token, "", 200), `"reason":"receive-only"`) {
					t.Fatal("missing receive-only gate")
				}
				req("GET", replies, admin, "", 403)
				req("GET", replies, foreign, "", 404)
				reply := func(requestID, text string, revision int64, want int) string {
					t.Helper()
					body = fmt.Sprintf(`{"requestId":%q,"text":%q,"revision":%d}`, requestID, text, revision)
					return req("POST", replies, token, "", want)
				}
				rev := active.Work.Revision
				reply(user, "response", rev, 409)
				calls := 0
				c.whatsAppSender = func(_ context.Context, send whatsapp.Send, gate func(func() error) error) whatsapp.Outcome {
					if send.Recipient != "99" || send.Owner.User != user || send.Owner.Tenant != tenant || send.Owner.Connection != id {
						t.Error("wrong binding")
					}
					if gate(func() error { calls++; return nil }) != nil {
						return whatsapp.Outcome{Status: "failed"}
					}
					return whatsapp.Outcome{Status: "accepted", ProviderID: "wamid.delivery"}
				}
				reply(user, "response", rev+1, 404)
				body = fmt.Sprintf(`{"requestId":%q,"text":"response","revision":%d,"to":"99"}`, user, rev)
				req("POST", replies, token, "", 400)
				first := reply(user, "response", rev, 200)
				if !strings.Contains(first, `"accepted"`) || strings.Contains(first, "wamid") || first != reply(user, "response", rev, 200) {
					t.Fatal("replayed or unsafe acknowledgement")
				}
				reply(user, "changed", rev, 409)
				reply(task, "again", rev, 429)
				body = fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"123","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"456"},"statuses":[{"id":"wamid.delivery","recipient_id":"99","timestamp":"%d","status":"delivered"}]}}]}]}`, time.Now().Unix())
				req("POST", c.path, "", "bad", 403)
				req("POST", c.path, "", secret, 200)
				if calls != 1 || !strings.Contains(req("GET", replies, token, "", 200), `"delivered"`) {
					t.Fatal("duplicate send or missing delivery receipt")
				}
				body = original
				body = strings.NewReplacer("m1", "m2", "hello", "followup").Replace(body)
				req("POST", c.path, "", secret, 200)
				if c.cycle(ctx, app) != "ready" || !strings.Contains(req("GET", path, token, "", 200), "followup") {
					t.Fatal("follow-up missing")
				}
			}
			if c.inbox != nil {
				body = strings.Replace(original, "hello", "changed", 1)
				req("POST", c.path, "", secret, 409)
				if c.cycle(ctx, app) != "ready" {
					t.Fatal("conflicting replay disrupted dispatch")
				}
			}
			wrap, err := router.Transition(ctx, tenant, user, task, "wrap", active.Work.Revision)
			check(err)
			_, err = router.Transition(ctx, tenant, user, task, "complete", wrap.Work.Revision)
			check(err)
			if kind == "whatsapp" {
				req("GET", path+"/replies", token, "", 404)
			}
			req("GET", path, token, "", 404)
			var count int
			check(db.QueryRowContext(ctx, "select count(*) from v2_routing.interactions where tenant_id=$1", tenant).Scan(&count))
			if count != i+1 {
				t.Fatalf("unexpected dispatch count %d", count)
			}
			app.closeConnectors()
			check(os.WriteFile(file, []byte(strings.ReplaceAll(string(raw), queue.ID, user)), 0600))
			if app.loadConnectors(file, root) == nil {
				t.Fatal("state rebound to another queue")
			}
		})
	}
	if t.Failed() {
		return
	}
	bundle := func() string {
		raw, err := json.Marshal(map[string]any{"version": 1, "bindings": configs})
		check(err)
		return string(raw)
	}
	activate(bundle())
	if len(app.connectors) != 3 {
		t.Fatal("missing simultaneous bindings")
	}
	// A new message arriving after completion must get its own assignment.
	c := app.connectors[0]
	body := fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"123","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"456"},"messages":[{"id":"m3","from":"99","timestamp":"%d","type":"text","text":{"body":"next case"}}]}}]}]}`, time.Now().Unix())
	server := httptest.NewTLSServer(app.routes())
	defer server.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL+c.path, strings.NewReader(body))
	check(err)
	req.Host = app.host
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	out, err := server.Client().Do(req)
	check(err)
	out.Body.Close()
	server.Close()
	if out.StatusCode != 200 || c.cycle(ctx, app) != "ready" {
		t.Fatal("post-completion intake failed")
	}
	offer, err := router.Next(ctx, tenant, user)
	check(err)
	if offer.Work == nil {
		t.Fatal("new assignment missing")
	}
	task := offer.Work.ID
	_, err = router.Transition(ctx, tenant, user, task, "accept", offer.Work.Revision)
	check(err)
	lines, err := c.inbox.Transcript(ctx, router, queue.ID, task, user)
	check(err)
	if len(lines) != 1 || lines[0] != "next case" {
		t.Fatal("new task exposed a previous transcript")
	}
	app.closeConnectors()
	alias := map[string]any{}
	for k, v := range configs[2]["mail"].(map[string]any) {
		alias[k] = v
	}
	alias["address"] = "other@example.org"
	configs = append(configs, map[string]any{"id": user, "tenant": queue.ID, "queue": queue.ID, "mail": alias})
	check(os.WriteFile(file, []byte(bundle()), 0600))
	if app.loadConnectors(file, root) == nil || len(app.connectors) > 0 {
		t.Fatal("shared IMAP inbox accepted")
	}
	fmt.Println("CONNECTORS_OK")
}

func TestConnectorConfiguration(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "config.json")
	app := &application{}
	defer app.closeConnectors()
	if app.loadConnectors("", "") != nil || app.loadConnectors("", root) == nil {
		t.Fatal("invalid opt-in")
	}
	for _, bad := range []string{`{}`, `{"version":1,"bindings":null}`, `{"version":1,"version":1,"bindings":[]}`, `{"version":1,"bindings":[{}]}`, `{"version":1,"bindings":[],"other":1}`} {
		if os.WriteFile(file, []byte(bad), 0600) != nil || app.loadConnectors(file, root) == nil {
			t.Fatal("malformed file accepted")
		}
	}
	if os.WriteFile(file, []byte(`{"version":1,"bindings":[]}`), 0600) != nil || app.loadConnectors(file, root) != nil || len(app.connectors) != 0 {
		t.Fatal("empty account list failed")
	}
	app.system = true
	if app.loadConnectors(file, root) == nil {
		t.Fatal("system accepted connector config")
	}
}
