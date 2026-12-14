package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/voicewire"
)

type stationServiceAttemptFixture struct {
	tenant, attempt, runtime, request string
	agent, task                       string
	session, sibling                  []byte
	token                             string
	deadline                          time.Time
}

type stationServiceNativeSeed struct {
	attempt, runtime, core, boot string
	tokenDigest                  [32]byte
	ttl                          time.Duration
}

func (f stationServiceAttemptFixture) claim() callbackStationServiceClaim {
	return callbackStationServiceClaim{Tenant: f.tenant, Attempt: f.attempt, Runtime: f.runtime, Request: f.request}
}

func stationServiceFixtureUUID(t *testing.T) string {
	t.Helper()
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	raw[6] = raw[6]&15 | 64
	raw[8] = raw[8]&63 | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:])
}

func stationServiceFixtureExec(t *testing.T, ctx context.Context, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.ExecContext(ctx, query, args...); err != nil {
		line, _, _ := strings.Cut(query, "\n")
		t.Fatalf("prepare disposable station service fixture [%s]: %v", line, err)
	}
}

func stationServiceFixtureDB(t *testing.T, ctx context.Context) (*sql.DB, *pgx.ConnConfig) {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil || config.User != "station_qa" || !regexp.MustCompile(`^ppv2_offer_qa_[a-z0-9_]+$`).MatchString(config.Database) {
		t.Fatal("station service requires the disposable callback QA administrator DSN")
	}
	db := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = db.Close() })
	var name, role string
	if err := db.QueryRowContext(ctx, "SELECT current_database(),session_user").Scan(&name, &role); err != nil ||
		name != config.Database || role != config.User {
		t.Fatal("could not authenticate the disposable callback QA administrator")
	}
	return db, config
}

func stationServiceFixtureLogin(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig, role string) *sql.DB {
	t.Helper()
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		t.Fatal(err)
	}
	// Fixed role identifiers and a generated lowercase hex credential.
	password := hex.EncodeToString(secret[:])
	if _, err := owner.ExecContext(ctx, "ALTER ROLE "+role+" PASSWORD '"+password+"'"); err != nil {
		t.Fatal("could not provision the disposable station service login")
	}
	login := config.Copy()
	login.User = role
	login.Password = password
	delete(login.RuntimeParams, "role")
	db := stdlib.OpenDB(*login)
	t.Cleanup(func() { _ = db.Close() })
	var sessionRole, effectiveRole string
	if err := db.QueryRowContext(ctx, "SELECT session_user,current_user").Scan(&sessionRole, &effectiveRole); err != nil {
		var state interface{ SQLState() string }
		if errors.As(err, &state) {
			t.Fatalf("could not authenticate disposable role %s, SQLSTATE %s", role, state.SQLState())
		}
		t.Fatalf("could not authenticate disposable role %s", role)
	}
	if sessionRole != role || effectiveRole != role {
		t.Fatalf("the disposable connection did not use its exact %s authority", role)
	}
	return db
}

func seedStationServiceFixture(t *testing.T, ctx context.Context, db *sql.DB) (stationServiceAttemptFixture, stationServiceAttemptFixture, string) {
	t.Helper()
	return seedStationServiceFixtureVersions(t, ctx, db, 1, 1)
}

func seedStationServiceFixtureVersions(t *testing.T, ctx context.Context, db *sql.DB, first, second int) (stationServiceAttemptFixture, stationServiceAttemptFixture, string) {
	t.Helper()
	firstAttempt, secondAttempt, oldRuntime, _ := seedStationServiceFixtures(t, ctx, db, first, second, nil)
	return firstAttempt, secondAttempt, oldRuntime
}

func seedStationServiceFixtures(t *testing.T, ctx context.Context, db *sql.DB, first, second int, native *stationServiceNativeSeed) (stationServiceAttemptFixture, stationServiceAttemptFixture, string, string) {
	t.Helper()
	tenant, runtime, oldRuntime := stationServiceFixtureUUID(t), stationServiceFixtureUUID(t), stationServiceFixtureUUID(t)
	binding, queue, observation, core := stationServiceFixtureUUID(t), stationServiceFixtureUUID(t), stationServiceFixtureUUID(t), stationServiceFixtureUUID(t)
	boot, firstTTL := stationServiceFixtureUUID(t), 8*time.Second
	if native != nil {
		runtime, core, boot, firstTTL = native.runtime, native.core, native.boot, native.ttl
	}
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_identity.tenants (id,slug,name,provision_digest)
		VALUES ($1::uuid,'service-qa-'||$1::uuid::text,'Station service QA',decode('00','hex'))`, tenant)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES ($1,$2,'Station service QA')`, tenant, queue)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.bindings
		(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
		VALUES ($1,$2,$3,true,true,true,true,true)`, tenant, queue, binding)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := db.ExecContext(cleanup, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
			WHERE tenant_id=$1 AND generation=$2 AND enabled`, tenant, binding); err != nil {
			t.Error("disable disposable station service binding:", err)
		}
	})
	workflow, author := stationServiceFixtureUUID(t), stationServiceFixtureUUID(t)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash)
		VALUES ($1,$2,'author@example.invalid','Station service QA','admin',decode('00','hex'),decode('00','hex'))`, tenant, author)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active)
		VALUES ($1,$2,'Station service QA','voice','standard',1,1)`, tenant, workflow)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_workflow.revisions (tenant_id,workflow_id,number,digest,snapshot,author_id)
		VALUES ($1,$2,1,repeat('a',64),convert_to('{"channel":"voice"}','UTF8'),$3)`, tenant, workflow, author)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id)
		VALUES ($1,$2,1,0,$3)`, tenant, workflow, author)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.workflow_bindings
		(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
		VALUES ($1,$2,$3,$4,1,repeat('a',64),convert_to('{"channel":"voice"}','UTF8'),true,true)`, tenant, binding, queue, workflow)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.observations (tenant_id,binding,queue_id,id,opened_at)
		VALUES ($1,$2,$3,$4,clock_timestamp())`, tenant, binding, queue, observation)
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.callback_station_runtimes
		(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,opened_at,retired_at)
		VALUES ($1,$2,$3,$4,gen_random_uuid(),$5,$6,clock_timestamp()-interval '1 minute',clock_timestamp()),
		       ($1,$7,$3,$4,$8,$5,$6,clock_timestamp(),NULL)`, tenant, oldRuntime, binding, queue, core, observation, runtime, boot)
	seed := func(number int, ttl time.Duration, evidenceVersion int) stationServiceAttemptFixture {
		f := stationServiceAttemptFixture{tenant: tenant, runtime: runtime, attempt: stationServiceFixtureUUID(t), request: stationServiceFixtureUUID(t),
			agent: stationServiceFixtureUUID(t), task: stationServiceFixtureUUID(t)}
		if native != nil {
			f.attempt = native.attempt
		}
		tokenKey := sha256.Sum256([]byte("owner " + f.attempt))
		f.token = tenant + "." + base64.RawURLEncoding.EncodeToString(tokenKey[:])
		session, sibling := sha256.Sum256([]byte(f.token)), sha256.Sum256([]byte("sibling "+f.attempt))
		f.session, f.sibling = session[:], sibling[:]
		source, call, conversion := stationServiceFixtureUUID(t), stationServiceFixtureUUID(t), stationServiceFixtureUUID(t)
		var entered time.Time
		if err := db.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&entered); err != nil {
			t.Fatal(err)
		}
		f.deadline = entered.Add(ttl)
		callDeadline := entered.Add(time.Minute)
		stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash)
			VALUES ($1,$2,$3,'Station service QA','agent',decode('00','hex'),decode('00','hex'))`, tenant, f.agent, fmt.Sprintf("station-%d@example.invalid", number))
		stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_identity.sessions (tenant_id,user_id,token_hash,expires_at)
			VALUES ($1,$2,$3,$5),($1,$2,$4,$5)`, tenant, f.agent, session[:], sibling[:], entered.Add(time.Hour))
		stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_routing.queue_members (tenant_id,queue_id,agent_id) VALUES ($1,$2,$3)`, tenant, queue, f.agent)
		stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_routing.agent_state (tenant_id,agent_id,available) VALUES ($1,$2,true)`, tenant, f.agent)
		stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
			VALUES ($1,$2,$3,$4,$5,'parked',$6,$7,gen_random_uuid())`, tenant, binding, queue, call, observation, callDeadline, core)
		stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,voice_deadline,enqueued_at)
			VALUES ($1,$2,$3,$4,'Local voice call','callback_converted',$5,$6)`, tenant, queue, source, "voice:"+call, callDeadline, entered)
		stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_routing.interactions
			(tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id,enqueued_at,assigned_agent_id,revision)
			VALUES ($1,$2,$3,'callback:'||$4::text,'Local queue callback','callback_reserved','callback',$5,$6,$7,2)`,
			tenant, queue, f.task, conversion, source, entered, f.agent)
		stationServiceFixtureExec(t, ctx, db, `UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup',
			switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup' WHERE tenant_id=$1 AND id=$2`, tenant, call)
		stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.callback_requests
			(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'local_fixture',clock_timestamp()-interval '1 second',clock_timestamp())`,
			tenant, conversion, call, binding, queue, source, f.task)
		stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.callback_reservations
			(tenant_id,attempt_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline)
			VALUES ($1,$2,$3,$4,$5,$6,1,$7,$8,$9)`, tenant, f.attempt, f.task, binding, queue, f.agent, f.request, session[:], f.deadline)
		digest := sha256.Sum256([]byte("service intent " + f.attempt))
		if native != nil {
			digest = native.tokenDigest
		}
		if evidenceVersion == 1 {
			stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.callback_station_service_intents
				(tenant_id,attempt_id,runtime_id,request_id,token_digest,enabled)
				VALUES ($1,$2,$3,$4,$5,true)`, tenant, f.attempt, runtime, f.request, digest[:])
		} else {
			stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.callback_station_service_intents
				(tenant_id,attempt_id,runtime_id,request_id,token_digest,enabled,evidence_version)
				VALUES ($1,$2,$3,$4,$5,true,$6)`, tenant, f.attempt, runtime, f.request, digest[:], evidenceVersion)
		}
		return f
	}
	firstAttempt := seed(1, firstTTL, first)
	var secondAttempt stationServiceAttemptFixture
	if native == nil {
		secondAttempt = seed(2, 30*time.Second, second)
	}
	return firstAttempt, secondAttempt, oldRuntime, observation
}

type stationServiceFixtureTLS struct {
	root     *x509.CertPool
	ca       *x509.Certificate
	server   tls.Certificate
	executor tls.Certificate
	witness  tls.Certificate
	other    tls.Certificate
	switcher tls.Certificate
}

func newStationServiceFixtureTLS(t *testing.T) stationServiceFixtureTLS {
	t.Helper()
	caPub, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Minute),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	rawCA, err := x509.CreateCertificate(rand.Reader, ca, ca, caPub, caKey)
	if err != nil {
		t.Fatal(err)
	}
	root, err := x509.ParseCertificate(rawCA)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(root)
	leaf := func(serial int64, name string, usage x509.ExtKeyUsage) tls.Certificate {
		pub, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{name}, NotBefore: ca.NotBefore,
			NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
		der, err := x509.CreateCertificate(rand.Reader, cert, root, pub, caKey)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	}
	return stationServiceFixtureTLS{
		root: pool, ca: root, server: leaf(2, voicewire.ServerName, x509.ExtKeyUsageServerAuth),
		executor: leaf(3, callbackStationServiceExecutorName, x509.ExtKeyUsageClientAuth),
		witness:  leaf(4, callbackStationServiceWitnessName, x509.ExtKeyUsageClientAuth),
		other:    leaf(5, callbackStationServiceExecutorName, x509.ExtKeyUsageClientAuth),
		switcher: leaf(6, voicewire.SwitchName, x509.ExtKeyUsageClientAuth),
	}
}

func (p stationServiceFixtureTLS) client(t *testing.T, cert tls.Certificate) *http.Client {
	t.Helper()
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, ServerName: voicewire.ServerName,
		RootCAs: p.root, Certificates: []tls.Certificate{cert}}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 3 * time.Second}
}

func (p stationServiceFixtureTLS) start(t *testing.T, handler http.Handler, enabled bool) *httptest.Server {
	t.Helper()
	server := httptest.NewUnstartedServer(handler)
	server.TLS = &tls.Config{Certificates: []tls.Certificate{p.server}, MinVersion: tls.VersionTLS13,
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: p.root,
		VerifyConnection: func(state tls.ConnectionState) error { return voiceTLSVerify(state, enabled) }}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server
}

type stationServiceFixtureReply struct {
	Outcome    string     `json:"outcome"`
	Deadline   *time.Time `json:"deadline"`
	Digest     string     `json:"digest"`
	RecordedAt *time.Time `json:"recordedAt"`
}

func stationServiceFixturePost(ctx context.Context, client *http.Client, server *httptest.Server, path string, body any, drop bool) (int, []byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+path, bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	req.Host = voicewire.ServerName
	req.Header.Set("Content-Type", "application/json")
	if drop {
		req.Header.Set("X-Station-QA-Drop-Reply", "1")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	return resp.StatusCode, raw, err
}

func requireStationServiceFixtureReply(t *testing.T, status int, raw []byte, err error, want int) stationServiceFixtureReply {
	t.Helper()
	if err != nil || status != want {
		t.Fatalf("private station response status %d, want %d: %v, reply %s", status, want, err, raw)
	}
	var reply stationServiceFixtureReply
	if want == http.StatusOK {
		if err := json.Unmarshal(raw, &reply); err != nil {
			t.Fatalf("could not decode station service response: %v", err)
		}
	} else if len(raw) != 0 && (want != http.StatusNotFound || string(raw) != "404 page not found\n") {
		t.Fatal("private denial disclosed a response body")
	}
	return reply
}

func grantStationServiceFixture(t *testing.T, ctx context.Context, db *sql.DB, f stationServiceAttemptFixture,
	role, purpose string, cert tls.Certificate) {
	t.Helper()
	fingerprint := sha256.Sum256(cert.Certificate[0])
	stationServiceFixtureExec(t, ctx, db, `INSERT INTO v2_voice.callback_station_service_grants
		(role_oid,leaf_fingerprint,tenant_id,attempt_id,runtime_id,purpose,enabled,not_before,not_after)
		VALUES ($1::regrole::oid,$2,$3,$4,$5,$6,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute')`,
		role, fingerprint[:], f.tenant, f.attempt, f.runtime, purpose)
}

func stationServiceFixtureClock(t *testing.T, ctx context.Context, db *sql.DB) time.Time {
	t.Helper()
	var now time.Time
	if err := db.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&now); err != nil {
		t.Fatal(err)
	}
	return now.UTC()
}

func assertStationServiceFixtureCapacity(t *testing.T, ctx context.Context, db *sql.DB, f stationServiceAttemptFixture, claimed bool) {
	t.Helper()
	var held, claimOK, eventFree bool
	err := db.QueryRowContext(ctx, `SELECT i.state='callback_reserved' AND i.assigned_agent_id=r.agent_id AND i.revision=r.offer_revision+1
		     AND r.state='reserved' AND r.agent_id=$3 AND r.interaction_id=$4 AND r.deadline=$5 AND a.available,
		CASE WHEN $6 THEN c.attempt_id IS NOT NULL AND c.runtime_id=$7 AND c.deadline=$5 AND c.settled_at IS NULL AND c.station_leg IS NULL
		     AND c.token_digest=p.token_digest AND c.issued_at=p.claimed_at
		     ELSE c.attempt_id IS NULL AND p.claimed_at IS NULL END,
		NOT EXISTS (SELECT FROM v2_routing.outbox o WHERE o.tenant_id=r.tenant_id AND o.interaction_id=i.id)
		FROM v2_voice.callback_reservations r
		JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		JOIN v2_routing.agent_state a ON a.tenant_id=r.tenant_id AND a.agent_id=r.agent_id
		JOIN v2_voice.callback_station_service_intents p ON p.tenant_id=r.tenant_id AND p.attempt_id=r.attempt_id
		LEFT JOIN v2_voice.callback_station_claims c ON c.tenant_id=r.tenant_id AND c.attempt_id=r.attempt_id
		WHERE r.tenant_id=$1 AND r.attempt_id=$2`, f.tenant, f.attempt, f.agent, f.task, f.deadline, claimed, f.runtime).
		Scan(&held, &claimOK, &eventFree)
	if err != nil || !held || !claimOK || !eventFree {
		t.Fatalf("station claim or evidence changed held callback capacity: held=%t claim=%t no-events=%t err=%v", held, claimOK, eventFree, err)
	}
}

func assertStationServiceFixtureEvidence(t *testing.T, ctx context.Context, db *sql.DB, evidence callbackStationServiceEvidence,
	reply stationServiceFixtureReply) {
	t.Helper()
	var canonical, digest []byte
	var leg string
	var sequence int64
	var rawAt, recorded time.Time
	err := db.QueryRowContext(ctx, `SELECT e.canonical_body,e.digest,e.leg,e.sequence,e.raw_at,e.recorded_at
		FROM v2_voice.callback_station_service_evidence e
		JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id,runtime_id,switch_core,observation_id)
		WHERE e.tenant_id=$1 AND e.attempt_id=$2 AND e.runtime_id=$3 AND e.kind=$4`,
		evidence.Tenant, evidence.Attempt, evidence.Runtime, evidence.Kind).Scan(&canonical, &digest, &leg, &sequence, &rawAt, &recorded)
	if err != nil {
		t.Fatal("audit exact durable station evidence:", err)
	}
	want, err := json.Marshal(evidence)
	hash := sha256.Sum256(want)
	if err != nil || !bytes.Equal(want, canonical) || !bytes.Equal(hash[:], digest) || hex.EncodeToString(digest) != reply.Digest ||
		leg != evidence.Leg || sequence != evidence.Sequence || !rawAt.Equal(evidence.RawAt) ||
		reply.RecordedAt == nil || !recorded.Equal(*reply.RecordedAt) {
		t.Fatal("durable station audit did not retain the exact native evidence and receipt")
	}
}

func TestCallbackStationServiceHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_STATION_SERVICE_TEST") != "1" {
		t.Skip("requires disposable callback station service qualification")
	}
	ctx, stop := context.WithTimeout(context.Background(), 40*time.Second)
	defer stop()
	t.Setenv(callbackStationServiceEnabledEnv, "false")
	t.Setenv(callbackStationServiceClaimDBEnv, "")
	t.Setenv(callbackStationServiceWitnessDBEnv, "")
	disabled, err := configuredCallbackStationService(ctx, true)
	if err != nil || disabled != nil {
		t.Fatal("disabled Platform station service mounted private authority")
	}
	owner, config := stationServiceFixtureDB(t, ctx)
	const executorRole = "v2_callback_station_service_executor"
	const witnessRole = "v2_callback_station_witness"
	executorDB := stationServiceFixtureLogin(t, ctx, owner, config, executorRole)
	witnessDB := stationServiceFixtureLogin(t, ctx, owner, config, witnessRole)
	if _, err := newCallbackStationService(ctx, witnessDB, executorDB); err == nil {
		t.Fatal("station service startup accepted reversed database logins")
	}
	service, err := newCallbackStationService(ctx, executorDB, witnessDB)
	if err != nil {
		t.Fatal(err)
	}
	pki := newStationServiceFixtureTLS(t)
	executor, witness := pki.client(t, pki.executor), pki.client(t, pki.witness)
	other, switcher := pki.client(t, pki.other), pki.client(t, pki.switcher)
	fallback := voiceRoleHandler(http.NotFoundHandler())
	off := pki.start(t, fallback, false)
	dropped := make(chan stationServiceFixtureReply, 1)
	private := service.privateHandler(fallback)
	live := pki.start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Station-QA-Drop-Reply") != "1" {
			private.ServeHTTP(w, r)
			return
		}
		record := httptest.NewRecorder()
		private.ServeHTTP(record, r)
		var reply stationServiceFixtureReply
		if record.Code == http.StatusOK {
			_ = json.Unmarshal(record.Body.Bytes(), &reply)
		}
		dropped <- reply
		// Close the live TLS connection after the real handler completed its
		// transaction, before the client can receive any response bytes.
		connection, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = connection.Close()
		}
	}), true)
	a, b, alternate := seedStationServiceFixture(t, ctx, owner)
	claim := func(client *http.Client, server *httptest.Server, body callbackStationServiceClaim, want int) stationServiceFixtureReply {
		t.Helper()
		status, raw, err := stationServiceFixturePost(ctx, client, server, callbackStationServiceClaimPath, body, false)
		return requireStationServiceFixtureReply(t, status, raw, err, want)
	}
	evidence := func(client *http.Client, body callbackStationServiceEvidence, want int) stationServiceFixtureReply {
		t.Helper()
		status, raw, err := stationServiceFixturePost(ctx, client, live, callbackStationServiceEvidencePath, body, false)
		return requireStationServiceFixtureReply(t, status, raw, err, want)
	}
	// Gate off: the original Switch certificate still reaches the old mux,
	// while a new station client cannot establish a private TLS session.
	claim(switcher, off, a.claim(), http.StatusNotFound)
	if status, _, err := stationServiceFixturePost(ctx, executor, off, callbackStationServiceClaimPath, a.claim(), false); err == nil || status != 0 {
		t.Fatal("disabled station service accepted its new TLS client")
	}
	for _, f := range []stationServiceAttemptFixture{a, b} {
		grantStationServiceFixture(t, ctx, owner, f, executorRole, "claim", pki.executor)
		grantStationServiceFixture(t, ctx, owner, f, witnessRole, "witness", pki.witness)
	}
	claim(switcher, live, a.claim(), http.StatusForbidden)
	claim(witness, live, a.claim(), http.StatusForbidden)
	claim(other, live, a.claim(), http.StatusForbidden)
	crossover := a.claim()
	crossover.Runtime = alternate
	claim(executor, live, crossover, http.StatusForbidden)
	crossover = a.claim()
	crossover.Attempt = b.attempt
	claim(executor, live, crossover, http.StatusForbidden)
	// Keep a live sibling session for the same Agent while the exact
	// reservation owner is expired. The sibling must convey no authority.
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second'
		WHERE tenant_id=$1 AND token_hash=$2`, a.tenant, a.session)
	claim(executor, live, a.claim(), http.StatusForbidden)
	assertStationServiceFixtureCapacity(t, ctx, owner, a, false)
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()+interval '1 hour'
		WHERE tenant_id=$1 AND token_hash=$2`, a.tenant, a.session)

	// A deferred PostgreSQL exception forces COMMIT to fail after the claim
	// function has already produced a first-use response.
	stationServiceFixtureExec(t, ctx, owner, `CREATE FUNCTION public.station_service_qa_refuse_commit() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'disposable station claim commit failure'; END $$`)
	stationServiceFixtureExec(t, ctx, owner, `CREATE CONSTRAINT TRIGGER station_service_qa_refuse_commit
		AFTER INSERT ON v2_voice.callback_station_claims DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW EXECUTE FUNCTION public.station_service_qa_refuse_commit()`)
	claim(executor, live, a.claim(), http.StatusServiceUnavailable)
	assertStationServiceFixtureCapacity(t, ctx, owner, a, false)
	stationServiceFixtureExec(t, ctx, owner, `DROP TRIGGER station_service_qa_refuse_commit ON v2_voice.callback_station_claims`)
	stationServiceFixtureExec(t, ctx, owner, `DROP FUNCTION public.station_service_qa_refuse_commit()`)

	code, raw, err := stationServiceFixturePost(ctx, executor, live, callbackStationServiceClaimPath, a.claim(), true)
	if err == nil || code != 0 || len(raw) != 0 {
		t.Fatal("dropped live TLS reply exposed a first-use response")
	}
	select {
	case first := <-dropped:
		if first.Outcome != "stored" || first.Deadline == nil || !first.Deadline.Equal(a.deadline) {
			t.Fatal("lost TLS reply did not follow an exact committed first claim")
		}
	case <-ctx.Done():
		t.Fatal("live handler did not reach the committed response")
	}
	assertStationServiceFixtureCapacity(t, ctx, owner, a, true)
	replacement := pki.client(t, pki.executor)
	if replay := claim(replacement, live, a.claim(), http.StatusOK); replay.Outcome != "replayed" || replay.Deadline != nil {
		t.Fatal("replacement executor received fresh station authority after response loss")
	}

	type response struct {
		code int
		raw  []byte
		err  error
	}
	start := make(chan struct{})
	replies := make(chan response, 2)
	for _, client := range []*http.Client{executor, replacement} {
		go func() {
			<-start
			code, raw, err := stationServiceFixturePost(ctx, client, live, callbackStationServiceClaimPath, b.claim(), false)
			replies <- response{code, raw, err}
		}()
	}
	close(start)
	outcomeCounts := make(map[string]int)
	for range 2 {
		got := <-replies
		reply := requireStationServiceFixtureReply(t, got.code, got.raw, got.err, http.StatusOK)
		outcomeCounts[reply.Outcome]++
		switch reply.Outcome {
		case "stored":
			if reply.Deadline == nil || !reply.Deadline.Equal(b.deadline) {
				t.Fatal("concurrent winner did not get the exact original deadline")
			}
		case "replayed":
			if reply.Deadline != nil {
				t.Fatal("concurrent loser received an actionable deadline")
			}
		}
	}
	if outcomeCounts["stored"] != 1 || outcomeCounts["replayed"] != 1 {
		t.Fatalf("concurrent claim outcomes: %v", outcomeCounts)
	}

	leg := stationServiceFixtureUUID(t)
	park := callbackStationServiceEvidence{Tenant: a.tenant, Attempt: a.attempt, Runtime: a.runtime,
		Kind: "station_park", Leg: leg, Sequence: 501, RawAt: stationServiceFixtureClock(t, ctx, owner)}
	terminal := park
	terminal.Kind = "station_terminal"
	terminal.Sequence++
	evidence(executor, park, http.StatusForbidden)
	evidence(witness, terminal, http.StatusForbidden)
	bad := park
	bad.RawAt = a.deadline
	evidence(witness, bad, http.StatusForbidden)
	parkReply := evidence(witness, park, http.StatusOK)
	if parkReply.Outcome != "stored" || parkReply.Digest == "" || parkReply.RecordedAt == nil || parkReply.RecordedAt.Before(park.RawAt) {
		t.Fatal("Park was not recorded under the independent witness grant")
	}
	bad = park
	bad.RawAt = park.RawAt.Add(-time.Microsecond)
	evidence(witness, bad, http.StatusForbidden)
	bad = park
	bad.Attempt = b.attempt
	bad.Sequence += 10
	evidence(witness, bad, http.StatusForbidden)
	bad.Sequence = park.Sequence
	bad.Leg = stationServiceFixtureUUID(t)
	evidence(witness, bad, http.StatusForbidden)
	bad = terminal
	bad.Leg = stationServiceFixtureUUID(t)
	evidence(witness, bad, http.StatusForbidden)
	bad = terminal
	bad.Sequence = park.Sequence
	evidence(witness, bad, http.StatusForbidden)

	identityDB := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE v2_identity")
		return err
	}))
	t.Cleanup(func() { _ = identityDB.Close() })
	if err := identity.New(identityDB).Logout(ctx, a.token); err != nil {
		t.Fatal("logout of the original reservation session failed:", err)
	}
	stationServiceFixtureExec(t, ctx, owner, `SELECT pg_sleep(greatest(0,extract(epoch FROM $1::timestamptz-clock_timestamp()))+0.01)`, a.deadline)
	terminal.RawAt = stationServiceFixtureClock(t, ctx, owner)
	if !terminal.RawAt.After(a.deadline) {
		t.Fatal("historical terminal sample preceded the original cutoff")
	}
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_station_service_grants SET enabled=false
		WHERE tenant_id=$1 AND attempt_id=$2 AND purpose='claim'`, a.tenant, a.attempt)
	claim(replacement, live, a.claim(), http.StatusForbidden)
	terminalReply := evidence(witness, terminal, http.StatusOK)
	newRuntime := stationServiceFixtureUUID(t)
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_station_runtimes SET retired_at=clock_timestamp()
		WHERE tenant_id=$1 AND runtime_id=$2`, a.tenant, a.runtime)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_station_runtimes
		(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
		SELECT tenant_id,$3,binding,queue_id,gen_random_uuid(),switch_core,observation_id FROM v2_voice.callback_station_runtimes
		WHERE tenant_id=$1 AND runtime_id=$2`, a.tenant, a.runtime, newRuntime)
	crossover = a.claim()
	crossover.Runtime = newRuntime
	claim(replacement, live, crossover, http.StatusForbidden)
	bad = terminal
	bad.Runtime = newRuntime
	evidence(witness, bad, http.StatusForbidden)
	terminalReplay := evidence(pki.client(t, pki.witness), terminal, http.StatusOK)
	if terminalReply.Outcome != "stored" || terminalReplay.Outcome != "replayed" || terminalReply.Digest == "" ||
		terminalReply.Digest != terminalReplay.Digest || terminalReply.RecordedAt == nil || terminalReplay.RecordedAt == nil ||
		!terminalReply.RecordedAt.Equal(*terminalReplay.RecordedAt) || terminalReply.RecordedAt.Before(terminal.RawAt) {
		t.Fatal("logged-out historical terminal did not retain its original witness receipt")
	}
	parkReplay := evidence(witness, park, http.StatusOK)
	if parkReplay.Outcome != "replayed" || parkReplay.Digest != parkReply.Digest || parkReplay.RecordedAt == nil ||
		!parkReplay.RecordedAt.Equal(*parkReply.RecordedAt) {
		t.Fatal("historical Park evidence changed after terminal receipt")
	}
	assertStationServiceFixtureEvidence(t, ctx, owner, park, parkReply)
	assertStationServiceFixtureEvidence(t, ctx, owner, terminal, terminalReply)
	var deniedRows int
	if err := owner.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_station_service_evidence
		WHERE tenant_id=$1 AND attempt_id=$2`, b.tenant, b.attempt).Scan(&deniedRows); err != nil || deniedRows != 0 {
		t.Fatal("denied cross-attempt evidence left a durable row")
	}
	assertStationServiceFixtureCapacity(t, ctx, owner, a, true)
	assertStationServiceFixtureCapacity(t, ctx, owner, b, true)
	t.Log("station service mTLS verified one first decision, exact non-actionable replay, immutable historical evidence, and retained capacity")
}
