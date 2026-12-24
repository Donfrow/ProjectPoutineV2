//go:build callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/wirejson"
)

const callbackLifecycleChromeControl = "/qa/callback-lifecycle/control"

type callbackLifecycleChrome struct {
	app                              *application
	tenant, reporterID, supervisorID string
	original, originalName, empty    string
	nonce                            string
	base                             http.Handler
	mu                               sync.Mutex
	phase                            string
	capturing, emptySeen             bool
	supervisorSeen, revocationSeen   bool
	release                          chan struct{}
	releaseRequested                 bool
	finished                         chan error
}

func runCallbackLifecycleChrome(t *testing.T, ctx context.Context, config *pgx.ConnConfig, app *application,
	tenant, original, originalName, empty string) {
	t.Helper()
	openRole := func(role string) *sql.DB {
		db := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "SET ROLE "+pgx.Identifier{role}.Sanitize())
			return err
		}))
		db.SetMaxOpenConns(1)
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	app.operations = operations.New(openRole("v2_ops_scope"), openRole("v2_ops_supervisor"), openRole("v2_ops_reporting"))
	app.host = "localhost:29343"
	app.origin = "https://" + app.host
	reporter := lifecycleFixtureAccount(t, ctx, app, tenant, "reporting")
	supervisor := lifecycleFixtureAccount(t, ctx, app, tenant, "supervisor")
	if _, err := app.operations.ReplaceScopes(ctx, tenant, supervisor.ID, []string{original}); err != nil {
		t.Fatalf("prepare exact Chrome Supervisor queue: %v", err)
	}
	f := &callbackLifecycleChrome{app: app, tenant: tenant, reporterID: reporter.ID, supervisorID: supervisor.ID,
		original: original, originalName: originalName, empty: empty, nonce: stationServiceFixtureUUID(t), base: app.routes(),
		phase: "initial", release: make(chan struct{}), finished: make(chan error, 1)}
	address := "127.0.0.1:29343"
	if app.callbackLifecycleLocal {
		// The disposable container publishes only to host loopback.
		address = "0.0.0.0:29343"
	}
	listener, err := net.Listen("tcp4", address)
	if err != nil {
		t.Fatal("listen on fixed disposable callback lifecycle HTTPS:", err)
	}
	cert := callbackBrowserLocalhostCertificate(t)
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		_ = listener.Close()
		t.Fatal(err)
	}
	spki := sha256.Sum256(leaf.RawSubjectPublicKeyInfo)
	api := &httptest.Server{Listener: listener, Config: &http.Server{Handler: f, ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout: 5 * time.Second, WriteTimeout: 8 * time.Second, IdleTimeout: 5 * time.Second},
		TLS: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}}
	api.StartTLS()
	defer api.Close()
	ready, err := json.Marshal(map[string]string{"url": app.origin, "pin": base64.StdEncoding.EncodeToString(spki[:]),
		"tenant": "hqa-" + tenant, "reportingEmail": reporter.Email, "supervisorEmail": supervisor.Email,
		"originalQueue": original, "emptyQueue": empty, "nonce": f.nonce})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("CALLBACK_LIFECYCLE_CHROME_READY %s\n", ready)
	select {
	case err := <-f.finished:
		if err != nil {
			t.Fatal(err)
		}
		fmt.Printf("CALLBACK_LIFECYCLE_CHROME_VERIFIED %s\n", f.nonce)
	case <-ctx.Done():
		t.Fatal("callback lifecycle Chrome did not finish its scoped race and revocation")
	}
}

func (f *callbackLifecycleChrome) conclude(err error) {
	select {
	case f.finished <- err:
	default:
	}
}

func (f *callbackLifecycleChrome) control(w http.ResponseWriter, r *http.Request, session identity.Session) {
	w.Header().Set("Cache-Control", "no-store")
	origin := r.Header.Values("Origin")
	if r.Method != http.MethodPost || r.Host != f.app.host || len(origin) != 1 || origin[0] != f.app.origin ||
		r.URL.EscapedPath() != callbackLifecycleChromeControl || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		session.TenantID != f.tenant || session.UserID != f.reporterID {
		http.NotFound(w, r)
		return
	}
	var input struct {
		Nonce  string `json:"nonce"`
		Action string `json:"action"`
	}
	if !decodeBounded(w, r, &input, 256) {
		return
	}
	if input.Nonce != f.nonce {
		http.NotFound(w, r)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	finish := false
	switch {
	case input.Action == "status":
	case input.Action == "arm" && f.phase == "initial":
		f.phase = "armed"
	case input.Action == "release" && f.phase == "held" && f.emptySeen && !f.releaseRequested:
		f.releaseRequested = true
		close(f.release)
	case input.Action == "revoke" && f.phase == "released" && f.supervisorSeen:
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if _, err := f.app.operations.ReplaceScopes(ctx, f.tenant, f.supervisorID, nil); err != nil {
			f.conclude(fmt.Errorf("revoke the exact Chrome Supervisor scope: %w", err))
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		f.phase = "revoked"
	case input.Action == "finish" && f.phase == "revoked" && f.revocationSeen:
		finish = true
	default:
		w.WriteHeader(http.StatusConflict)
		return
	}
	write(w, http.StatusOK, map[string]string{"phase": f.phase})
	if finish {
		f.conclude(nil)
	}
}

func (f *callbackLifecycleChrome) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == callbackLifecycleChromeControl {
		w.Header().Set("Cache-Control", "no-store")
		f.app.authorized("reporting", f.control).ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet || r.Host != f.app.host || (r.URL.Path != "/api/reporting/callbacks" &&
		r.URL.Path != "/api/supervisor/callbacks" && r.URL.Path != "/api/supervisor") {
		f.base.ServeHTTP(w, r)
		return
	}
	session, err := f.app.identity.Session(r.Context(), tokenFrom(r))
	if err != nil || session.TenantID != f.tenant {
		f.base.ServeHTTP(w, r)
		return
	}
	selected := r.URL.Query().Get("queueId")
	f.mu.Lock()
	hold := r.URL.Path == "/api/reporting/callbacks" && session.UserID == f.reporterID && selected == f.original && f.phase == "armed" && !f.capturing
	if hold {
		f.capturing = true
	}
	observeEmpty := r.URL.Path == "/api/reporting/callbacks" && session.UserID == f.reporterID && selected == f.empty && f.phase == "held"
	observeSupervisor := r.URL.Path == "/api/supervisor/callbacks" && session.UserID == f.supervisorID && selected == f.original && f.phase != "revoked"
	observeRevoked := r.URL.Path == "/api/supervisor" && session.UserID == f.supervisorID && f.phase == "revoked"
	f.mu.Unlock()
	if !hold && !observeEmpty && !observeSupervisor && !observeRevoked {
		f.base.ServeHTTP(w, r)
		return
	}
	reply := httptest.NewRecorder()
	f.base.ServeHTTP(reply, r)
	if hold {
		f.holdOriginal(w, r, reply)
		return
	}
	if observeEmpty && f.matchesCount(reply, "Empty callback reporting queue", 0) {
		f.mu.Lock()
		f.emptySeen = true
		f.mu.Unlock()
	}
	if err := relayStationPairResponse(w, reply); err != nil {
		f.conclude(fmt.Errorf("forward scoped callback lifecycle response: %w", err))
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case observeSupervisor:
		f.supervisorSeen = f.supervisorSeen || f.matchesCount(reply, f.originalName, 1)
	case observeRevoked:
		var snapshot operations.SupervisorSnapshot
		f.revocationSeen = f.revocationSeen || (reply.Code == http.StatusOK &&
			json.Unmarshal(reply.Body.Bytes(), &snapshot) == nil && snapshot.Queues != nil && len(snapshot.Queues) == 0)
	}
}

func (f *callbackLifecycleChrome) matchesCount(reply *httptest.ResponseRecorder, name string, waiting int64) bool {
	var counts callbackLifecycleCounts
	if f.app.callbackLifecycleLocal {
		return reply.Code == http.StatusOK && wirejson.Decode(reply.Body.Bytes(), &counts) && counts.Queue.Name == name &&
			counts.Current.Waiting == 0 && counts.Current.Deferred == 0 && counts.Window.Deferred == 0 && counts.Window.Resumed == 0 &&
			counts.Window.VerifiedPickups == waiting && counts.Window.VerifiedCompletions == waiting &&
			counts.Window.DistinctSources != nil && *counts.Window.DistinctSources == waiting
	}
	return reply.Code == http.StatusOK && wirejson.Decode(reply.Body.Bytes(), &counts) && counts.Queue.Name == name &&
		counts.Current.Waiting == waiting && counts.Current.Deferred == 0 && counts.Window.Deferred == 0 && counts.Window.Resumed == 0 &&
		counts.Window.VerifiedPickups == 0 && counts.Window.VerifiedCompletions == 0
}

func (f *callbackLifecycleChrome) holdOriginal(w http.ResponseWriter, r *http.Request, reply *httptest.ResponseRecorder) {
	if !f.matchesCount(reply, f.originalName, 1) {
		f.conclude(errors.New("the held Chrome response did not contain the exact original queue snapshot"))
		_ = relayStationPairResponse(w, reply)
		return
	}
	f.mu.Lock()
	f.phase = "held"
	f.mu.Unlock()
	timer := time.NewTimer(3500 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-f.release:
	case <-timer.C:
		f.conclude(errors.New("Chrome did not release its bounded held response"))
		return
	case <-r.Context().Done():
		f.conclude(errors.New("Chrome abandoned its held response before release"))
		return
	}
	if err := relayStationPairResponse(w, reply); err != nil {
		f.conclude(fmt.Errorf("write held Chrome response: %w", err))
		return
	}
	if err := http.NewResponseController(w).Flush(); err != nil {
		f.conclude(fmt.Errorf("flush held Chrome response: %w", err))
		return
	}
	f.mu.Lock()
	f.phase = "released"
	f.mu.Unlock()
}
