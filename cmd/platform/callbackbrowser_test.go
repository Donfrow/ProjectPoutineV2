package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"projectpoutinev2/internal/identity"
)

func TestCallbackBrowserPendingConfigurationAndDisabledRoutes(t *testing.T) {
	for _, test := range []struct {
		value              string
		voice, enabled, ok bool
	}{
		{"", true, false, true},
		{"false", false, false, true},
		{"true", true, true, true},
		{"true", false, false, false},
		{"TRUE", true, false, false},
	} {
		got, err := configuredCallbackBrowserPending(test.value, test.voice)
		if (err == nil) != test.ok || got != test.enabled {
			t.Fatalf("config %q with private voice %t returned %t, %v", test.value, test.voice, got, err)
		}
	}
	app := &application{host: "localhost:28443", origin: "https://localhost:28443"}
	handler := app.routes()
	for _, action := range []string{"start", "poll"} {
		req := httptest.NewRequest(http.MethodPost, app.origin+callbackBrowserPath+action, strings.NewReader(`{}`))
		req.Header.Set("Origin", app.origin)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusNotFound {
			t.Fatalf("disabled %s route returned %d", action, response.Code)
		}
	}
}

func TestCallbackBrowserPendingRejectsUntrustedInputBeforeRouting(t *testing.T) {
	const scope = `"attemptId":"00000000-0000-4000-8000-000000000001","interactionId":"00000000-0000-4000-8000-000000000002",` +
		`"revision":2,"requestId":"00000000-0000-4000-8000-000000000003"`
	candidateOffer := `v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 0\r\na=rtcp-mux\r\na=rtpmap:0 PCMU/8000\r\na=fingerprint:sha-256 ` +
		strings.Repeat("11:", 31) + `22\r\na=candidate:1 1 tcp 1 127.0.0.1 28572 typ host tcptype passive\r\n`
	app := &application{}
	for _, test := range []struct {
		name   string
		handle signedHandler
		body   string
		want   int
	}{
		{"invalid offer", app.startCallbackBrowser, `{` + scope + `,"sdp":"invalid offer"}`, http.StatusUnprocessableEntity},
		{"candidate offer", app.startCallbackBrowser, `{` + scope + `,"sdp":"` + candidateOffer + `"}`, http.StatusUnprocessableEntity},
		{"duplicate request ID", app.startCallbackBrowser, `{` + scope + `,"requestId":"00000000-0000-4000-8000-000000000004","sdp":"invalid offer"}`, http.StatusBadRequest},
		{"oversized body", app.startCallbackBrowser, `{` + scope + `,"sdp":"` + strings.Repeat("x", 16<<10) + `"}`, http.StatusRequestEntityTooLarge},
		{"poll does not carry SDP", app.pollCallbackBrowser, `{` + scope + `,"sdp":"invalid offer"}`, http.StatusBadRequest},
		{"poll requires positive revision", app.pollCallbackBrowser, `{` + strings.Replace(scope, `"revision":2`, `"revision":0`, 1) + `}`, http.StatusUnprocessableEntity},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(test.body))
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			test.handle(response, req, identity.Session{})
			if response.Code != test.want || strings.Contains(response.Body.String(), "invalid offer") {
				t.Fatalf("unexpected invalid input response %d", response.Code)
			}
		})
	}
}
