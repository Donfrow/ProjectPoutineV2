package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
)

// TestPrivatePauseClone runs only inside the network-isolated PostgreSQL
// container provisioned by deploy/local/Test-PrivatePause.cjs.
func TestPrivatePauseClone(t *testing.T) {
	cfg := os.Getenv("PRIVATE_PAUSE_CLONE")
	if cfg == "" {
		t.Skip("requires disposable private callback clone")
	}
	fields := strings.Split(cfg, ",")
	if len(fields) != 8 {
		t.Fatal("invalid clone configuration")
	}
	stage, tenant, runtime := fields[0], fields[1], fields[2]
	rev, err := strconv.ParseInt(fields[6], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	open := func(role string) *sql.DB {
		db, err := sql.Open("pgx", "host=/var/run/postgresql dbname=poutine_v2 user="+role+" sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		var nonce string
		if err = db.QueryRow("SELECT nonce FROM public.private_pause_clone").Scan(&nonce); err != nil || nonce != fields[7] {
			t.Fatalf("invalid clone: %v", err)
		}
		return db
	}
	app := &application{identity: identity.New(open("v2_identity")), routingDB: open("v2_routing"), callbackBrowserLink: &callbackBrowserLinkService{tenant: tenant, privateClaim: [32]byte{1}, activation: &callbackBrowserActivation{runtime: runtime}}, callbackPhysicalCompletionEnabled: true}
	t.Setenv(callbackCallLaterEnv, "true")
	if err := app.configureCallbackCallLater(t.Context()); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+callbackManualDeferralPath, app.authorized("agent", app.requestCallbackCallLater))
	server := httptest.NewTLSServer(mux)
	defer server.Close()
	app.host = strings.TrimPrefix(server.URL, "https://")
	app.origin = server.URL
	token := tenant + "." + strings.Repeat("a", 43)
	version := int64(1)
	input := callbackManualDeferralRequest{PolicyRevision: &version, ReasonCode: "customer_requested", Note: "after lunch", AttemptID: fields[3], InteractionID: fields[4], WrapRevision: rev, RequestID: fields[5]}
	delay := 7
	wantDelay := time.Minute
	if rev == 5 {
		version = 2
		input.DelayMinutes = &delay
		wantDelay *= time.Duration(delay)
	}
	if stage != "replay" {
		session, err := app.identity.Session(t.Context(), token)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("GET", server.URL, nil)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		view := &callbackPhysicalWrapView{AttemptID: input.AttemptID, InteractionID: input.InteractionID, Revision: rev}
		o := app.readCallbackCallLaterOptions(r, session, view)
		if o == nil || o.PolicyRevision == nil || *o.PolicyRevision != version || !o.AllowNote || o.AllowTime != (rev == 5) || o.AttemptNumber != 1 || o.MaxAttempts != 2 || o.DelayMinutes != 1 {
			t.Fatalf("wrong private pause options: %+v", o)
		}
	}
	post := func(origin, cookie string, status int, want string) {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest("POST", server.URL+callbackManualDeferralPath, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", origin)
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		}
		res, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("%s expected HTTP %d, got %d", stage, status, res.StatusCode)
		}
		if want == "" {
			return
		}
		var got struct {
			callbackCallLaterReceipt
			RequestID string `json:"requestId"`
		}
		if err = json.NewDecoder(res.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		if got.Outcome != want || got.InteractionID != input.InteractionID || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("wrong receipt: %+v", got)
		}
		if want == "pending" {
			if got.RequestID != input.RequestID || got.Revision != 0 || !got.DeferredAt.IsZero() || !got.DueAt.IsZero() {
				t.Fatal("invalid pending receipt")
			}
		} else if got.Revision != 6 || got.DueAt.Sub(got.DeferredAt) != wantDelay {
			t.Fatal("invalid deferred receipt")
		}
	}
	post(app.origin, "", 401, "")
	post("https://elsewhere.invalid", token, 403, "")
	switch stage {
	case "active":
		input.DelayMinutes = &delay
		post(app.origin, token, 403, "")
		input.DelayMinutes = nil
		post(app.origin, token, 202, "pending")
		post(app.origin, token, 202, "pending")
	case "wrap":
		post(app.origin, token, 200, "stored")
	case "replay":
		post(app.origin, token, 200, "replayed")
	default:
		t.Fatal("invalid stage")
	}
	input.Note = "edited"
	post(app.origin, token, 409, "")
}
