package main

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

func TestInstalledCallLaterDisposableChrome(t *testing.T) {
	cloneID := os.Getenv("V2_CALL_LATER_CHROME_CLONE_ID")
	if cloneID == "" {
		t.Skip("requires the exact disposable PostgreSQL V6 Wrap-up fixture")
	}
	const tenant = "333a0000-0000-0000-0000-000000000001"
	const queue = "333a0000-0000-0000-0000-000000000004"
	const agent = "333a0000-0000-0000-0000-000000000003"
	const interaction = "333a0000-0000-0000-0000-000000000015"
	const attempt = "333a0000-0000-0000-0000-000000000025"
	const runtime = "333a0000-0000-0000-0000-000000000031"
	const slug = "callback332-333a0000000000000001"
	ctx := t.Context()
	ownerConfig, err := pgx.ParseConfig(os.Getenv("V2_CALL_LATER_CHROME_BOOTSTRAP_DSN"))
	if err != nil || ownerConfig.Host != "127.0.0.1" || ownerConfig.Port != 29348 || ownerConfig.Database != "poutine_v2" || ownerConfig.User != "v2_bootstrap" {
		t.Fatal("expected the exact disposable Call Later database endpoint")
	}
	owner := stdlib.OpenDB(*ownerConfig)
	defer owner.Close()
	var exact bool
	err = owner.QueryRowContext(ctx, `SELECT system_identifier::text=$1 AND system_identifier<>7714077369538420775
		AND EXISTS (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps WHERE (tenant_id,attempt_id)=($2,$3))
		AND EXISTS (SELECT FROM v2_voice.callback_local_deferral_install WHERE version=1) FROM pg_control_system()`, cloneID, tenant, attempt).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("disposable physical Wrap-up or clone identity was not verified:", err)
	}
	if _, err := owner.ExecContext(ctx, `UPDATE v2_identity.tenants SET slug=$2 WHERE id=$1`, tenant, slug); err != nil {
		t.Fatal(err)
	}
	routingConfig, identityConfig := ownerConfig.Copy(), ownerConfig.Copy()
	routingConfig.User, routingConfig.Password = "v2_routing", os.Getenv("V2_CALL_LATER_CHROME_ROUTING_PASSWORD")
	identityConfig.User, identityConfig.Password = "v2_identity", os.Getenv("V2_CALL_LATER_CHROME_IDENTITY_PASSWORD")
	if routingConfig.Password == "" || identityConfig.Password == "" || routingConfig.Password == identityConfig.Password ||
		routingConfig.Password == ownerConfig.Password || identityConfig.Password == ownerConfig.Password {
		t.Fatal("disposable routing and identity require distinct login credentials")
	}
	work, users := stdlib.OpenDB(*routingConfig), stdlib.OpenDB(*identityConfig)
	defer work.Close()
	defer users.Close()
	const host = "localhost:29343"
	app := &application{host: host, origin: "https://" + host, routingDB: work, router: routing.New(work), identity: identity.New(users),
		hashSlots: make(chan struct{}, 1), callbackPhysicalOwner: &callbackPhysicalEndScope{tenant: tenant, runtime: runtime},
		callbackPhysicalCompletionEnabled: true}
	t.Setenv(callbackCallLaterEnv, "true")
	if err := app.configureCallbackCallLater(ctx); err != nil {
		t.Fatal(err)
	}
	var attachOwner sync.Once
	wrapLogin := disposableCallLaterLogin(t, app.routes(), &attachOwner, func(cookie string) {
		hash := sha256.Sum256([]byte(cookie))
		result, err := owner.ExecContext(ctx, `UPDATE v2_voice.callback_reservations SET session_hash=$4
			WHERE (tenant_id,attempt_id,agent_id)=($1,$2,$3) AND state='connected'`, tenant, attempt, agent, hash[:])
		if err != nil {
			t.Error("could not bind the signed-in Chrome owner to the disposable reservation:", err)
		} else if rows, _ := result.RowsAffected(); rows != 1 {
			t.Error("expected one disposable reservation to be bound to Chrome")
		}
	})
	receipt := runDisposableCallLaterChrome(t, wrapLogin, map[string]string{"tenantSlug": slug, "tenantId": tenant,
		"agentId": agent, "queueId": queue, "interactionId": interaction, "attemptId": attempt,
		"email": "agent@example.invalid", "password": os.Getenv("V2_CALL_LATER_CHROME_AGENT_PASSWORD")})
	err = owner.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.callback_local_manual_deferral_receipts m
		JOIN v2_voice.callback_local_deferral_episodes e USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_local_deferral_due d ON (d.tenant_id,d.interaction_id,d.revision)=(e.tenant_id,e.interaction_id,e.deferred_revision)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.revision)=(e.tenant_id,e.interaction_id,e.deferred_revision)
		WHERE (m.tenant_id,m.attempt_id,m.interaction_id,m.request_id,e.deferred_revision)=($1,$2,$3,$4,$5)
		AND i.state='callback_deferred' AND i.assigned_agent_id IS NULL AND e.original_enqueued_at=i.enqueued_at
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind)=
		(m.tenant_id,m.interaction_id,e.deferred_revision,'interaction.callback_deferred'))=1)`, tenant, attempt, interaction,
		receipt.RequestID, receipt.Revision).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("independent PostgreSQL read did not confirm one event, original rank and released capacity:", err)
	}
	t.Log("Chrome verified one keyboard Call Later, exact recovery and one durable deferred row")
}

func disposableCallLaterLogin(t *testing.T, routes http.Handler, first *sync.Once, attach func(string)) http.Handler {
	t.Helper()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/login" || r.Method != http.MethodPost {
			routes.ServeHTTP(w, r)
			return
		}
		reply := httptest.NewRecorder()
		routes.ServeHTTP(reply, r)
		if reply.Code == http.StatusOK {
			first.Do(func() {
				response := reply.Result()
				defer response.Body.Close()
				for _, cookie := range response.Cookies() {
					if cookie.Name == sessionCookie {
						attach(cookie.Value)
						return
					}
				}
				t.Error("the first signed-in Chrome owner did not receive a session")
			})
		}
		for name, values := range reply.Header() {
			w.Header()[name] = values
		}
		w.WriteHeader(reply.Code)
		_, _ = w.Write(reply.Body.Bytes())
	})
}

type disposableCallLaterReceipt struct {
	RequestID string `json:"requestId"`
	Revision  int64  `json:"revision"`
	Replay    string `json:"replay"`
}

func runDisposableCallLaterChrome(t *testing.T, handler http.Handler, fixture map[string]string) disposableCallLaterReceipt {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:29343")
	if err != nil {
		t.Fatal(err)
	}
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: handler}}
	server.StartTLS()
	defer server.Close()
	certPublic, err := x509.MarshalPKIXPublicKey(server.Certificate().PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pin := sha256.Sum256(certPublic)
	fixture["certPin"] = base64.StdEncoding.EncodeToString(pin[:])
	config, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(t.TempDir(), "chrome-fixture.json")
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}
	probe := filepath.Join("..", "..", "deploy", "voice", "callback332", "disposable-call-later-chrome.cjs")
	output, err := exec.CommandContext(t.Context(), "node", probe, configPath).CombinedOutput()
	if err != nil {
		t.Fatalf("disposable Call Later Chrome: %v\n%s", err, output)
	}
	var receipt disposableCallLaterReceipt
	if err := json.Unmarshal(output, &receipt); err != nil || receipt.Replay != "replayed" {
		t.Fatal("Chrome did not report one original durable receipt and exact replay:", err)
	}
	return receipt
}
