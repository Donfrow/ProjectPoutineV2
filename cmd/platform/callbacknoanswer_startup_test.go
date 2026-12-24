package main

import (
	"database/sql"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voice"
)

func TestCallbackNoAnswerReceiversAreDefaultOffAtStartup(t *testing.T) {
	for _, name := range []string{callbackNoAnswerProfileEnv, callbackNoAnswerCAEnv, callbackNoAnswerApplyEnv} {
		t.Setenv(name, "")
	}
	for _, lane := range callbackNoAnswerLanes {
		t.Setenv(callbackNoAnswerEnv(lane.actor, "DB"), "")
		t.Setenv(callbackNoAnswerEnv(lane.actor, "LEAF_SHA256"), "")
	}
	app := &application{}
	if err := app.configureCallbackNoAnswerReceipts(t.Context()); err != nil || app.callbackNoAnswerReceipts != nil || len(app.databases) != 0 {
		t.Fatal("default startup must leave no-answer receivers and database pools disabled")
	}
}

func TestInstalledNoAnswerDisposableStartup(t *testing.T) {
	cloneID := os.Getenv("V2_NO_ANSWER_MTLS_CLONE_ID")
	if cloneID == "" {
		t.Skip("requires an exact disposable no-answer PostgreSQL clone")
	}
	ctx := t.Context()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALL_LATER_CHROME_BOOTSTRAP_DSN"))
	if err != nil || config.Host != "127.0.0.1" || config.Port != 29348 || config.Database != "poutine_v2" || config.User != "v2_bootstrap" {
		t.Fatal("expected the exact isolated no-answer PostgreSQL endpoint")
	}
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	var exactClone bool
	if err := owner.QueryRowContext(ctx, `SELECT system_identifier::text=$1 AND system_identifier<>7714077369538420775 FROM pg_control_system()`,
		cloneID).Scan(&exactClone); err != nil || !exactClone {
		t.Fatal("refusing a database outside the exact disposable clone", err)
	}
	assertSealed := func(t *testing.T) {
		t.Helper()
		var sealed bool
		err := owner.QueryRowContext(t.Context(), `SELECT count(*)=3 AND bool_and(NOT r.rolcanlogin AND r.rolpassword IS NULL
			AND NOT EXISTS (SELECT FROM pg_stat_activity s WHERE s.usesysid=r.oid))
			AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_receipt_registry)
			AND NOT EXISTS (SELECT FROM v2_voice.callback_local_no_answer_apply_registry)
			FROM pg_authid r WHERE r.rolname IN ('v2_callback_no_answer_station_report','v2_callback_no_answer_recipient_report','v2_callback_no_answer_apply')`).Scan(&sealed)
		if err != nil || !sealed {
			t.Fatal("expected all three no-answer actor roles sealed, unconnected and unregistered", err)
		}
	}
	assertSealed(t)
	routingPassword := os.Getenv("V2_CALL_LATER_CHROME_ROUTING_PASSWORD")
	if routingPassword == "" || routingPassword == config.Password {
		t.Fatal("the disposable routing connection requires its own credentials")
	}
	config.User, config.Password = "v2_routing", routingPassword
	root, _, _ := newPreflightTestPKI(t)
	caPath := filepath.Join(t.TempDir(), "client-ca.crt")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.Raw}), 0600); err != nil {
		t.Fatal(err)
	}

	stationDSN := "postgres://v2_callback_no_answer_station_report:" + strings.Repeat("1", 64) + "@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
	for _, scenario := range []struct {
		name, apply, override, refusal string
		pools                          int
	}{
		{name: "three sealed lanes", apply: "true", pools: 3},
		{name: "two sealed lanes with default-off apply", pools: 2},
		{name: "reject a different exact-purpose role", apply: "true", override: strings.Replace(stationDSN, "_station_report:", "_recipient_report:", 1),
			refusal: "callback no-answer database does not match the exact witness role"},
		{name: "reject a different host", apply: "true", override: strings.Replace(stationDSN, "postgres.projectpoutine-v2.svc.cluster.local", "127.0.0.1", 1),
			refusal: "callback no-answer database does not match the exact witness role"},
		{name: "reject a trailing parameter", apply: "true", override: stationDSN + "&application_name=alias",
			refusal: "callback no-answer database does not match the exact witness role"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			routing := stdlib.OpenDB(*config)
			defer routing.Close()
			t.Setenv(callbackNoAnswerProfileEnv, "installed-local")
			t.Setenv(callbackNoAnswerCAEnv, caPath)
			t.Setenv(callbackNoAnswerApplyEnv, scenario.apply)
			for index, lane := range callbackNoAnswerLanes {
				leaf := strings.Repeat(string('a'+rune(index)), 64)
				dsn := "postgres://" + lane.role + ":" + strings.Repeat(string('1'+rune(index)), 64) + "@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=disable"
				if index == 0 && scenario.override != "" {
					dsn = scenario.override
				}
				if index == callbackNoAnswerApplyLane && scenario.apply == "" {
					dsn, leaf = "", ""
				}
				t.Setenv(callbackNoAnswerEnv(lane.actor, "DB"), dsn)
				t.Setenv(callbackNoAnswerEnv(lane.actor, "LEAF_SHA256"), leaf)
			}
			app := &application{routingDB: routing, voice: voice.New(routing), databases: []*sql.DB{routing}, callbackPhysicalOwner: &callbackPhysicalEndScope{
				tenant: "a98956e3-ae77-4dae-b490-ace2946ead01", runtime: "d62fd12f-eaba-4136-bcfb-a235d316ca7a",
			}}
			err := app.configureCallbackNoAnswerReceipts(t.Context())
			transport := app.callbackNoAnswerReceipts
			if transport != nil {
				t.Cleanup(transport.close)
			}
			if len(app.databases) != 1 || app.databases[0] != routing {
				t.Fatal("no-answer receiver configuration changed the required readiness databases")
			}
			if scenario.refusal != "" {
				if err == nil || err.Error() != scenario.refusal || transport != nil {
					t.Fatal("the unsafe receiver DSN did not fail closed")
				}
				assertSealed(t)
				return
			}
			if err != nil || transport == nil || transport.apply != (scenario.pools == 3) {
				t.Fatal("exact no-answer configuration did not start with the original sealed roles", err)
			}
			poolCount := 0
			for _, db := range transport.dbs {
				if db != nil {
					poolCount++
				}
			}
			if poolCount != scenario.pools {
				t.Fatal("receiver transport did not retain exactly its own purpose pools")
			}
			handler := app.routes()
			assertHealth := func(want int) {
				t.Helper()
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
				if response.Code != want {
					t.Fatalf("/healthz returned %d, want %d", response.Code, want)
				}
			}
			assertHealth(http.StatusNoContent)
			for _, db := range transport.dbs {
				if db != nil && db.Stats().OpenConnections != 0 {
					t.Fatal("readiness attempted to connect to a sealed witness role")
				}
			}
			assertSealed(t)
			transport.close()
			for _, db := range transport.dbs {
				if db != nil {
					if err := db.PingContext(t.Context()); err == nil || err.Error() != "sql: database is closed" {
						t.Fatal("the receiver transport did not close its own database pool")
					}
				}
			}
			assertHealth(http.StatusNoContent)
			if err := routing.Close(); err != nil {
				t.Fatal("could not simulate loss of the required routing database", err)
			}
			assertHealth(http.StatusServiceUnavailable)
			assertSealed(t)
		})
	}
}
