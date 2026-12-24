package main

import (
	"database/sql"
	"encoding/json"
	_ "github.com/jackc/pgx/v5/stdlib"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"strings"
	"testing"
)

func TestCallbackHistoryHTTPS(t *testing.T) {
	nonce := os.Getenv("CALLBACK_HISTORY_CLONE")
	if nonce == "" {
		t.Skip("requires disposable callback history database")
	}
	open := func(name string) *sql.DB {
		db, err := sql.Open("pgx", "host=/var/run/postgresql dbname=poutine_v2 user="+name+" sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		var actual string
		if err = db.QueryRow("SELECT nonce FROM public.history_clone").Scan(&actual); err != nil || nonce != actual {
			t.Fatalf("wrong clone %v", err)
		}
		return db
	}
	app := &application{identity: identity.New(open("v2_identity")), routingDB: open("v2_routing"), operations: operations.New(nil, open("v2_ops_supervisor"), nil)}
	mux := http.NewServeMux()
	app.callbackHistoryRoutes(mux)
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	id := os.Getenv("CALLBACK_HISTORY_ID")
	tenant := os.Getenv("CALLBACK_HISTORY_TENANT")
	other := os.Getenv("CALLBACK_HISTORY_OTHER")
	read := func(scope, role string, status int) {
		req, err := http.NewRequest("GET", server.URL+"/api/supervisor/callback-events/"+id, nil)
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: scope + "." + strings.Repeat(role, 43)})
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		payload, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status {
			t.Fatalf("status wanted %d got %d %v", status, res.StatusCode, err)
		}
		if status != 200 {
			if strings.Contains(string(payload), "sensitive") {
				t.Fatal("denial leaked payload")
			}
			return
		}
		var d history.DeferredCallback
		if res.Header.Get("Cache-Control") != "no-store" || json.Unmarshal(payload, &d) != nil || d.EventID != id || d.Kind != "task.deferred" || d.ReasonKind != "free_text" || d.Note != "sensitive note" || d.ReasonLabel != "sensitive label" || d.Minutes != 7 || d.Source != "manual" || d.PlatformFault {
			t.Fatal("wrong event")
		}
	}
	read(tenant, "", 401)
	read(tenant, "a", 403)
	read(other, "b", 404)
	read(tenant, "c", 404)
	want := 404
	if os.Getenv("CALLBACK_HISTORY_ALLOWED") == "1" {
		want = 200
	}
	read(tenant, "b", want)
}
