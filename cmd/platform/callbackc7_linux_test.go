//go:build linux && callbackstationqa

package main

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
)

func TestCallbackC7Bootstrap(t *testing.T) {
	if os.Getenv("C7_TEST") != "1" {
		t.Skip("requires isolated Station profile clone")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	const host = "postgres.projectpoutine-v2.svc.cluster.local"
	const dir = "/callback-station-profile-tls"
	addresses, err := net.DefaultResolver.LookupHost(ctx, host)
	if err != nil || len(addresses) != 1 || addresses[0] != "127.0.0.1" {
		t.Fatal("requires isolated loopback database")
	}
	var profile struct {
		Env   map[string]string
		Files map[string]string
	}
	decoder := json.NewDecoder(io.LimitReader(os.Stdin, 128<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&profile) != nil || decoder.Decode(new(any)) != io.EOF || len(profile.Files) != 3 {
		t.Fatal("invalid C7 bootstrap profile")
	}
	for name, value := range profile.Env {
		if !strings.HasPrefix(name, "V2_CALLBACK_") && name != "C7_ROUTING_DB" && name != callbackBrowserPendingEnv {
			t.Fatal("unexpected profile setting")
		}
		t.Setenv(name, value)
	}
	for _, key := range []string{enrollmentCAEnv, browserActivationCAEnv, stationActivationCAEnv} {
		path := profile.Env[key]
		contents := profile.Files[path]
		if filepath.Dir(path) != dir || filepath.Clean(path) != path || contents == "" {
			t.Fatal("invalid C7 trust root")
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal("could not create isolated CA file")
		}
		t.Cleanup(func() {
			if os.Remove(path) != nil {
				t.Error("isolated CA cleanup failed")
			}
		})
		_, err = f.WriteString(contents)
		if f.Close() != nil || err != nil {
			t.Fatal("could not persist isolated CA")
		}
	}
	seen := map[string]bool{}
	for _, key := range []string{enrollmentLeafEnv, browserActivationLeafEnv, stationActivationClaimLeafEnv, stationActivationWitnessLeafEnv} {
		value := profile.Env[key]
		if _, ok := callbackTerminalPin(value); !ok || seen[value] {
			t.Fatal("missing or reused scoped pin")
		}
		seen[value] = true
	}
	var routerConfig *pgx.ConnConfig
	for _, key := range []string{"C7_ROUTING_DB", enrollmentDBEnv, callbackBrowserBindingDBEnv, browserActivationDBEnv, stationActivationClaimDBEnv, stationActivationWitnessDBEnv} {
		config, err := pgx.ParseConfig(profile.Env[key])
		if err != nil || config.Host != host || config.Port != 5432 || config.Database != "poutine_v2" || config.Password == "" || seen[config.Password] {
			t.Fatal("invalid or shared C7 role credential")
		}
		seen[config.Password] = true
		if key == "C7_ROUTING_DB" {
			routerConfig = config
		}
	}
	if routerConfig.User != "v2_routing" {
		t.Fatal("invalid C7 routing user")
	}
	ownerConfig, err := pgx.ParseConfig("host=/var/run/postgresql port=5432 dbname=poutine_v2 user=v2_bootstrap sslmode=disable")
	if err != nil {
		t.Fatal("invalid local C7 DB")
	}
	owner := stdlib.OpenDB(*ownerConfig)
	defer owner.Close()
	var isolated bool
	if err := owner.QueryRowContext(ctx, `SELECT current_database()='poutine_v2' AND current_user='v2_bootstrap'
 AND inet_server_addr() IS NULL AND system_identifier::text<>'7714077369538420775' FROM pg_control_system()`).Scan(&isolated); err != nil || !isolated {
		t.Fatal("C7 owner requires disposable server")
	}
	routingDB := stdlib.OpenDB(*routerConfig)
	defer routingDB.Close()
	app := &application{routingDB: routingDB, router: routing.New(routingDB), voice: voice.New(routingDB)}
	app.callbackBrowserPendingEnabled, err = configuredCallbackBrowserPending(os.Getenv(callbackBrowserPendingEnv), app.voice != nil)
	if err != nil || !app.callbackBrowserPendingAvailable() {
		t.Fatal("C7 pending browser unavailable")
	}

	t.Run("reject-mismatched-release", func(t *testing.T) {
		bad := strings.Repeat("a", 64)
		if bad == profile.Env[enrollmentWrapperEnv] {
			bad = strings.Repeat("b", 64)
		}
		t.Setenv(enrollmentWrapperEnv, bad)
		result, err := configuredCallbackStationEnrollment(ctx, true)
		if result != nil {
			result.db.Close()
		}
		if result != nil || err == nil {
			t.Fatal("accepted unrelated enrollment receipt")
		}
	})
	enrollment, err := configuredCallbackStationEnrollment(ctx, app.voice != nil)
	if err != nil || enrollment == nil {
		t.Fatal("C7 installed-local enrollment failed")
	}
	defer enrollment.db.Close()
	if !enrollment.allowPromotion || enrollment.executorRole() != localEnrollmentRole {
		t.Fatal("missing local promotion authority")
	}
	app.callbackStationEnrollment = enrollment
	closeBinding := func(b *callbackBrowserBinding) {
		if b.station != nil {
			b.station.claimDB.Close()
			b.station.evidenceDB.Close()
		}
		if b.recipient != nil {
			b.recipient.close()
		}
		b.link.Close()
	}
	for _, tc := range []struct{ name, key, value string }{
		{"reject-incomplete-browser", browserActivationRuntimeEnv, ""},
		{"reject-reused-station-pin", stationActivationWitnessLeafEnv, profile.Env[stationActivationClaimLeafEnv]},
		{"reject-missing-promotion", enrollmentPromotePathsEnv, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if tc.key == enrollmentPromotePathsEnv {
				temporary, err := configuredCallbackStationEnrollment(ctx, true)
				if err != nil || temporary == nil {
					t.Fatal("could not create prepare-only receiver")
				}
				defer temporary.db.Close()
				app.callbackStationEnrollment = temporary
				defer func() { app.callbackStationEnrollment = enrollment }()
			}
			b, err := configuredCallbackBrowserBinding(ctx, app)
			if b != nil {
				closeBinding(b)
			}
			if err == nil || b != nil {
				t.Fatal("incomplete or conflicting profile accepted")
			}
		})
	}
	b, err := configuredCallbackBrowserBinding(ctx, app)
	if err != nil || b == nil {
		t.Fatal("C7 installed-local Browser and Station profile failed")
	}
	defer closeBinding(b)
	if b.station == nil || b.station.activation == nil || b.link.activation == nil || !b.link.active || b.link.epoch != 0 || b.link.slot != nil || b.recipient != nil {
		t.Fatal("expected sealed Station and empty browser slot")
	}
	app.callbackBrowserBinding = b
	app.callbackBrowserLink = b.link
	app.callbackStation = b.station
	tenant := enrollment.tenant
	if b.generation != enrollment.generation || b.link.tenant != tenant || b.station.activation.tenant != tenant || b.station.activation.runtime != b.link.activation.runtime || app.callbackBrowserRouter(tenant) != b.store || app.callbackBrowserRouter(stationServiceFixtureUUID(t)) != nil {
		t.Fatal("incorrect C7 scope")
	}
	for _, pool := range []*sql.DB{b.station.claimDB, b.station.evidenceDB, b.link.runtime} {
		if pool.Stats().OpenConnections != 0 {
			t.Fatal("opened sealed role during bootstrap")
		}
	}
	legacy := newBrowserLinkFixturePKI(t)
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: legacy.issuer.Raw})
	roots := legacy.ca
	if err := enrollment.addInstalledClientCA(roots, ca); err != nil {
		t.Fatal("enrollment trust conflict")
	}
	dedicated := []*x509.Certificate{enrollment.clientCA}
	for _, root := range []*x509.Certificate{b.link.activation.clientCA, b.station.activation.clientCA} {
		if root == nil || addCallbackStationClientCA(roots, root, ca, dedicated) != nil {
			t.Fatal("missing or overlapping trust root")
		}
		dedicated = append(dedicated, root)
	}
	if addCallbackStationClientCA(roots, b.station.activation.clientCA, ca, dedicated) == nil {
		t.Fatal("accepted reused Station CA")
	}
	t.Log("C7 sealed enrollment, promoted browser routing, independent Station trust and zero runtime connections confirmed")
	if t.Failed() {
		t.FailNow()
	}
	runC7Alert(t, ctx, owner, routingDB, tenant)
}
