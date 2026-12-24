package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/callbacksignal"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

func TestInstalledPlatformPreflightDisposableMTLS(t *testing.T) {
	cloneID := os.Getenv("V2_PLATFORM_PREFLIGHT_MTLS_CLONE_ID")
	if cloneID == "" {
		t.Skip("requires an exact disposable preflight PostgreSQL clone")
	}
	ctx := t.Context()
	ownerConfig, err := pgx.ParseConfig(os.Getenv("V2_CALL_LATER_CHROME_BOOTSTRAP_DSN"))
	if err != nil || ownerConfig.Host != "127.0.0.1" || ownerConfig.Port != 29348 || ownerConfig.Database != "poutine_v2" || ownerConfig.User != "v2_bootstrap" {
		t.Fatal("expected exact disposable PostgreSQL")
	}
	owner := stdlib.OpenDB(*ownerConfig)
	defer owner.Close()
	var exact bool
	err = owner.QueryRowContext(ctx, `SELECT system_identifier::text=$1 AND system_identifier<>7714077369538420775 FROM pg_control_system()`, cloneID).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("refusing a database outside the exact disposable clone", err)
	}
	claimConfig := ownerConfig.Copy()
	claimConfig.User, claimConfig.Password = callbackStationServiceExecutor, os.Getenv("V2_PLATFORM_PREFLIGHT_MTLS_EXECUTOR_PASSWORD")
	if claimConfig.Password == "" || claimConfig.Password == ownerConfig.Password {
		t.Fatal("executor requires separate credentials")
	}
	claims := stdlib.OpenDB(*claimConfig)
	defer claims.Close()
	routingConfig := ownerConfig.Copy()
	routingConfig.User, routingConfig.Password = "v2_routing", os.Getenv("V2_CALL_LATER_CHROME_ROUTING_PASSWORD")
	if routingConfig.Password == "" || routingConfig.Password == ownerConfig.Password || routingConfig.Password == claimConfig.Password {
		t.Fatal("routing catalog gate requires a separate login")
	}
	routing := stdlib.OpenDB(*routingConfig)
	defer routing.Close()
	id := func(suffix string) string { return "333c0000-0000-0000-0000-0000000000" + suffix }
	input := voicewire.CallbackPlatformPreflightReport{Tenant: id("01"), Attempt: id("07"), Runtime: id("09"),
		Request: id("08"), SwitchCore: id("10"), Stage: voicewire.CallbackPlatformPreflightStage}
	root, roots, issue := newPreflightTestPKI(t)
	executor := issue(callbackStationServiceExecutorName, x509.ExtKeyUsageClientAuth)
	witness := issue(callbackStationServiceWitnessName, x509.ExtKeyUsageClientAuth)
	leaf := sha256.Sum256(executor.Certificate[0])
	link := &callbackBrowserLinkService{epoch: 1}
	service := &callbackStationService{claimDB: claims, browserLink: link,
		activation: &callbackStationActivation{clientCA: root, tenant: input.Tenant, runtime: input.Runtime,
			claimLeaf: leaf, witnessLeaf: sha256.Sum256(witness.Certificate[0])}}
	app := &application{voice: voice.New(routing), routingDB: routing, callbackStation: service,
		callbackPhysicalOwner: &callbackPhysicalEndScope{tenant: input.Tenant, runtime: input.Runtime}}
	t.Setenv(callbackPlatformPreflightEnv, "true")
	if err := app.configureCallbackPlatformPreflight(ctx); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(app.privateVoiceHandler(http.NotFoundHandler()))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert,
		ClientCAs: roots, Certificates: []tls.Certificate{issue("127.0.0.1", x509.ExtKeyUsageServerAuth)},
		VerifyConnection: app.verifyPrivateVoiceTLS}
	server.StartTLS()
	defer server.Close()
	client := func(certificate tls.Certificate) *http.Client {
		return &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: roots, Certificates: []tls.Certificate{certificate},
		}}}
	}
	ownerClient, wrongClient := client(executor), client(witness)
	defer ownerClient.CloseIdleConnections()
	defer wrongClient.CloseIdleConnections()
	sdp := "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 0\r\na=rtpmap:0 PCMU/8000\r\na=rtcp-mux\r\na=fingerprint:sha-256 A0" +
		strings.Repeat(":A0", 31) + "\r\n"
	intent := callbacksignal.Intent{Tenant: input.Tenant, Agent: id("04"), Binding: id("03"), Queue: id("02"), Attempt: input.Attempt,
		Interaction: id("05"), Request: input.Request, Revision: 3, Session: [32]byte{1}, OfferDigest: sha256.Sum256([]byte(sdp)),
		Cutoff: time.Now().Add(20 * time.Second).UTC()}
	adapter := callbacksignal.Adapter{Grant: id("11"), Boot: id("12"), Leaf: [32]byte{1}}
	signal, err := callbacksignal.New(intent, adapter, func(context.Context, callbacksignal.Intent) (bool, error) { return true, nil },
		func(context.Context, callbacksignal.Access) (bool, error) { return true, nil })
	if err != nil || signal.Start(ctx, intent, sdp) != nil {
		t.Fatal("could not set up synthetic protected Browser readiness", err)
	}
	defer signal.Close()
	offer, err := signal.Take(ctx, intent, adapter)
	if err != nil || signal.AcceptAnswer(ctx, intent, adapter, offer.Lease, sdp+"a=candidate:1 1 tcp 100 127.0.0.1 28572 typ host tcptype passive\r\n") != nil {
		t.Fatal("could not set up synthetic accepted Browser readiness", err)
	}
	seed, err := os.ReadFile(filepath.Join("..", "..", "deploy", "voice", "callback332", "Test-PlatformPreflightCatalog.sql"))
	if err != nil {
		t.Fatal(err)
	}
	seedSQL := string(seed)
	start, end := strings.Index(seedSQL, "SET LOCAL session_replication_role='replica';"), strings.Index(seedSQL, "RESET session_replication_role;")
	if start < 0 || end <= start {
		t.Fatal("could not locate the isolated fixture seed")
	}
	seedSQL = strings.Replace(seedSQL[start:end], `p bytea:=decode(repeat('0f',32),'hex')`,
		`p bytea:=decode('`+hex.EncodeToString(leaf[:])+`','hex')`, 1)
	if _, err := owner.ExecContext(ctx, "BEGIN; "+seedSQL+" COMMIT;"); err != nil {
		t.Fatal(err)
	}
	var readyUntil time.Time
	if err := owner.QueryRowContext(ctx, `SELECT clock_timestamp(),ready_until FROM v2_voice.callback_browser_station_links WHERE (tenant_id,attempt_id)=($1,$2)`,
		input.Tenant, input.Attempt).Scan(&input.ObservedAt, &readyUntil); err != nil {
		t.Fatal(err)
	}
	input.ObservedAt = input.ObservedAt.UTC()
	link.slot = &callbackBrowserLinkSlot{station: callbackStationServiceClaim{Tenant: input.Tenant, Attempt: input.Attempt, Runtime: input.Runtime, Request: input.Request},
		intent: intent, adapter: adapter, signaling: signal, lease: offer.Lease, readyUntil: readyUntil, proof: leaf}
	post := func(testClient *http.Client, status int) voicewire.CallbackPlatformFaultOutcome {
		return postDisposablePreflight(t, testClient, server.URL, input, status)
	}
	post(wrongClient, http.StatusForbidden)
	stored := post(ownerClient, http.StatusOK)
	if stored.Outcome != "stored" || stored.State != "callback_deferred" || stored.FaultCount != 1 || stored.DueAt.Sub(*stored.OccurredAt) != 5*time.Minute {
		t.Fatal("unexpected committed preflight defer receipt", stored)
	}
	signal.Close()
	replay := post(ownerClient, http.StatusOK)
	if replay.Outcome != "replayed" || replay.Revision != stored.Revision || !replay.DueAt.Equal(*stored.DueAt) ||
		!replay.OccurredAt.Equal(*stored.OccurredAt) || replay.FaultCount != stored.FaultCount {
		t.Fatal("exact preflight replay did not return the original durable receipt", replay)
	}
	err = owner.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.callback_local_deferral_episodes e
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(e.tenant_id,e.interaction_id)
		JOIN v2_voice.callback_local_deferral_due d ON (d.tenant_id,d.interaction_id,d.revision)=(i.tenant_id,i.id,i.revision)
		JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id)=(e.tenant_id,e.attempt_id)
		WHERE (e.tenant_id,e.attempt_id)=($1,$2) AND e.source_kind='platform_fault' AND e.attempt_count=1
		AND i.assigned_agent_id IS NULL AND i.state='callback_deferred' AND i.enqueued_at=e.original_enqueued_at
		AND r.state='platform_fault_deferred' AND NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=($1,$2))
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision,o.event_kind)=
			(i.tenant_id,i.id,i.revision,'interaction.callback_platform_fault_deferred'))=1)`, input.Tenant, input.Attempt).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("independent read did not find one platform episode, original rank and released capacity", err)
	}
	t.Log("Real pinned mTLS and PostgreSQL verified one preflight retry, exact replay and no Station claim")
}

func postDisposablePreflight(t *testing.T, client *http.Client, origin string, input voicewire.CallbackPlatformPreflightReport, status int) voicewire.CallbackPlatformFaultOutcome {
	t.Helper()
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, origin+voicewire.CallbackPlatformPreflightPath, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Host = voicewire.ServerName
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != status || response.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("expected preflight status %d and no-store, got %d", status, response.StatusCode)
	}
	var result voicewire.CallbackPlatformFaultOutcome
	if status == http.StatusOK {
		if err := json.NewDecoder(response.Body).Decode(&result); err != nil || !result.Valid() {
			t.Fatal("preflight did not return a valid response", err)
		}
	}
	return result
}

func newPreflightTestPKI(t *testing.T) (*x509.Certificate, *x509.CertPool, func(string, x509.ExtKeyUsage) tls.Certificate) {
	t.Helper()
	publicKey, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	authority := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, authority, authority, publicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(root)
	serial := int64(1)
	issue := func(purpose string, usage x509.ExtKeyUsage) tls.Certificate {
		serial++
		leafPublicKey, leafKey, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		leaf := &x509.Certificate{SerialNumber: big.NewInt(serial), NotBefore: authority.NotBefore, NotAfter: authority.NotAfter,
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
		if addr := net.ParseIP(purpose); addr == nil {
			leaf.DNSNames = []string{purpose}
		} else {
			leaf.IPAddresses = []net.IP{addr}
		}
		leafDER, err := x509.CreateCertificate(rand.Reader, leaf, root, leafPublicKey, key)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}
	}
	return root, roots, issue
}
