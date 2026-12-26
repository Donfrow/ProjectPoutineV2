package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/workflowauthor"
)

func coreCheck(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// Issue one short-lived CA and distinct leaf keys. No cluster or filesystem
// credentials are needed. The extra client is trusted but has the wrong SAN.
func coreTestPKI(t *testing.T, modes []string) map[string]string {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	coreCheck(t, err)
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	coreCheck(t, err)
	dirs := make(map[string]string)
	for i, name := range append([]string{"platform-tenant", "foreign-client"}, modes...) {
		use := x509.ExtKeyUsageServerAuth
		if i < 2 {
			use = x509.ExtKeyUsageClientAuth
		}
		leafPub, leafKey, err := ed25519.GenerateKey(rand.Reader)
		coreCheck(t, err)
		leaf := &x509.Certificate{SerialNumber: big.NewInt(int64(2 + i)), NotBefore: ca.NotBefore, NotAfter: ca.NotAfter,
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{use}, DNSNames: []string{coreHost(name)}}
		crt, err := x509.CreateCertificate(rand.Reader, leaf, ca, leafPub, key)
		coreCheck(t, err)
		k, err := x509.MarshalPKCS8PrivateKey(leafKey)
		coreCheck(t, err)
		dirs[name] = t.TempDir()
		save := func(file, kind string, data []byte) {
			coreCheck(t, os.WriteFile(filepath.Join(dirs[name], file), pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0600))
		}
		save("ca.crt", "CERTIFICATE", der)
		save("tls.crt", "CERTIFICATE", crt)
		save("tls.key", "PRIVATE KEY", k)
	}
	return dirs
}

const coreFixtureDSN = "host=/var/run/postgresql dbname=ppv2_taskrouter_qa sslmode=disable user="

func launchCore(t *testing.T, mode, addr, dir string, client *http.Client) func(syscall.Signal) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/tmp/platform")
	cmd.Env = []string{"PLATFORM_MODE=" + mode, "CORE_ADDR=" + addr, "CORE_TLS_DIR=" + dir,
		"CORE_SESSION_DB=" + coreFixtureDSN + "v2_core_session"}
	if mode != "workflow-preview" {
		cmd.Env = append(cmd.Env, "CORE_DB="+coreFixtureDSN+coreRoles[mode])
	}
	cmd.Stderr = os.Stderr
	coreCheck(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
	until := time.Now().Add(6 * time.Second)
	for {
		select {
		case err := <-done:
			t.Fatalf("%s exited before ready: %v", mode, err)
		default:
		}
		resp, err := client.Get("https://" + coreHost(mode) + ":8443/readyz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode/100 == 2 {
				break
			}
		}
		if time.Now().After(until) {
			t.Fatalf("%s not ready: %v", mode, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return func(signal syscall.Signal) {
		t.Helper()
		coreCheck(t, cmd.Process.Signal(signal))
		select {
		case err := <-done:
			if signal == syscall.SIGKILL {
				if err == nil || cmd.ProcessState.Sys().(syscall.WaitStatus).Signal() != signal {
					t.Fatalf("%s did not exit from SIGKILL", mode)
				}
			} else {
				coreCheck(t, err)
			}
		case <-time.After(8 * time.Second):
			t.Fatalf("%s did not drain", mode)
		}
	}
}

func coreQARequest(base, cookie, path, body string) *http.Request {
	method := http.MethodGet
	if body != "" {
		method = http.MethodPost
	}
	req, err := http.NewRequest(method, base+"/api/"+path, strings.NewReader(body))
	if err != nil {
		panic(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", base)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	return req
}

func coreQAResponse(t *testing.T, client *http.Client, req *http.Request, code int, result any) http.Header {
	t.Helper()
	resp, err := client.Do(req)
	coreCheck(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	coreCheck(t, err)
	if resp.StatusCode != code || resp.Header.Get("Cache-Control") != "no-store" || !json.Valid(data) {
		t.Fatalf("%s %s expected non-cacheable JSON %d, got %d", req.Method, req.URL.Path, code, resp.StatusCode)
	}
	if result != nil {
		coreCheck(t, json.Unmarshal(data, result))
	}
	return resp.Header
}

// TOP-2/5/6, INT-4/5, ACD-7/9. Independent server processes, a real HTTPS
// tenant gateway and PostgreSQL, all inside one disposable network namespace.
func TestCoreServices(t *testing.T) {
	password := os.Getenv("V2_TASKROUTER_QA")
	if os.Getenv("V2_CORE_QA") != "true" || len(password) != 64 || os.Getenv("POSTGRES_DB") != "ppv2_taskrouter_qa" {
		t.Skip("requires deploy/local/Test-TaskRouter.cjs --core-services")
	}
	ctx := t.Context()
	check := func(err error) { t.Helper(); coreCheck(t, err) }
	cfg, err := pgx.ParseConfig(coreFixtureDSN + "postgres")
	check(err)
	role := func(name string) *sql.DB {
		db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "SET ROLE "+name)
			return err
		}))
		t.Cleanup(func() { db.Close() })
		return db
	}
	owner := role("postgres")
	execSQL := func(query string, args ...any) {
		t.Helper()
		_, err := owner.ExecContext(ctx, query, args...)
		check(err)
	}
	modes := []string{"task-initiator", "agent-presence", "admin-history", "live-supervision", "reporting", "interaction-log", "queue-position", "schedule", "worker-pool", "media-library", "report-exports", "directory", "workflow-preview", "queue-insights", "delivery-health", "worker-health"}
	if len(modes) != len(coreRoles) {
		t.Fatal("missing private profile in integration test")
	}
	dirs := coreTestPKI(t, modes)
	gateway, err := newCoreGateway(strings.Join(modes, ","), dirs["platform-tenant"], false, false)
	check(err)
	// Substitute loopback only for DNS resolution. Keep the production Host,
	// Origin, peer validation, HTTP transport and service selection intact.
	addresses := map[string]string{}
	for i, mode := range modes {
		addresses[coreHost(mode)+":8443"] = fmt.Sprintf("127.0.0.1:%d", 18443+i)
	}
	gateway.transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addresses[addr] == "" {
			return nil, fmt.Errorf("unknown destination %s", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, addresses[addr])
	}
	defer gateway.transport.CloseIdleConnections()
	probes := gateway.transport.Clone()
	probes.TLSClientConfig.Certificates = nil
	probe := &http.Client{Transport: probes, Timeout: time.Second}
	defer probe.CloseIdleConnections()
	start := func(mode string) func(syscall.Signal) {
		t.Helper()
		return launchCore(t, mode, addresses[coreHost(mode)+":8443"], dirs[mode], probe)
	}
	stop := map[string]func(syscall.Signal){}
	for _, mode := range modes {
		stop[mode] = start(mode)
	}

	operator := identity.New(role("v2_operator"))
	tenant := func(slug string) string {
		tenant, err := operator.CreateTenant(ctx, identity.TenantInput{Slug: slug, Name: slug, DisplayName: "Admin", Email: "admin@core.invalid", Password: password}, []byte(password))
		check(err)
		return tenant.ID
	}
	primary, other := tenant("core-first"), tenant("core-second")
	auth := identity.New(role("v2_identity"))
	account := func(name string) identity.AccountInput {
		return identity.AccountInput{DisplayName: name, Email: name + "@core.invalid", Password: password}
	}
	agent, err := auth.CreateAgent(ctx, primary, account("agent"))
	check(err)
	supervisor, err := auth.CreateStaff(ctx, primary, account("supervisor"), "supervisor")
	check(err)
	_, err = auth.CreateStaff(ctx, primary, account("reporting"), "reporting")
	check(err)
	db := role("v2_routing")
	app := &application{updatesEnabled: true, identity: auth, router: routing.NewSessionRouter(db, nil), routingDB: db, core: gateway, hashSlots: make(chan struct{}, 2),
		workflowResources: true, workflows: workflowauthor.New(role("v2_workflow")),
		operations: operations.New(role("v2_ops_scope"), role("v2_ops_supervisor"), role("v2_ops_reporting"))}
	routes := app.routes()
	// Abort a reply after the gateway receives an acknowledged write. A caller
	// may only recover this receipt by retrying the same external ID.
	lost := make(chan *httptest.ResponseRecorder, 1)
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Test-Drop-Reply") == "yes" {
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, r)
			lost <- rec
			panic(http.ErrAbortHandler)
		}
		routes.ServeHTTP(w, r)
	}))
	app.host = server.Listener.Addr().String()
	app.origin = "https://" + app.host
	server.StartTLS()
	defer server.Close()
	client := server.Client()
	client.Timeout = 10 * time.Second
	call := func(cookie, path, body string, status int, result any) http.Header {
		t.Helper()
		return coreQAResponse(t, client, coreQARequest(app.origin, cookie, path, body), status, result)
	}
	login := func(slug, name string) string {
		t.Helper()
		h := call("", "login", fmt.Sprintf(`{"tenant":"%s","email":"%s@core.invalid","password":"%s"}`, slug, name, password), 200, nil)
		cookie, _, _ := strings.Cut(h.Get("Set-Cookie"), ";")
		if !strings.HasPrefix(cookie, sessionCookie+"=") {
			t.Fatal("missing session cookie")
		}
		return cookie
	}
	admin, foreign := login("core-first", "admin"), login("core-second", "admin")
	member, boss, analyst := login("core-first", "agent"), login("core-first", "supervisor"), login("core-first", "reporting")

	// Replace the tenant application and Router pool for the second read.
	// The tests share only the durable database and private service locations.
	secondDB := role("v2_routing")
	second := &application{identity: identity.New(role("v2_identity")), router: routing.NewSessionRouter(secondDB, nil), routingDB: secondDB, core: gateway}
	next := httptest.NewUnstartedServer(second.routes())
	second.host = next.Listener.Addr().String()
	second.origin = "https://" + second.host
	next.StartTLS()
	defer next.Close()
	testOperationsWorkspaces(t, coreFixture{call: call, db: owner, base: app.origin, client: client, other: other},
		tenant("core-operations"), password, auth, login, func(mode string) {
			stop[mode](syscall.SIGTERM)
			stop[mode] = start(mode)
		}, next.Client(), second.origin)

	direct := &http.Client{Transport: gateway.transport, Timeout: 5 * time.Second}
	service := func(name string) string { return "https://" + coreHost(name) + ":8443" }
	for _, mode := range modes {
		for path, owner := range map[string]string{
			"session": "", "agent": "", "admin": "", "supervisor/media": "", "admin/services": "",
			"reporting/exports": "report-exports", "reporting/exports/ABCDEFGHIJKLMNOPQRSTUVWXYZ": "report-exports",
			"admin/schedules": "schedule", "admin/jobs": "worker-pool", "admin/media-library": "media-library",
			"admin/interaction-log/id": "interaction-log", "agent/position": "queue-position",
			"admin/history": "admin-history", "supervisor": "live-supervision", "reporting": "reporting",
			"agent/history": "", "supervisor/work": "live-supervision",
			"reporting/analysis": "reporting", "reporting/records": "reporting",
			"admin/intake/id": "task-initiator", "admin/interactions": "task-initiator",
			"admin/campaigns": "task-initiator", "admin/priority/id": "task-initiator",
			"directory/rows": "directory", "directory/contacts": "directory",
			"admin/workflows/catalog": "workflow-preview", "admin/workflows/preview": "workflow-preview",
			"admin/queue-insights": "queue-insights", "admin/delivery-health": "delivery-health", "admin/worker-health": "worker-health",
			"agent/availability": "agent-presence", "agent/presence": "agent-presence",
		} {
			if mode == owner {
				continue
			}
			payload := ""
			if owner == "directory" || path == "admin/workflows/preview" || path == "admin/interactions" || path == "reporting/exports" || owner == "agent-presence" || owner == "queue-position" {
				payload = "{}"
			}
			res, err := direct.Do(coreQARequest(service(mode), admin, path, payload))
			check(err)
			res.Body.Close()
			if res.StatusCode != 404 {
				t.Fatalf("%s unexpectedly exposed %s (%d)", mode, path, res.StatusCode)
			}
		}
	}
	otherKey, err := tls.LoadX509KeyPair(filepath.Join(dirs["foreign-client"], "tls.crt"), filepath.Join(dirs["foreign-client"], "tls.key"))
	check(err)
	wrong := gateway.transport.Clone()
	wrong.TLSClientConfig.Certificates = []tls.Certificate{otherKey}
	defer wrong.CloseIdleConnections()
	for _, bad := range []*http.Client{probe, {Transport: wrong, Timeout: time.Second}} {
		coreQAResponse(t, bad, coreQARequest(service("admin-history"), admin, "admin/history", ""), 403, nil)
	}
	for _, entry := range []struct {
		client *http.Client
		base   string
	}{{client, app.origin}, {direct, service("admin-history")}} {
		coreQAResponse(t, entry.client, coreQARequest(entry.base, "", "admin/history", ""), 401, nil)
		coreQAResponse(t, entry.client, coreQARequest(entry.base, admin+"; "+foreign, "admin/history", ""), 401, nil)
		coreQAResponse(t, entry.client, coreQARequest(entry.base, member, "admin/history", ""), 403, nil)
		head := coreQARequest(entry.base, admin, "admin/history", "")
		head.Method = http.MethodHead
		resp, err := entry.client.Do(head)
		check(err)
		resp.Body.Close()
		if resp.StatusCode != 405 {
			t.Fatal("implicit HEAD routed to a GET-only service")
		}
	}
	for _, entry := range []struct {
		client *http.Client
		base   string
	}{{client, app.origin}, {direct, service("agent-presence")}} {
		req := coreQARequest(entry.base, member, "agent/availability", `{"available":true}`)
		req.Header.Add("Origin", "https://invalid.invalid")
		coreQAResponse(t, entry.client, req, 403, nil)
	}

	var q routing.Queue
	call(admin, "admin/queues", `{"name":"Priority"}`, 201, &q)
	call(admin, "admin/members", fmt.Sprintf(`{"queueId":"%s","agentId":"%s"}`, q.ID, agent.ID), 200, nil)
	grant := func(queues string) {
		call(admin, "admin/operations/scopes", fmt.Sprintf(`{"supervisorId":"%s","queueIds":[%s]}`, supervisor.ID, queues), 200, nil)
	}
	grant(fmt.Sprintf("%q", q.ID))
	const submit = "admin/interactions"
	body := fmt.Sprintf(`{"queueId":"%s","externalId":"first","subject":"synthetic-private-text"}`, q.ID)
	call(foreign, submit, body, 404, nil)
	call(member, submit, body, 403, nil)
	// Hold the Router handoff while Intake commits. The temporary failure
	// leaves the production connection and role checks unchanged.
	execSQL(`CREATE FUNCTION public.hold_handoff() RETURNS trigger LANGUAGE plpgsql AS $$
        BEGIN RAISE EXCEPTION 'fixture holds admission'; END $$;
        CREATE TRIGGER hold_handoff BEFORE INSERT ON v2_routing.outbox FOR EACH ROW EXECUTE FUNCTION public.hold_handoff()`)
	dropped := coreQARequest(app.origin, admin, submit, body)
	dropped.Header.Set("Test-Drop-Reply", "yes")
	if resp, err := client.Do(dropped); err == nil {
		resp.Body.Close()
		t.Fatal("expected lost reply")
	}
	var first routing.IntakeReceipt
	select {
	case rec := <-lost:
		check(json.Unmarshal(rec.Body.Bytes(), &first))
		if rec.Code != 202 || first.State != "received" || first.EventID == "" || rec.Header().Get("Location") != "/api/admin/intake/"+first.ID {
			t.Fatal("missing durable intake acknowledgment")
		}
	case <-time.After(time.Second):
		t.Fatal("request failed before receipt")
	}
	receiptPath := "admin/intake/" + first.ID
	call(foreign, receiptPath, "", 404, nil)
	call(admin, submit, strings.Replace(body, "synthetic-private-text", "conflict", 1), 409, nil)
	t.Run("concurrent receipt recovery", func(t *testing.T) {
		for i := range 3 {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				var retry routing.IntakeReceipt
				h := coreQAResponse(t, client, coreQARequest(app.origin, admin, submit, body), 202, &retry)
				if retry.ID != first.ID || retry.EventID != first.EventID || h.Get("Location") != "/api/"+receiptPath {
					t.Fatal("retry changed receipt identity")
				}
			})
		}
	})
	// DR-9. Lose the accepting process without allowing a drain.
	stop["task-initiator"](syscall.SIGKILL)
	call(admin, receiptPath, "", 503, nil)
	call(admin, "admin/history", "", 200, nil)
	stop["task-initiator"] = start("task-initiator")
	// Start another replica on a separate port and require it to become
	// ready via independently verified TLS before releasing the held row.
	replica := probes.Clone()
	replica.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, "127.0.0.1:18499")
	}
	defer replica.CloseIdleConnections()
	stopReplica := launchCore(t, "task-initiator", "127.0.0.1:18499", dirs["task-initiator"], &http.Client{Transport: replica, Timeout: time.Second})
	execSQL("DROP TRIGGER hold_handoff ON v2_routing.outbox")
	execSQL("UPDATE v2_routing.intake_outbox SET dispatch_after=clock_timestamp() WHERE id=$1", first.ID)
	until := time.Now().Add(5 * time.Second)
	for {
		var current routing.IntakeReceipt
		call(admin, receiptPath, "", 200, &current)
		if current.State == "pending" && current.EventID == first.EventID {
			break
		}
		if time.Now().After(until) {
			t.Fatal("replacement relay failed to admit held receipt")
		}
		time.Sleep(75 * time.Millisecond)
	}
	stopReplica(syscall.SIGTERM)
	if h := call(admin, submit, body, 201, nil); h.Get("Location") != "/api/"+receiptPath {
		t.Fatal("missing replay Location")
	}
	t.Log("INT-4/5 lost response, concurrent retries and replacement relays passed")

	// Feed the two committed outbox events through the projection contract.
	// Broker transport and recovery have a separate --history qualification.
	relay, projector := role("v2_event_relay"), role("v2_event_projector")
	for seq := int64(1); seq <= 3; seq++ {
		sent, err := history.RelayOne(ctx, relay, primary, func(ctx context.Context, e history.Event) (int64, error) {
			data, err := json.Marshal(e)
			if err != nil {
				return 0, err
			}
			return seq, history.Project(ctx, projector, e.Subject(), data, seq)
		})
		check(err)
		if sent != (seq <= 2) {
			t.Fatal("expected one receipt and one enqueue")
		}
	}
	var raw json.RawMessage
	call(admin, "admin/history", "", 200, &raw)
	var rows struct{ Events []history.Event }
	check(json.Unmarshal(raw, &rows))
	if len(rows.Events) != 2 || rows.Events[1].EventID != first.EventID || rows.Events[0].Kind != "interaction.enqueued" ||
		bytes.Contains(raw, []byte(primary)) || bytes.Contains(raw, []byte("synthetic-private-text")) || bytes.Contains(raw, []byte("token")) {
		t.Fatal("incorrect or unredacted history")
	}
	enqueue := rows.Events[0].OccurredAt.UTC()
	call(foreign, "admin/history", "", 200, &rows)
	if len(rows.Events) != 0 {
		t.Fatal("history crossed tenant boundary")
	}
	fixture := coreFixture{admin: admin, foreign: foreign, member: member, tenant: primary, other: other, task: first.ID, queue: q.ID, db: owner, call: call, boss: boss, base: app.origin, client: client}
	testInsights(t, fixture)
	testDirectoryPreview(t, fixture)
	testInteractionLog(t, fixture)
	testSchedule(t, fixture)
	testWorkerPool(t, fixture)
	testMediaLibrary(t, fixture)
	testWorkflowResources(t, fixture)
	testOperatorServices(t, fixture, role("v2_operator"))
	testUpdates(t, fixture)
	// Exercise revalidation at the private boundary with an otherwise valid
	// cookie, even when the gateway's earlier lookup would have succeeded.
	recheck := func(want int) {
		t.Helper()
		coreQAResponse(t, direct, coreQARequest(service("admin-history"), foreign, "admin/history", ""), want, nil)
	}
	recheck(200)
	execSQL("UPDATE v2_identity.tenants SET active=false WHERE id=$1", other)
	recheck(401)
	execSQL("UPDATE v2_identity.tenants SET active=true WHERE id=$1", other)
	execSQL("UPDATE v2_identity.users SET active=false WHERE tenant_id=$1", other)
	recheck(401)
	execSQL("UPDATE v2_identity.users SET active=true WHERE tenant_id=$1", other)
	recheck(200)
	execSQL("UPDATE v2_identity.sessions SET expires_at=clock_timestamp() WHERE tenant_id=$1", other)
	recheck(401)
	// The private service only needs an active principal, never a tenant directory or contact details.
	sessions := role("v2_core_session")
	for _, query := range []string{"SELECT id FROM v2_identity.tenants", "SELECT email FROM v2_identity.users"} {
		if _, err := sessions.ExecContext(ctx, query); err == nil {
			t.Error("core reader has unnecessary directory access")
		}
	}
	// INV-3 checks under the restricted PostgreSQL users without API WHERE filters.
	for _, spec := range []struct{ name, table, forbidden string }{
		{"v2_core_session", "v2_identity.sessions", "SELECT password_hash FROM v2_identity.users"},
		{"v2_core_history", "v2_history.events", "SELECT digest FROM v2_history.events"},
	} {
		reader := role(spec.name)
		for _, query := range []string{spec.forbidden, "DELETE FROM " + spec.table + " WHERE false"} {
			if _, err := reader.ExecContext(ctx, query); err == nil {
				t.Fatalf("excessive privileges on %s", spec.table)
			}
		}
		tx, err := reader.BeginTx(ctx, nil)
		check(err)
		_, err = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", other)
		check(err)
		var leaked bool
		check(tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT tenant_id FROM "+spec.table+" WHERE tenant_id<>$1)", other).Scan(&leaked))
		check(tx.Rollback())
		if leaked {
			t.Fatal("restricted reader crossed tenant boundary")
		}
	}
	when := func(start, end time.Time) string {
		return "reporting?from=" + start.Format(time.RFC3339Nano) + "&to=" + end.Format(time.RFC3339Nano)
	}
	report := when(enqueue, enqueue.Add(time.Hour))
	viewer := coreQARequest(app.origin, analyst, report, "")
	viewer.Header.Set("X-Report-Tenant", primary)
	viewer.Header.Set("X-Report-User", agent.ID)
	coreQAResponse(t, client, viewer, 401, nil)
	var counts operations.Report
	call(analyst, when(enqueue.Add(-time.Hour), enqueue), "", 200, &counts)
	if counts.Entered != 0 {
		t.Fatal("exclusive end included enqueue")
	}
	zone, err := time.LoadLocation("America/Toronto")
	check(err)
	day := enqueue.In(zone)
	zoned := "reporting?from=" + day.Format(time.DateOnly) + "&to=" + day.AddDate(0, 0, 1).Format(time.DateOnly) + "&zone=America%2FToronto"
	for _, path := range []string{report, zoned} {
		call(analyst, path, "", 200, &counts)
		if counts.Entered != 1 || counts.QueueVisits != 1 || len(counts.Queues) != 1 || counts.Queues[0].ID != q.ID {
			t.Fatal("wrong report cohort")
		}
		if path == zoned && (counts.Zone != "America/Toronto" || len(counts.Daily) != 1 || counts.Daily[0].Date != day.Format(time.DateOnly) || counts.Daily[0].Entered != counts.Entered) {
			t.Fatal("wrong local day")
		}
	}
	testDailyReports(t, fixture, analyst)
	call(analyst, report+"&to=invalid", "", 422, nil)
	call(admin, report, "", 403, nil)
	t.Log("INV-3, EVT-3 scoped readers, redacted history and report cohorts passed")

	testExportStorage(t, owner)
	_, err = auth.CreateStaff(ctx, primary, account("peer"), "reporting")
	check(err)
	_, err = auth.CreateStaff(ctx, other, account("reporting"), "reporting")
	check(err)
	testExportReplicas(t, fixture, app, dirs, day, analyst, login("core-first", "reporting"),
		login("core-first", "peer"), login("core-second", "reporting"), func() {
			stop["report-exports"](syscall.SIGKILL)
		}, func() { stop["report-exports"] = start("report-exports") }, lost)

	const acquire = `{"available":true}`
	var available routing.AgentSnapshot
	call(member, "agent/availability", acquire, 200, &available)
	if !available.Available || available.Presence == nil {
		t.Fatal("missing session lease")
	}
	renew := fmt.Sprintf(`{"generation":"%s"}`, available.Presence.Generation)
	call(member, "agent/presence", renew, 200, nil)
	call(login("core-first", "agent"), "agent/presence", renew, 409, nil)
	positionBody := fmt.Sprintf(`{"taskId":"%s"}`, first.ID)
	var position struct {
		Position int
		Wait     *struct{ Available bool }
	}
	call(member, "agent/position", positionBody, 200, &position)
	if position.Position != 1 || position.Wait == nil || position.Wait.Available {
		t.Fatalf("wrong position or invented estimate %#v", position)
	}
	call(admin, "agent/position", positionBody, 403, nil)
	execSQL("DELETE FROM v2_routing.queue_members WHERE tenant_id=$1 AND agent_id=$2", primary, agent.ID)
	call(member, "agent/position", positionBody, 404, nil)
	call(admin, "admin/members", fmt.Sprintf(`{"queueId":"%s","agentId":"%s"}`, q.ID, agent.ID), 200, nil)
	var board operations.SupervisorSnapshot
	call(boss, "supervisor", "", 200, &board)
	if len(board.Agents) != 1 || !board.Agents[0].Available || len(board.Queues) != 1 || board.Queues[0].Pending != 1 {
		t.Fatal("incorrect scoped board")
	}
	grant("")
	call(boss, "supervisor", "", 200, &board)
	if len(board.Agents) != 0 || len(board.Queues) != 0 {
		t.Fatal("revoked scope remained visible")
	}
	call(member, "agent/availability", `{"available":false}`, 200, nil)
	call(member, "agent/availability", acquire, 200, &available)
	call(member, "agent/presence", renew, 409, nil)
	renew = fmt.Sprintf(`{"generation":"%s"}`, available.Presence.Generation)
	t.Log("ACD-7/9 session ownership, stale generation and live scope removal passed")

	// PostgreSQL privilege drift must fail readiness even when an existing
	// connection still works. Force the affected profile to reconnect under
	// an overly broad grant in this disposable database and require rejection.
	checkProbe := func(mode, path string, status int) {
		t.Helper()
		resp, err := probe.Get(service(mode) + path)
		check(err)
		resp.Body.Close()
		if resp.StatusCode != status {
			t.Errorf("%s %s expected %d got %d", mode, path, status, resp.StatusCode)
		}
	}
	execSQL("REVOKE INSERT(revision) ON v2_routing.outbox FROM v2_routing")
	checkProbe("task-initiator", "/readyz", 503)
	execSQL("GRANT INSERT(revision) ON v2_routing.outbox TO v2_routing")
	checkProbe("task-initiator", "/readyz", 200)
	execSQL("REVOKE UPDATE(routing_skills) ON v2_routing.queue_members FROM v2_routing")
	checkProbe("task-initiator", "/readyz", 503)
	execSQL("GRANT UPDATE(routing_skills) ON v2_routing.queue_members TO v2_routing")
	checkProbe("task-initiator", "/readyz", 200)
	capacityProfiles := []string{"task-initiator", "agent-presence", "queue-position"}
	execSQL("REVOKE EXECUTE ON FUNCTION v2_routing.channel_open(jsonb,text,text[]) FROM v2_routing")
	for _, mode := range capacityProfiles {
		checkProbe(mode, "/readyz", 503)
	}
	execSQL("GRANT EXECUTE ON FUNCTION v2_routing.channel_open(jsonb,text,text[]) TO v2_routing")
	for _, mode := range capacityProfiles {
		checkProbe(mode, "/readyz", 200)
	}
	execSQL("GRANT SELECT ON v2_history.events TO v2_worker_pool")
	checkProbe("worker-pool", "/readyz", 503)
	execSQL("REVOKE SELECT ON v2_history.events FROM v2_worker_pool")
	checkProbe("worker-pool", "/readyz", 200)
	execSQL("GRANT EXECUTE ON FUNCTION v2_routing.report_task_v1(uuid,bigint,text) TO v2_report_export")
	checkProbe("reporting", "/readyz", 503)
	execSQL("REVOKE EXECUTE ON FUNCTION v2_routing.report_task_v1(uuid,bigint,text) FROM v2_report_export")
	checkProbe("reporting", "/readyz", 200)
	execSQL("GRANT SELECT ON v2_exports.snapshots TO v2_report_export")
	checkProbe("report-exports", "/readyz", 503)
	execSQL("REVOKE SELECT ON v2_exports.snapshots FROM v2_report_export")
	checkProbe("report-exports", "/readyz", 200)
	execSQL("REVOKE EXECUTE ON FUNCTION v2_exports.claim(bytea,uuid,bytea) FROM v2_report_export")
	checkProbe("report-exports", "/readyz", 503)
	execSQL("GRANT EXECUTE ON FUNCTION v2_exports.claim(bytea,uuid,bytea) TO v2_report_export")
	checkProbe("report-exports", "/readyz", 200)
	execSQL("DROP POLICY tenant_scope ON v2_routing.interactions")
	checkProbe("live-supervision", "/readyz", 503)
	execSQL(`CREATE POLICY tenant_scope ON v2_routing.interactions
		USING (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid)
		WITH CHECK (tenant_id = nullif(current_setting('app.current_tenant',true),'')::uuid)`)
	checkProbe("live-supervision", "/readyz", 200)
	execSQL("GRANT SELECT(digest) ON v2_history.events TO v2_core_history")
	checkProbe("admin-history", "/readyz", 503)
	checkProbe("admin-history", "/healthz", 200)
	execSQL("SELECT pg_terminate_backend(pid,1000) FROM pg_stat_activity WHERE datname=current_database() AND usename='v2_core_history'")
	checkProbe("admin-history", "/readyz", 503)
	call(admin, "admin/history", "", 503, nil)
	call(analyst, report, "", 200, nil)
	execSQL("REVOKE SELECT(digest) ON v2_history.events FROM v2_core_history")
	checkProbe("admin-history", "/readyz", 200)
	call(admin, "admin/history", "", 200, nil)

	// A second tenant instance represents a rolling rollback to a smaller
	// selection. It keeps the same session and uses embedded intake only.
	partial, err := newCoreGateway("admin-history", dirs["platform-tenant"], false, false)
	check(err)
	partial.transport.DialContext = gateway.transport.DialContext
	defer partial.transport.CloseIdleConnections()
	rolling := &application{identity: auth, router: app.router, routingDB: db, core: partial, operations: app.operations}
	restored := httptest.NewUnstartedServer(rolling.routes())
	rolling.host = restored.Listener.Addr().String()
	rolling.origin = "https://" + rolling.host
	restored.StartTLS()
	defer restored.Close()
	testExportRollback(t, restored, analyst, day)
	for _, target := range []struct {
		mode, cookie, path, body string
		budget                   time.Duration
	}{
		{"directory", admin, "directory/contacts", `{"action":"books"}`, 10 * time.Second},
		{"workflow-preview", admin, "admin/workflows/catalog", "", 10 * time.Second},
		{"queue-insights", admin, "admin/queue-insights", "", 10 * time.Second},
		{"delivery-health", admin, "admin/delivery-health", "", 10 * time.Second},
		{"worker-health", admin, "admin/worker-health", "", 10 * time.Second},
		{"task-initiator", admin, receiptPath, "", 10 * time.Second},
		{"admin-history", admin, "admin/history", "", 10 * time.Second},
		{"reporting", analyst, report, "", 10 * time.Second},
		{"live-supervision", boss, "supervisor", "", 4 * time.Second},
		{"agent-presence", member, "agent/presence", renew, 4 * time.Second},
		{"queue-position", member, "agent/position", positionBody, 3 * time.Second},
		{"interaction-log", admin, "admin/interaction-log/" + first.ID, "", 10 * time.Second},
		{"schedule", admin, "admin/schedules", "", 10 * time.Second},
		{"worker-pool", admin, "admin/jobs", "", 10 * time.Second},
		{"media-library", admin, "admin/media-library", "", 10 * time.Second},
	} {
		stop[target.mode](syscall.SIGTERM)
		since := time.Now()
		call(target.cookie, target.path, target.body, 503, nil)
		if time.Since(since) >= target.budget {
			t.Fatal("failure exceeded client deadline")
		}
		call(target.cookie, "session", "", 200, nil)
		if target.mode == "admin-history" {
			call(admin, receiptPath, "", 200, nil)
			coreQAResponse(t, restored.Client(), coreQARequest(rolling.origin, admin, "admin/history", ""), 503, nil)
		} else {
			call(admin, "admin/history", "", 200, nil)
		}
		if target.mode == "task-initiator" {
			var recovered routing.IntakeReceipt
			coreQAResponse(t, restored.Client(), coreQARequest(rolling.origin, admin, submit, body), 201, &recovered)
			if recovered.ID != first.ID || recovered.EventID != first.EventID {
				t.Fatal("rolling rollback changed receipt identity")
			}
		}
		stop[target.mode] = start(target.mode)
		call(target.cookie, target.path, target.body, 200, nil)
		t.Logf("TOP-5/6 %s isolated outage and restart passed", target.mode)
	}
	fixture.foreign = login("core-second", "admin")
	testPriority(t, fixture, func(mode string) {
		stop[mode](syscall.SIGTERM)
		stop[mode] = start(mode)
	})
	testCampaigns(t, fixture)
	testServicePurge(t, fixture)
	// Backpressure from the real bounded intake queue must survive both hops.
	execSQL(`INSERT INTO v2_routing.intake_outbox(tenant_id,queue_id,external_id,subject,dispatch_after)
        SELECT $1,$2,'held-'||n,'fixture',clock_timestamp()+interval '1 hour' FROM generate_series(1,1000)n`, primary, q.ID)
	if h := call(admin, submit, strings.Replace(body, "first", "blocked", 1), 429, nil); h.Get("Retry-After") != "30" {
		t.Fatal("missing intake Retry-After")
	}
	// A slow first session lookup counts against the board's four seconds.
	blocked, err := owner.BeginTx(ctx, nil)
	check(err)
	defer blocked.Rollback()
	_, err = blocked.ExecContext(ctx, "LOCK TABLE v2_identity.sessions IN ACCESS EXCLUSIVE MODE")
	check(err)
	since := time.Now()
	call(boss, "supervisor", "", 503, nil)
	if time.Since(since) >= 4*time.Second {
		t.Fatal("gateway authentication exceeded board deadline")
	}
	check(blocked.Rollback())
	call(boss, "supervisor", "", 200, nil)
	call(admin, "logout", "{}", 200, nil)
	call(admin, "admin/history", "", 401, nil)
	coreQAResponse(t, direct, coreQARequest(service("admin-history"), admin, "admin/history", ""), 401, nil)
	for _, mode := range modes {
		stop[mode](syscall.SIGTERM)
	}
}
