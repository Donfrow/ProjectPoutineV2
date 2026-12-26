package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDialWorkspaceAsset(t *testing.T) {
	app := application{host: "localhost", origin: "https://localhost"}
	handler := app.routes()
	for path, marker := range map[string]string{
		"/":                `<script src="/assets/dial.js" defer>`,
		"/assets/dial.js":  `request("/api/agent/dial/check",`,
		"/assets/phone.js": `"/api/agent/phone/lease"`,
	} {
		r := httptest.NewRequest("GET", app.origin+path, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), marker) {
			t.Fatalf("missing embedded workspace resource %s", path)
		}
		if strings.Contains(w.Body.String(), "/api/agent/dial/manual") {
			t.Error("uncommissioned calling should remain unavailable")
		}
	}
}
