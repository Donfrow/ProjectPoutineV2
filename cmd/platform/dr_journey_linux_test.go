package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/routing"
)

// TestDRJourney runs only in the disposable restore container. Neither the
// connection target nor the saved cookie path is configurable by a client.
func TestDRJourney(t *testing.T) {
	phase := os.Getenv("V2_DR_PHASE")
	endpoint := "host=/var/run/postgresql port=5432"
	switch phase {
	case "before":
	case "journey":
		endpoint = "host=/tmp/dr/socket port=55432"
	default:
		t.Skip("requires the isolated recovery fixture")
	}
	ctx := t.Context()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	cfg, e := pgx.ParseConfig(endpoint + " dbname=ppv2_offer_qa_next user=postgres sslmode=disable")
	check(e)
	role := func(name string) *sql.DB {
		db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, e := c.Exec(ctx, "SET ROLE "+name); return e }))
		t.Cleanup(func() { db.Close() })
		return db
	}
	routerDB := role("v2_routing")
	app := &application{host: "localhost", origin: "https://localhost", identity: identity.New(role("v2_identity")), router: routing.New(routerDB), operations: operations.New(nil, nil, role("v2_ops_reporting")), hashSlots: make(chan struct{}, 4)}
	h := app.routes()
	call := func(method, path, body, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, app.origin+path, strings.NewReader(body))
		req.Header.Set("Origin", app.origin)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s expected %d, got %d", path, status, w.Code)
		}
		return w
	}
	const password = "private-dr-fixture-only"
	const slug = "drjourney"
	const tokenFile = "/tmp/dr/token"
	login := func(who string, status int) string {
		t.Helper()
		w := call("POST", "/api/login", fmt.Sprintf(`{"tenant":"%s","email":"%s@journey.invalid","password":"%s"}`, slug, who, password), "", status)
		if status != 200 {
			return ""
		}
		var s identity.Session
		check(json.Unmarshal(w.Body.Bytes(), &s))
		if s.TenantSlug != slug || s.Role != who {
			t.Fatal("incorrect workspace after login")
		}
		for _, c := range w.Result().Cookies() {
			if c.Name == sessionCookie && c.Secure && c.HttpOnly && c.Value != "" {
				return c.Value
			}
		}
		t.Fatal("missing signed-in cookie")
		return ""
	}
	if phase == "before" {
		tenant, e := identity.New(role("v2_operator")).CreateTenant(ctx, identity.TenantInput{Slug: slug, Name: "Recovery", DisplayName: "Admin", Email: "admin@journey.invalid", Password: password}, []byte(strings.Repeat("r", 64)))
		check(e)
		agent, e := app.identity.CreateAgent(ctx, tenant.ID, identity.AccountInput{Email: "agent@journey.invalid", DisplayName: "Agent", Password: password})
		check(e)
		_, e = app.identity.CreateStaff(ctx, tenant.ID, identity.AccountInput{Email: "reporting@journey.invalid", DisplayName: "Reporting", Password: password}, "reporting")
		check(e)
		queue, e := app.router.CreateQueue(ctx, tenant.ID, "Recovery")
		check(e)
		check(app.router.AddMember(ctx, tenant.ID, queue.ID, agent.ID))
		_, e = routing.InTenant(ctx, routerDB, tenant.ID, func(tx *sql.Tx) (int, error) {
			_, err := tx.ExecContext(ctx, `INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,revision,assigned_agent_id,offer_expires_at) VALUES ($1,$2,'dr-offered','Recovery offer','offered',1,$3,clock_timestamp()+interval '1 hour')`, tenant.ID, queue.ID, agent.ID)
			return 0, err
		})
		check(e)
		token := login("admin", 200)
		call("GET", "/api/session", "", token, 200)
		f, e := os.OpenFile(tokenFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		check(e)
		_, e = f.WriteString(token)
		check(e)
		check(f.Sync())
		check(f.Close())
		t.Log("DR_JOURNEY_BEFORE_OK")
		return
	}
	info, e := os.Lstat(tokenFile)
	check(e)
	if info.Mode() != 0600 || info.Size() < 40 || info.Size() > 256 {
		t.Fatal("invalid private cookie fixture")
	}
	token, e := os.ReadFile(tokenFile)
	check(e)
	call("GET", "/api/session", "", string(token), 401)
	login("agent", 401)
	admin := login("admin", 200)
	reporter := login("reporting", 200)
	var queue routing.Queue
	check(json.Unmarshal(call("POST", "/api/admin/queues", `{"name":"After restore"}`, admin, 201).Body.Bytes(), &queue))
	payload := fmt.Sprintf(`{"queueId":"%s","externalId":"dr-fresh","subject":"After restore"}`, queue.ID)
	call("POST", "/api/admin/interactions", payload, reporter, 403)
	var item routing.IntakeReceipt
	check(json.Unmarshal(call("POST", "/api/admin/interactions", payload, admin, 201).Body.Bytes(), &item))
	if item.ID == "" || item.State != "pending" || item.QueueID != queue.ID {
		t.Fatal("unexpected intake state")
	}
	var who identity.Session
	check(json.Unmarshal(call("GET", "/api/session", "", admin, 200).Body.Bytes(), &who))
	relay, projector := role("v2_event_relay"), role("v2_event_projector")
	var admitted time.Time
	for revision, kind := range []string{"task.received", "interaction.enqueued"} {
		ok, e := history.RelayOne(ctx, relay, who.TenantID, func(ctx context.Context, event history.Event) (int64, error) {
			if event.InteractionID != item.ID || event.Kind != kind || event.Revision != int64(revision) {
				return 0, fmt.Errorf("expected %s after restore", kind)
			}
			if revision == 0 {
				if event.EventID != item.EventID || !event.OccurredAt.Equal(item.ReceivedAt) {
					return 0, fmt.Errorf("receipt changed after restore")
				}
			} else {
				admitted = event.OccurredAt.UTC()
			}
			body, err := json.Marshal(event)
			if err != nil {
				return 0, err
			}
			seq := int64(21 + revision)
			return seq, history.Project(ctx, projector, event.Subject(), body, seq)
		})
		check(e)
		if !ok {
			t.Fatalf("%s did not reach the relay", kind)
		}
	}
	var report operations.Report
	day := admitted.Format(time.DateOnly)
	check(json.Unmarshal(call("GET", "/api/reporting?from="+day+"&to="+admitted.AddDate(0, 0, 1).Format(time.DateOnly)+"&zone=UTC", "", reporter, 200).Body.Bytes(), &report))
	if report.Version == "" || report.AsOf.IsZero() || report.Entered != 1 {
		t.Fatal("missing restored reporting snapshot")
	}
	t.Log("DR_JOURNEY_OK stale session and removed Agent denied, Admin intake and Reporting read verified")
}
