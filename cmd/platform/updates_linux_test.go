package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/routing"
)

// TOK-6, GWY-2, ACD-9. One ticket, two independent gateway instances
// and connection pools. The regular fixture uses split Live Supervision.
func testUpdates(t *testing.T, f coreFixture) {
	t.Helper()
	ctx := t.Context()
	cfg, err := pgx.ParseConfig(coreFixtureDSN + "postgres")
	coreCheck(t, err)
	role := func(name string) *sql.DB {
		db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "SET ROLE "+name)
			return err
		}))
		t.Cleanup(func() { db.Close() })
		return db
	}
	authDB := role("v2_identity")
	auth := identity.New(authDB)
	db := role("v2_routing")
	peer := &application{updatesEnabled: true, identity: auth, router: routing.NewSessionRouter(db, nil), routingDB: db}
	server := httptest.NewUnstartedServer(peer.routes())
	peer.host = server.Listener.Addr().String()
	peer.origin = "https://" + peer.host
	server.StartTLS()
	defer server.Close()
	for _, db := range []*sql.DB{authDB, role("v2_core_session")} {
		if _, err := db.ExecContext(ctx, "SELECT * FROM v2_identity.update_tickets"); err == nil {
			t.Fatal("ticket records directly visible to runtime user")
		}
	}

	const mint = "agent/updates/ticket"
	const redeem = "agent/updates/redeem"
	const supMint = "supervisor/updates/ticket"
	const supRedeem = "supervisor/updates/redeem"
	issue := func(cookie, path, body string) workspaceTicket {
		t.Helper()
		var ticket workspaceTicket
		f.call(cookie, path, body, 200, &ticket)
		if len(ticket.Ticket) != 43 || !ids(ticket.UserID, ticket.TenantID) {
			t.Fatal("invalid ticket response")
		}
		return ticket
	}
	payload := func(ticket workspaceTicket) string { return fmt.Sprintf(`{"ticket":%q}`, ticket.Ticket) }
	var me struct {
		Updates bool `json:"workspaceUpdates"`
	}
	f.call(f.member, "session", "", 200, &me)
	if !me.Updates {
		t.Fatal("gateway omitted update capability")
	}
	f.call("", mint, "{}", 401, nil)
	f.call(f.admin, mint, "{}", 403, nil)
	f.call(f.member, supMint, "{}", 403, nil)
	f.call(f.member+"; "+f.member, mint, "{}", 401, nil)
	f.call(f.member, mint+"?ticket=invalid", "{}", 404, nil)
	f.call(f.member, mint, `{"role":"supervisor"}`, 400, nil)
	f.call(f.member, mint, `{"voiceId":"invalid"}`, 422, nil)
	f.call(f.boss, supMint, fmt.Sprintf(`{"voiceId":%q}`, f.task), 422, nil)
	f.call(f.member, redeem, `{"ticket":"bad"}`, 403, nil)
	f.call(f.member, redeem, strings.Repeat("x", 513), 413, nil)
	duplicate := coreQARequest(f.base, f.member, mint, "{}")
	duplicate.Header.Add("Origin", f.base)
	coreQAResponse(t, f.client, duplicate, 403, nil)

	// Two additional valid Agent cookies. One shares the original subject
	// but belongs to a different login and the other is in another tenant.
	password := os.Getenv("V2_TASKROUTER_QA")
	_, err = auth.CreateAgent(ctx, f.other, identity.AccountInput{DisplayName: "Update Agent", Email: "agent@updates.invalid", Password: password})
	coreCheck(t, err)
	_, foreign, err := auth.Login(ctx, "core-second", "agent@updates.invalid", password)
	coreCheck(t, err)
	_, other, err := auth.Login(ctx, "core-first", "agent@core.invalid", password)
	coreCheck(t, err)
	sibling := sessionCookie + "=" + other
	defer auth.Logout(ctx, foreign)
	ticket := issue(f.member, mint, "{}")
	if ticket.TenantID != f.tenant {
		t.Fatal("wrong tenant binding")
	}
	f.call(sibling, redeem, payload(ticket), 403, nil)
	f.call(sessionCookie+"="+foreign, redeem, payload(ticket), 403, nil)
	f.call(f.boss, supRedeem, payload(ticket), 403, nil)
	f.call(f.boss, redeem, payload(ticket), 403, nil)

	// Both replicas authenticate independently. Only one may fetch a snapshot.
	start := make(chan struct{})
	outcome := make(chan int, 2)
	race := func(client *http.Client, base string) {
		<-start
		res, err := client.Do(coreQARequest(base, f.member, redeem, payload(ticket)))
		if err != nil {
			outcome <- 0
			return
		}
		defer res.Body.Close()
		var data map[string]any
		if json.NewDecoder(res.Body).Decode(&data) != nil || (res.StatusCode == 200 && data["available"] == nil) {
			outcome <- 0
			return
		}
		outcome <- res.StatusCode
	}
	go race(server.Client(), peer.origin)
	go race(f.client, f.base)
	close(start)
	a, b := <-outcome, <-outcome
	if !(a == 200 && b == 403 || a == 403 && b == 200) {
		t.Fatalf("competing gateways returned %d and %d", a, b)
	}
	f.call(f.member, redeem, payload(ticket), 403, nil)
	voice := issue(f.member, mint, fmt.Sprintf(`{"voiceId":%q}`, f.task))
	f.call(f.member, redeem, payload(voice), 403, nil)
	f.call(f.member, redeem, fmt.Sprintf(`{"ticket":%q,"voiceId":%q}`, voice.Ticket, f.task), 200, nil)

	// A permission change between issue and redemption must affect the
	// returned scope immediately, including the separately hosted service.
	sup := issue(f.boss, supMint, "{}")
	scope := func(queues string) {
		f.call(f.admin, "admin/operations/scopes", fmt.Sprintf(`{"supervisorId":%q,"queueIds":[%s]}`, sup.UserID, queues), 200, nil)
	}
	scope("")
	var snapshot operations.SupervisorSnapshot
	f.call(f.boss, supRedeem, payload(sup), 200, &snapshot)
	if len(snapshot.Queues) != 0 || len(snapshot.Agents) != 0 || snapshot.AsOf.IsZero() {
		t.Fatal("revoked scope visible in update")
	}
	scope(fmt.Sprintf("%q", f.queue))
	f.call(f.boss, supRedeem, payload(issue(f.boss, supMint, "{}")), 200, &snapshot)
	if len(snapshot.Queues) != 1 || len(snapshot.Agents) != 1 {
		t.Fatal("restored scope missing from update")
	}

	expiring := issue(sibling, mint, "{}")
	digest := sha256.Sum256([]byte(expiring.Ticket))
	_, err = f.db.ExecContext(ctx, `UPDATE v2_identity.update_tickets SET expires_at=clock_timestamp() WHERE ticket_hash=$1`, digest[:])
	coreCheck(t, err)
	f.call(sibling, redeem, payload(expiring), 403, nil)
	var last workspaceTicket
	for range 10 {
		last = issue(sibling, mint, "{}")
	}
	hash := sha256.Sum256([]byte(other))
	count := func(want int) {
		var got int
		coreCheck(t, f.db.QueryRowContext(ctx, `SELECT count(*) FROM v2_identity.update_tickets WHERE session_hash=$1`, hash[:]).Scan(&got))
		if got != want {
			t.Fatalf("expected %d outstanding tickets, got %d", want, got)
		}
	}
	count(8)
	testWorkspaceStreams(t, f, auth, db, sessionCookie+"="+foreign, sibling)
	coreCheck(t, auth.Logout(ctx, other))
	count(0)
	f.call(sibling, redeem, payload(last), 401, nil)
	f.call(f.member, redeem, payload(last), 403, nil)
	t.Log("GWY-2 bounded refresh: cross-replica consumption, session revocation, expiry, voice binding and fresh supervision scope passed")
}
