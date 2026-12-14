//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/wirejson"
)

func TestCallbackLifecyclePostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_LIFECYCLE_QA") != "1" {
		t.Skip("requires disposable callback lifecycle PostgreSQL authority")
	}
	chrome := os.Getenv("V2_CALLBACK_LIFECYCLE_CHROME_QA") == "1"
	timeout := 30 * time.Second
	if chrome {
		timeout = 90 * time.Second
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	owner, config := stationServiceFixtureDB(t, ctx)
	state := seedBrowserIntentDatabase(t, ctx, owner)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := owner.ExecContext(cleanup, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
			WHERE (tenant_id,generation)=($1,$2)`, state.Tenant, state.Binding); err != nil {
			t.Error("disable lifecycle fixture binding:", err)
		}
	})
	reader := stationServiceFixtureLogin(t, ctx, owner, config, callbackLifecycleRole)
	for _, query := range []string{
		`SELECT event_id FROM v2_history.events LIMIT 0`,
		`SELECT interaction_id FROM v2_voice.callback_deferral_pilot_outstanding LIMIT 0`,
		`SELECT id FROM v2_routing.queues LIMIT 0`,
	} {
		_, err := reader.ExecContext(ctx, query)
		var pgerr *pgconn.PgError
		if !errors.As(err, &pgerr) || pgerr.Code != "42501" {
			t.Fatal("the aggregate role did not deny a direct table read")
		}
	}
	app, _ := browserLinkFixtureApplication(t, config)
	disabled := app.routes()
	app.callbackLifecycleDB = reader

	var actualQueue, queueName, interaction, agent string
	var asOf time.Time
	err := owner.QueryRowContext(ctx, `SELECT q.id,q.name,c.callback_task,m.agent_id,clock_timestamp()
		FROM v2_voice.callback_requests c JOIN v2_routing.queues q ON (q.tenant_id,q.id)=(c.tenant_id,c.queue_id)
		JOIN v2_routing.queue_members m ON (m.tenant_id,m.queue_id)=(q.tenant_id,q.id)
		WHERE (c.tenant_id,c.binding)=($1,$2)`, state.Tenant, state.Binding).Scan(&actualQueue, &queueName, &interaction, &agent, &asOf)
	if err != nil {
		t.Fatal(err)
	}
	const emptyName = "Empty callback reporting queue"
	var emptyQueue, foreignTenant, foreignQueue string
	lifecycleFixtureScan(t, ctx, owner, `INSERT INTO v2_routing.queues (tenant_id,name) VALUES ($1,$2) RETURNING id`,
		[]any{state.Tenant, emptyName}, &emptyQueue)
	if chrome {
		runCallbackLifecycleChrome(t, ctx, config, app, state.Tenant, actualQueue, queueName, emptyQueue)
		return
	}
	api := httptest.NewTLSServer(app.routes())
	defer api.Close()
	lifecycleFixtureScan(t, ctx, owner, `INSERT INTO v2_identity.tenants (slug,name,provision_digest)
		VALUES ('outside-lifecycle-qa','Other lifecycle tenant',decode('00','hex')) RETURNING id`, nil, &foreignTenant)
	lifecycleFixtureScan(t, ctx, owner, `INSERT INTO v2_routing.queues (tenant_id,name) VALUES ($1,'Other callback queue') RETURNING id`,
		[]any{foreignTenant}, &foreignQueue)

	reporter, reportCookie := lifecycleFixtureLogin(t, ctx, app, api, state.Tenant, "reporting")
	supervisor, supervisorCookie := lifecycleFixtureLogin(t, ctx, app, api, state.Tenant, "supervisor")
	ownerCookie := browserLinkFixtureSignIn(t, ctx, api, app.host, state.Tenant)
	const reportingQueues = "/api/reporting/callback-queues"
	const supervisorQueues = "/api/supervisor/callback-queues"
	from, to := asOf.UTC().Add(-time.Minute), asOf.UTC().Add(time.Minute)
	report := lifecycleFixtureCountsPath("reporting", actualQueue, from, to)
	supervise := lifecycleFixtureCountsPath("supervisor", actualQueue, from, to)
	request := httptest.NewRequest(http.MethodGet, app.origin+reportingQueues, nil)
	request.AddCookie(reportCookie)
	blocked := httptest.NewRecorder()
	disabled.ServeHTTP(blocked, request)
	if blocked.Code != http.StatusNotFound {
		t.Fatalf("callback lifecycle route is exposed with the optional database disabled: HTTP %d", blocked.Code)
	}
	var queues struct {
		Queues []callbackLifecycleQueue `json:"queues"`
	}
	get := func(path string, cookie *http.Cookie, status int) []byte {
		return lifecycleFixtureGet(t, ctx, api, app.host, path, cookie, status)
	}
	if raw := get(reportingQueues, reportCookie, http.StatusOK); !wirejson.Decode(raw, &queues) || len(queues.Queues) != 2 ||
		queues.Queues[0] != (callbackLifecycleQueue{ID: actualQueue, Name: queueName}) ||
		queues.Queues[1] != (callbackLifecycleQueue{ID: emptyQueue, Name: emptyName}) {
		t.Fatal("Reporting queue picker did not retain its empty queue or deterministic order")
	}
	if raw := get(supervisorQueues, supervisorCookie, http.StatusOK); string(raw) != "{\"queues\":[]}\n" {
		t.Fatal("unscoped Supervisor queue picker did not return an empty list")
	}
	get(supervise, supervisorCookie, http.StatusNotFound)
	get(report, ownerCookie, http.StatusForbidden)
	get(supervise, reportCookie, http.StatusForbidden)
	get(report, nil, http.StatusUnauthorized)
	get(lifecycleFixtureCountsPath("reporting", foreignQueue, from, to), reportCookie, http.StatusNotFound)
	get(lifecycleFixtureCountsPath("reporting", actualQueue, from, from.Add(32*24*time.Hour)), reportCookie, http.StatusUnprocessableEntity)
	get(report+"&queueId="+actualQueue, reportCookie, http.StatusUnprocessableEntity)
	lifecycleFixtureAssertCounts(t, get(report, reportCookie, http.StatusOK), queueName, from, to, 1)
	lifecycleFixtureAssertCounts(t, get(lifecycleFixtureCountsPath("reporting", emptyQueue, from, to), reportCookie, http.StatusOK), emptyName, from, to, 0)

	// A byte-exact History record and matching outbox cannot create a verified
	// pickup without the original native pickup authority.
	lifecycleFixtureSeedUnprovedPickup(t, ctx, owner, state.Tenant, interaction, agent, asOf.UTC())
	lifecycleFixtureAssertCounts(t, get(report, reportCookie, http.StatusOK), queueName, from, to, 1)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_operations.supervisor_queues (tenant_id,supervisor_id,queue_id) VALUES ($1,$2,$3)`,
		state.Tenant, supervisor.ID, actualQueue)
	if raw := get(supervisorQueues, supervisorCookie, http.StatusOK); !wirejson.Decode(raw, &queues) || len(queues.Queues) != 1 ||
		queues.Queues[0] != (callbackLifecycleQueue{ID: actualQueue, Name: queueName}) {
		t.Fatal("Supervisor did not acquire exactly the granted original queue")
	}
	lifecycleFixtureAssertCounts(t, get(supervise, supervisorCookie, http.StatusOK), queueName, from, to, 1)
	stationServiceFixtureExec(t, ctx, owner, `DELETE FROM v2_operations.supervisor_queues WHERE (tenant_id,supervisor_id,queue_id)=($1,$2,$3)`,
		state.Tenant, supervisor.ID, actualQueue)
	get(supervise, supervisorCookie, http.StatusNotFound)
	if raw := get(supervisorQueues, supervisorCookie, http.StatusOK); string(raw) != "{\"queues\":[]}\n" {
		t.Fatal("the same Supervisor session retained a revoked queue")
	}

	// One current candidate plus 511 period candidates is still usable. The
	// next candidate suppresses every count and the selected queue metadata.
	lifecycleFixtureAddCandidates(t, ctx, owner, state.Tenant, interaction, 1000, 1509, asOf)
	lifecycleFixtureAssertCounts(t, get(report, reportCookie, http.StatusOK), queueName, from, to, 1)
	lifecycleFixtureAddCandidates(t, ctx, owner, state.Tenant, interaction, 1510, 1510, asOf)
	if raw := get(report, reportCookie, http.StatusUnprocessableEntity); string(raw) != "{\"error\":\"Too much callback activity for this selection.\"}\n" {
		t.Fatal("combined lifecycle overflow disclosed partial counts or queue metadata")
	}
	reportHash := sha256.Sum256([]byte(reportCookie.Value))
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second'
		WHERE (tenant_id,user_id,token_hash)=($1,$2,$3)`, state.Tenant, reporter.ID, reportHash[:])
	get(reportingQueues, reportCookie, http.StatusUnauthorized)
}

func lifecycleFixtureScan(t *testing.T, ctx context.Context, db *sql.DB, query string, args []any, dst ...any) {
	t.Helper()
	if err := db.QueryRowContext(ctx, query, args...).Scan(dst...); err != nil {
		t.Fatal(err)
	}
}

func lifecycleFixtureLogin(t *testing.T, ctx context.Context, app *application, api *httptest.Server,
	tenant, role string) (identity.Staff, *http.Cookie) {
	t.Helper()
	account := lifecycleFixtureAccount(t, ctx, app, tenant, role)
	payload, err := json.Marshal(map[string]string{"tenant": "hqa-" + tenant, "email": account.Email, "password": lifecycleFixturePassword})
	if err != nil {
		t.Fatal(err)
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, api.URL+"/api/login", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	r.Host = app.host
	r.Header.Set("Origin", app.origin)
	r.Header.Set("Content-Type", "application/json")
	resp, err := api.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("normal %s sign-in returned HTTP %d", role, resp.StatusCode)
	}
	for _, cookie := range resp.Cookies() {
		if cookie.Name != sessionCookie || cookie.Value == "" || !cookie.Secure || !cookie.HttpOnly {
			continue
		}
		live, err := app.identity.Session(ctx, cookie.Value)
		if err != nil || live.TenantID != tenant || live.UserID != account.ID || live.Role != role {
			t.Fatalf("normal sign-in returned a cookie for the wrong %s identity: %v", role, err)
		}
		return account, cookie
	}
	t.Fatalf("normal %s sign-in did not issue its authenticated cookie", role)
	return identity.Staff{}, nil
}

const lifecycleFixturePassword = "Disposable callback lifecycle reporting login"

func lifecycleFixtureAccount(t *testing.T, ctx context.Context, app *application, tenant, role string) identity.Staff {
	t.Helper()
	email := role + "@callback-lifecycle.invalid"
	account, err := app.identity.CreateStaff(ctx, tenant, identity.AccountInput{
		Email: email, DisplayName: "Callback " + role, Password: lifecycleFixturePassword,
	}, role)
	if err != nil {
		t.Fatalf("prepare %s identity: %v", role, err)
	}
	return account
}

func lifecycleFixtureCountsPath(role, queue string, from, to time.Time) string {
	query := url.Values{"queueId": {queue}, "from": {from.Format(time.RFC3339Nano)}, "to": {to.Format(time.RFC3339Nano)}}
	return "/api/" + role + "/callbacks?" + query.Encode()
}

func lifecycleFixtureGet(t *testing.T, ctx context.Context, api *httptest.Server, host, path string, cookie *http.Cookie, want int) []byte {
	t.Helper()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, api.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Host = host
	if cookie != nil {
		r.AddCookie(cookie)
	}
	resp, err := api.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != want || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("lifecycle %s returned HTTP %d (want %d) cache=%q", path, resp.StatusCode, want, resp.Header.Get("Cache-Control"))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2049))
	if err != nil || len(raw) > 2048 {
		t.Fatalf("read bounded lifecycle fixture response: %v", err)
	}
	return raw
}

func lifecycleFixtureAssertCounts(t *testing.T, raw []byte, queue string, from, to time.Time, waiting int64) {
	t.Helper()
	var got callbackLifecycleCounts
	if !wirejson.Decode(raw, &got) || got.Queue.Name != queue || !validCallbackStationServiceTime(got.AsOf) ||
		!got.From.Equal(from) || !got.To.Equal(to) || got.Current.Waiting != waiting || got.Current.Deferred != 0 ||
		got.Window.Deferred != 0 || got.Window.Resumed != 0 || got.Window.VerifiedPickups != 0 || got.Window.VerifiedCompletions != 0 {
		t.Fatalf("unexpected scoped lifecycle counts: queue=%q waiting=%d deferred=%d period=%+v", got.Queue.Name, got.Current.Waiting, got.Current.Deferred, got.Window)
	}
}

func lifecycleFixtureSeedUnprovedPickup(t *testing.T, ctx context.Context, owner *sql.DB, tenant, interaction, agent string, at time.Time) {
	t.Helper()
	event := history.Event{Version: 1, EventID: stationServiceFixtureUUID(t), TenantID: tenant, InteractionID: interaction,
		Revision: 3, Kind: "interaction.callback_bridged", OccurredAt: at}
	body, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(body)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_routing.outbox (tenant_id,id,interaction_id,revision,event_kind,agent_id,occurred_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, tenant, event.EventID, interaction, event.Revision, event.Kind, agent, at)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_history.events (tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
		VALUES ($1,$2,$3,$4,$5,$6,$7,1)`, tenant, event.EventID, interaction, event.Revision, event.Kind, at, digest[:])
}

func lifecycleFixtureAddCandidates(t *testing.T, ctx context.Context, owner *sql.DB, tenant, interaction string, first, last int, at time.Time) {
	t.Helper()
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_history.events (tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
		SELECT $1,gen_random_uuid(),$2,n,'interaction.callback_bridged',$5,sha256('unmatched lifecycle candidate'::bytea),n
		FROM generate_series($3::int,$4::int) AS rows(n)`, tenant, interaction, first, last, at)
}
