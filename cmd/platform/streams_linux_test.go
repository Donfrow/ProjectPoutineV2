package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/workspacewire"
)

// The issuing gateway and both competing listeners share only PostgreSQL
// and a disposable signing key. Use real TLS, WebSocket and session paths.
func testWorkspaceStreams(t *testing.T, f coreFixture, auth *identity.Store, db *sql.DB, foreign, sibling string) {
	t.Helper()
	key := filepath.Join(t.TempDir(), "current")
	rotate := func() { b := make([]byte, 32); rand.Read(b); coreCheck(t, os.WriteFile(key, b, 0600)) }
	rotate()
	launch := func() *httptest.Server {
		ctx, cancel := context.WithCancel(t.Context())
		h := newWorkspaceStreams(key)
		joined := make(chan struct{})
		go func() { defer close(joined); h.listen(ctx, db) }()
		t.Cleanup(func() { cancel(); <-joined })
		deadline := time.Now().Add(3 * time.Second)
		for {
			h.mu.Lock()
			ready := h.ready
			h.mu.Unlock()
			if ready {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("workspace listener unavailable")
			}
			time.Sleep(15 * time.Millisecond)
		}
		app := &application{updatesEnabled: true, streams: h, identity: auth}
		srv := httptest.NewUnstartedServer(app.routes())
		app.host = srv.Listener.Addr().String()
		app.origin = "https://" + app.host
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv
	}
	a, b := launch(), launch()
	mint := func(cookie, role string) workspaceTicket {
		var out workspaceTicket
		coreQAResponse(t, a.Client(), coreQARequest(a.URL, cookie, role+"/updates/ticket", `{"stream":true}`), 200, &out)
		if len(out.Ticket) != 95 {
			t.Fatal("missing stream ticket")
		}
		return out
	}
	dial := func(server *httptest.Server, role, cookie, origin, proof string) *websocket.Conn {
		cfg, err := websocket.NewConfig("wss"+strings.TrimPrefix(server.URL, "https")+"/api/"+role+"/updates/stream", origin)
		if err != nil {
			return nil
		}
		cfg.Protocol = []string{workspacewire.Protocol, "ticket." + proof}
		cfg.Header.Set("Cookie", cookie)
		cfg.TlsConfig = server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()
		ws, err := cfg.DialContext(ctx)
		if err != nil {
			return nil
		}
		if len(ws.Config().Protocol) != 1 || ws.Config().Protocol[0] != workspacewire.Protocol {
			ws.Close()
			return nil
		}
		return ws
	}
	frame := func(ws *websocket.Conn, revision int) {
		t.Helper()
		var event struct {
			Type     string
			Revision int
		}
		coreCheck(t, ws.SetReadDeadline(time.Now().Add(3*time.Second)))
		coreCheck(t, websocket.JSON.Receive(ws, &event))
		if event.Type != "refresh" || event.Revision != revision {
			t.Fatalf("expected refresh %d", revision)
		}
	}
	ticket := mint(f.member, "agent")
	for _, tc := range []struct{ role, cookie, origin string }{
		{"agent", foreign, a.URL}, {"agent", sibling, a.URL}, {"agent", f.member, "https://foreign.invalid"}, {"supervisor", f.boss, a.URL},
	} {
		if ws := dial(a, tc.role, tc.cookie, tc.origin, ticket.Ticket); ws != nil {
			ws.Close()
			t.Fatal("wrong binding admitted")
		}
	}
	start := make(chan struct{})
	results := make(chan *websocket.Conn, 2)
	for _, srv := range []*httptest.Server{a, b} {
		go func() { <-start; results <- dial(srv, "agent", f.member, srv.URL, ticket.Ticket) }()
	}
	close(start)
	ws, other := <-results, <-results
	if ws == nil {
		ws, other = other, ws
	}
	if ws == nil || other != nil {
		t.Fatal("expected exactly one upgrade across gateways")
	}
	defer ws.Close()
	frame(ws, 1)
	// A committed update wakes the assigned browser; rollback cannot publish.
	tx, err := f.db.BeginTx(t.Context(), nil)
	coreCheck(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(t.Context(), "SELECT set_config('app.current_tenant',$1,true)", f.tenant)
	coreCheck(t, err)
	_, err = tx.ExecContext(t.Context(), "UPDATE v2_routing.queue_members SET slot_enabled=slot_enabled WHERE tenant_id=$1 AND queue_id=$2", f.tenant, f.queue)
	coreCheck(t, err)
	coreCheck(t, tx.Commit())
	frame(ws, 2)
	if ws := dial(a, "agent", f.member, a.URL, ticket.Ticket); ws != nil {
		ws.Close()
		t.Fatal("socket replay succeeded")
	}
	sup := mint(f.boss, "supervisor")
	peer := dial(b, "supervisor", f.boss, b.URL, sup.Ticket)
	if peer == nil {
		t.Fatal("supervisor cross-instance redemption failed")
	}
	defer peer.Close()
	frame(peer, 1)
	scope := func(queues string) {
		f.call(f.admin, "admin/operations/scopes", fmt.Sprintf(`{"supervisorId":%q,"queueIds":[%s]}`, sup.UserID, queues), 200, nil)
	}
	scope("")
	frame(peer, 2)
	scope(fmt.Sprintf("%q", f.queue))
	old := mint(f.member, "agent")
	rotate()
	if ws := dial(a, "agent", f.member, a.URL, old.Ticket); ws != nil {
		ws.Close()
		t.Fatal("retired key accepted")
	}
	// Reconnect on a freshly issued ticket, then revoke the active login.
	fresh := mint(foreign, "agent")
	live := dial(b, "agent", foreign, b.URL, fresh.Ticket)
	if live == nil {
		t.Fatal("reconnection failed")
	}
	defer live.Close()
	frame(live, 1)
	_, token, _ := strings.Cut(foreign, "=")
	coreCheck(t, auth.Logout(t.Context(), token))
	coreCheck(t, live.SetReadDeadline(time.Now().Add(7*time.Second)))
	var event string
	if err := websocket.Message.Receive(live, &event); err == nil || strings.Contains(err.Error(), "timeout") {
		t.Fatal("revoked connection was not closed")
	}
	t.Log("GWY-2 SEC-14 stream upgrade race, role, origin, rotation, notification, scope and revocation passed")
}
