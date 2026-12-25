package workspacewire

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpgrade(t *testing.T) {
	const origin = "https://agent.test"
	req := httptest.NewRequest("GET", origin+"/api/agent/updates/stream", nil)
	proof := strings.Repeat("A", 95)
	req.Header.Set("Origin", origin)
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Connection", "keep-alive, Upgrade")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "AAAAAAAAAAAAAAAAAAAAAA==")
	req.Header.Set("Sec-WebSocket-Protocol", Protocol+", ticket."+proof)
	if got, ok := Upgrade(req, origin); !ok || got != proof {
		t.Fatal("valid upgrade refused")
	}
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.TLS = nil },
		func(r *http.Request) { r.URL.RawQuery = "ticket=secret" },
		func(r *http.Request) { r.URL.Path += "/" },
		func(r *http.Request) { r.Header.Add("Origin", origin) },
		func(r *http.Request) { r.Header.Add("Authorization", "unexpected") },
		func(r *http.Request) { r.Header.Add("Sec-WebSocket-Protocol", Protocol) },
		func(r *http.Request) { r.Header.Set("Connection", "Upgrade, Cookie") },
		func(r *http.Request) { r.Header.Set("Sec-WebSocket-Key", "bad") },
		func(r *http.Request) { r.ContentLength = 1 },
	} {
		r := req.Clone(t.Context())
		change(r)
		if _, ok := Upgrade(r, origin); ok {
			t.Fatal("accepted malformed upgrade")
		}
	}
}
