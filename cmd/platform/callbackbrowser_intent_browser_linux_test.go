//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	browserIntentStartPath = "/api/agent/voice/callback/browser/start"
	browserIntentPhaseFile = "/voice-runtime/callback-browser-intent-fixture/state.json"
)

type browserIntentFixtureState struct {
	Tenant  string
	Binding string
	Cert    []byte
	Key     []byte
}

type browserIntentFixtureStart struct {
	AttemptID     string `json:"attemptId"`
	InteractionID string `json:"interactionId"`
	Revision      int64  `json:"revision"`
	RequestID     string `json:"requestId"`
	SDP           string `json:"sdp"`
}

type browserIntentFixturePending struct {
	AttemptID     string    `json:"attemptId"`
	InteractionID string    `json:"interactionId"`
	Revision      int64     `json:"revision"`
	RequestID     string    `json:"requestId"`
	Deadline      time.Time `json:"deadline"`
	State         string    `json:"state"`
}

func seedBrowserIntentDatabase(t *testing.T, ctx context.Context, db *sql.DB) browserIntentFixtureState {
	t.Helper()
	const password = "Local HTTP callback QA 3473"
	salt := []byte("browser-intent-http-qa")
	hash, err := pbkdf2.Key(sha256.New, password, salt, 600000, 32)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var state browserIntentFixtureState
	if err := tx.QueryRowContext(ctx, `SELECT set_config('qa.intent_tenant',gen_random_uuid()::text,true),
		set_config('qa.intent_binding',gen_random_uuid()::text,true)`).Scan(&state.Tenant, &state.Binding); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `SELECT set_config('qa.intent_hash',encode($1::bytea,'hex'),true),
		set_config('qa.intent_salt',encode($2::bytea,'hex'),true)`, hash, salt); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(ctx, `DO $qa$
	DECLARE tenant uuid:=current_setting('qa.intent_tenant')::uuid;
		binding uuid:=current_setting('qa.intent_binding')::uuid;
		agent uuid:=gen_random_uuid(); q uuid:=gen_random_uuid(); wf uuid:=gen_random_uuid();
		obs uuid:=gen_random_uuid(); native_call uuid:=gen_random_uuid(); src uuid:=gen_random_uuid(); task uuid:=gen_random_uuid();
		request uuid:=gen_random_uuid(); entered timestamptz:=clock_timestamp(); due timestamptz:=entered+interval '5 minutes';
		snapshot bytea:=convert_to('{"channel":"voice"}','UTF8'); digest text:=repeat('a',64);
	BEGIN
		IF EXISTS (SELECT FROM v2_voice.bindings WHERE enabled) THEN RAISE EXCEPTION 'expected an inactive browser-intent database'; END IF;
		INSERT INTO v2_identity.tenants (id,slug,name,provision_digest) VALUES (tenant,'hqa-'||tenant,'Callback Browser Intent QA',decode('00','hex'));
		INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash)
		VALUES (tenant,agent,'agent@example.invalid','Callback Browser Intent QA','agent',decode(current_setting('qa.intent_salt'),'hex'),decode(current_setting('qa.intent_hash'),'hex'));
		INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES (tenant,q,'Callback Browser Intent QA');
		INSERT INTO v2_routing.queue_members (tenant_id,queue_id,agent_id) VALUES (tenant,q,agent);
		INSERT INTO v2_routing.agent_state (tenant_id,agent_id,available) VALUES (tenant,agent,true);
		INSERT INTO v2_voice.bindings (tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations)
		VALUES (tenant,q,binding,true,true,true,true,true);
		INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active)
		VALUES (tenant,wf,'Callback Browser Intent QA','voice','standard',1,1);
		INSERT INTO v2_workflow.revisions (tenant_id,workflow_id,number,digest,snapshot,author_id) VALUES (tenant,wf,1,digest,snapshot,agent);
		INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id) VALUES (tenant,wf,1,0,agent);
		INSERT INTO v2_voice.workflow_bindings (tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
		VALUES (tenant,binding,q,wf,1,digest,snapshot,true,true);
		INSERT INTO v2_voice.observations (tenant_id,binding,queue_id,id,opened_at) VALUES (tenant,binding,q,obs,clock_timestamp());
		INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
		VALUES (tenant,binding,q,native_call,obs,'parked',due,gen_random_uuid(),gen_random_uuid());
		INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,voice_deadline,enqueued_at)
		VALUES (tenant,q,src,'voice:'||native_call,'Local voice call','callback_converted',due,entered);
		INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id,enqueued_at)
		VALUES (tenant,q,task,'callback:'||request,'Local queue callback','callback_waiting','callback',src,entered);
		UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup',
			switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup' WHERE tenant_id=tenant AND id=native_call;
		INSERT INTO v2_voice.callback_requests (tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at)
		VALUES (tenant,request,native_call,binding,q,src,task,'local_fixture',clock_timestamp()-interval '1 second',clock_timestamp());
	END $qa$`); err != nil {
		t.Fatal("seed browser intent scratch fixture:", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return state
}

func seedBrowserIntentFixture(t *testing.T, ctx context.Context, db *sql.DB) browserIntentFixtureState {
	t.Helper()
	state := seedBrowserIntentDatabase(t, ctx, db)
	cert := callbackBrowserLocalhostCertificate(t)
	state.Cert = cert.Certificate[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal("marshal browser TLS restart fixture")
	}
	state.Key = key
	if err := os.Mkdir(filepath.Dir(browserIntentPhaseFile), 0o700); err != nil {
		t.Fatal("initialize private browser restart state:", err)
	}
	body, err := json.Marshal(state)
	if err != nil {
		t.Fatal("marshal browser restart state")
	}
	if err := os.WriteFile(browserIntentPhaseFile, body, 0o600); err != nil {
		t.Fatal("save browser restart state:", err)
	}
	return state
}

func readBrowserIntentFixture(t *testing.T) browserIntentFixtureState {
	t.Helper()
	var state browserIntentFixtureState
	info, err := os.Lstat(browserIntentPhaseFile)
	if err != nil || info.Mode() != 0o600 || info.Size() > 4096 {
		t.Fatal("browser restart state has an unexpected identity")
	}
	body, err := os.ReadFile(browserIntentPhaseFile)
	if err != nil || json.Unmarshal(body, &state) != nil || !voicewire.IsUUID(state.Tenant) || !voicewire.IsUUID(state.Binding) {
		t.Fatal("read exact original browser restart state")
	}
	return state
}

func auditBrowserIntentFixture(ctx context.Context, db *sql.DB, state browserIntentFixtureState,
	request browserIntentFixtureStart, receipt browserIntentFixturePending, cookie string) error {
	hash := sha256.Sum256([]byte(request.SDP))
	session := sha256.Sum256([]byte(cookie))
	var exact, noNative bool
	err := db.QueryRowContext(ctx, `SELECT i.request_id=$3 AND i.interaction_id=$4 AND i.revision=$5
		AND i.offer_digest=$6 AND i.session_hash=$7 AND i.deadline=$8 AND i.binding=$9
		AND i.interaction_id=r.interaction_id AND i.binding=r.binding AND i.queue_id=r.queue_id
		AND i.agent_id=r.agent_id AND i.session_hash=r.session_hash AND i.deadline=r.deadline
		AND i.revision=r.offer_revision+1 AND i.issued_at<i.deadline
		AND (SELECT count(*) FROM v2_voice.callback_browser_intents one
			WHERE one.tenant_id=i.tenant_id AND one.attempt_id=i.attempt_id)=1,
		NOT EXISTS (SELECT FROM v2_voice.callback_station_claims c WHERE c.tenant_id=i.tenant_id)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts j WHERE j.tenant_id=i.tenant_id)
		AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes n WHERE n.tenant_id=i.tenant_id)
		AND NOT EXISTS (SELECT FROM v2_routing.outbox o WHERE o.tenant_id=i.tenant_id AND o.interaction_id=i.interaction_id
			AND o.event_kind IN ('interaction.callback_bridged','interaction.callback_wrap_up','interaction.callback_completed'))
		FROM v2_voice.callback_browser_intents i JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		WHERE i.tenant_id=$1 AND i.attempt_id=$2`, state.Tenant, request.AttemptID, request.RequestID, request.InteractionID,
		request.Revision, hash[:], session[:], receipt.Deadline, state.Binding).Scan(&exact, &noNative)
	if err != nil || !exact || !noNative {
		return fmt.Errorf("pending browser offer was not persisted exactly as hash-only intent without native effects: %v", err)
	}
	return nil
}

func TestCallbackBrowserIntentChromePostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_BROWSER_INTENT_TEST") != "1" {
		t.Skip("requires the isolated signed-in callback browser intent fixture")
	}
	mode, stopFile := os.Getenv("V2_CALLBACK_BROWSER_INTENT_MODE"), os.Getenv("V2_CALLBACK_BROWSER_STOP_FILE")
	if (mode != "first" && mode != "replacement") || !filepath.IsAbs(stopFile) {
		t.Fatal("the callback browser intent fixture requires a phase and absolute stop marker")
	}
	if _, err := os.Lstat(stopFile); !os.IsNotExist(err) {
		t.Fatal("callback browser intent stop marker must be initially absent")
	}
	ctx, stop := context.WithTimeout(context.Background(), 115*time.Second)
	defer stop()
	owner, config := stationServiceFixtureDB(t, ctx)
	var state browserIntentFixtureState
	if mode == "first" {
		state = seedBrowserIntentFixture(t, ctx, owner)
	} else {
		state = readBrowserIntentFixture(t)
		t.Cleanup(func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if _, err := owner.ExecContext(cleanup, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
				WHERE tenant_id=$1 AND generation=$2 AND enabled`, state.Tenant, state.Binding); err != nil {
				t.Error("disable recovered callback browser fixture binding:", err)
			}
		})
	}
	openRole := func(role string) *sql.DB {
		db := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "SET ROLE "+role)
			return err
		}))
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	work := openRole("v2_routing")
	const host = "localhost:29343"
	app := &application{host: host, origin: "https://" + host, hashSlots: make(chan struct{}, 1),
		identity: identity.New(openRole("v2_identity")), router: routing.New(work), voice: voice.New(work), callbackBrowserPendingEnabled: true}
	key, err := x509.ParsePKCS8PrivateKey(state.Key)
	if err != nil {
		t.Fatal("load unchanged browser TLS key")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:29343")
	if err != nil {
		t.Fatal("bind callback browser intent fixture:", err)
	}
	var dropped atomic.Bool
	var audited atomic.Int64
	base := app.routes()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != browserIntentStartPath {
			base.ServeHTTP(w, r)
			return
		}
		// Execute the public handler first, including its normal cookie,
		// Origin checks and routing transaction. Only the reply may be lost.
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<10))
		if err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		reply := httptest.NewRecorder()
		base.ServeHTTP(reply, r)
		if reply.Code == http.StatusOK {
			var request browserIntentFixtureStart
			var pending browserIntentFixturePending
			if !wirejson.Decode(body, &request) || !wirejson.Decode(reply.Body.Bytes(), &pending) ||
				pending.AttemptID != request.AttemptID || pending.InteractionID != request.InteractionID ||
				pending.RequestID != request.RequestID || pending.Revision != request.Revision || pending.State != "pending" {
				t.Error("normal callback browser handler produced an unexpected pending response")
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if err := auditBrowserIntentFixture(r.Context(), owner, state, request, pending, tokenFrom(r)); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			audited.Add(1)
			fmt.Printf("CALLBACK_BROWSER_INTENT_DB_AUDIT %s\n", pending.AttemptID)
			if mode == "first" && dropped.CompareAndSwap(false, true) {
				conn, buffer, err := http.NewResponseController(w).Hijack()
				if err == nil {
					// Chromium may silently repeat an empty transport failure.
					// Send framing and a single punctuation byte before closing.
					// The body is incomplete and carries none of the receipt.
					_, err = fmt.Fprintf(buffer, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nCache-Control: no-store\r\nContent-Length: %d\r\nConnection: close\r\n\r\n{", reply.Body.Len())
					if err == nil {
						err = buffer.Flush()
					}
					if closeErr := conn.Close(); err == nil {
						err = closeErr
					}
				}
				if err != nil {
					t.Error("drop committed callback browser intent response:", err)
					return
				}
				fmt.Printf("CALLBACK_BROWSER_INTENT_FIRST_DROPPED %s\n", pending.AttemptID)
				return
			}
		}
		_ = relayStationPairResponse(w, reply)
	})
	server := &httptest.Server{Listener: listener, Config: &http.Server{
		Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second,
	}, TLS: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{state.Cert}, PrivateKey: key}}}}
	server.StartTLS()
	defer server.Close()
	fmt.Printf("CALLBACK_BROWSER_READY url=%s tenant=hqa-%s email=agent@example.invalid\n", app.origin, state.Tenant)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		if _, err := os.Lstat(stopFile); err == nil {
			if audited.Load() == 0 || mode == "first" && !dropped.Load() {
				t.Fatal("callback browser intent fixture stopped without independently audited commits")
			}
			var clean bool
			if err := owner.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT FROM v2_voice.callback_station_claims WHERE tenant_id=$1)
				AND NOT EXISTS (SELECT FROM v2_voice.callback_joined_attempts WHERE tenant_id=$1)
				AND NOT EXISTS (SELECT FROM information_schema.columns WHERE table_schema='v2_voice'
					AND table_name='callback_browser_intents' AND column_name IN ('offer','sdp','offer_sdp','description'))`, state.Tenant).Scan(&clean); err != nil || !clean {
				t.Fatal("callback browser intent fixture contained native authority or raw offer storage:", err)
			}
			return
		} else if !os.IsNotExist(err) {
			t.Fatal("read browser intent stop marker:", err)
		}
		select {
		case <-ctx.Done():
			t.Fatal("callback browser intent fixture did not reach its stop marker")
		case <-ticker.C:
		}
	}
}
