package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
	"projectpoutinev2/internal/workspacewire"
)

func TestPortalWorkspaceStream(t *testing.T) {
	const host = "acme.agent.localhost:28445"
	const path = "/api/agent/updates/stream"
	ticket := strings.Repeat("A", 95)
	// A real TLS upgrade through the production portal transport. Resolve only
	// the fixed upstream address to the anonymous test listener.
	owner := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/session" {
			fmt.Fprint(w, `{"tenantSlug":"acme","role":"agent"}`)
			return
		}
		proof, ok := workspacewire.Upgrade(r, upstream)
		if !ok || proof != ticket || r.URL.Path != path || r.Header.Get("Cookie") != testCookie || r.Header.Get("X-Ignore") != "" {
			t.Error("unsafe WS proxy request")
			w.WriteHeader(400)
			return
		}
		r.Header.Set("Sec-WebSocket-Protocol", workspacewire.Protocol)
		websocket.Server{Handler: func(c *websocket.Conn) {
			_ = websocket.Message.Send(c, "refresh")
		}}.ServeHTTP(w, r)
	}))
	defer owner.Close()
	tr := owner.Client().Transport.(*http.Transport).Clone()
	tr.TLSClientConfig.ServerName = "127.0.0.1"
	tr.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "localhost:28443" {
			t.Error("untrusted destination")
			return nil, http.ErrNotSupported
		}
		return (&net.Dialer{}).DialContext(ctx, network, owner.Listener.Addr().String())
	}
	defer tr.CloseIdleConnections()
	p := portal{client: &http.Client{Transport: tr}}
	released := make(chan struct{})
	portalServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Host = host
		state := *r.TLS
		state.ServerName = "acme.agent.localhost"
		r.TLS = &state
		p.ServeHTTP(w, r)
		if r.Header.Get("Origin") == "https://"+host {
			close(released)
		}
	}))
	defer portalServer.Close()
	for _, origin := range []string{"https://other.invalid", "https://" + host} {
		cfg, err := websocket.NewConfig("wss"+strings.TrimPrefix(portalServer.URL, "https")+path, origin)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Protocol = []string{workspacewire.Protocol, "ticket." + ticket}
		cfg.Header.Set("Cookie", testCookie)
		cfg.Header.Set("X-Ignore", "untrusted")
		cfg.TlsConfig = portalServer.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		ws, err := cfg.DialContext(ctx)
		cancel()
		if origin != "https://"+host {
			if err == nil {
				ws.Close()
				t.Fatal("foreign origin accepted")
			}
			continue
		}
		if err != nil {
			t.Fatal("portal upgrade failed", err)
		}
		defer ws.Close()
		_ = ws.SetDeadline(time.Now().Add(3 * time.Second))
		var msg string
		if websocket.Message.Receive(ws, &msg) != nil || msg != "refresh" || len(ws.Config().Protocol) != 1 || ws.Config().Protocol[0] != workspacewire.Protocol {
			t.Fatal("bad portal stream")
		}
		select {
		case <-released:
		case <-time.After(2 * time.Second):
			t.Fatal("silent browser held a portal slot after upstream EOF")
		}
	}
}
