//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

func TestCallbackPlatformFaultPrivateHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_PLATFORM_RETRY_HTTP_QA") != "1" {
		t.Skip("requires the disposable Platform fault PostgreSQL fixture")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	owner, config := stationServiceFixtureDB(t, ctx)
	if os.Getenv("V2_CALLBACK_PLATFORM_FAULT_REPORT_PASSWORD") == os.Getenv("V2_CALLBACK_PLATFORM_FAULT_APPLY_PASSWORD") {
		t.Fatal("Platform fault reporting and applying require different login credentials")
	}
	reportDB := openPlatformFaultHTTPLogin(t, ctx, config, callbackPlatformFaultReportRole, "V2_CALLBACK_PLATFORM_FAULT_REPORT_PASSWORD")
	applyDB := openPlatformFaultHTTPLogin(t, ctx, config, callbackPlatformFaultApplyRole, "V2_CALLBACK_PLATFORM_FAULT_APPLY_PASSWORD")
	other, fixture, _ := seedStationServiceFixture(t, ctx, owner)
	var rank time.Time
	var queue, source string
	if err := owner.QueryRowContext(ctx, `SELECT enqueued_at,queue_id,callback_source_id FROM v2_routing.interactions
		WHERE (tenant_id,id)=($1,$2)`, fixture.tenant, fixture.task).Scan(&rank, &queue, &source); err != nil {
		t.Fatal(err)
	}
	pki := newBrowserLinkFixturePKI(t)
	reportLeaf := pki.issue(voicewire.CallbackPlatformFaultReportName, x509.ExtKeyUsageClientAuth)
	applyLeaf := pki.issue(voicewire.CallbackPlatformFaultApplyName, x509.ExtKeyUsageClientAuth)
	wrongReportLeaf := pki.issue(voicewire.CallbackPlatformFaultReportName, x509.ExtKeyUsageClientAuth)
	reportFingerprint, applyFingerprint := sha256.Sum256(reportLeaf.Certificate[0]), sha256.Sum256(applyLeaf.Certificate[0])
	request := stationServiceFixtureUUID(t)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_platform_retry_pilot_policy
		(tenant_id,interaction_id,retry_minutes,max_platform_faults) VALUES($1,$2,5,3)`, fixture.tenant, fixture.task)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_platform_retry_pilot_preparations
		(tenant_id,attempt_id,interaction_id,reserved_revision,request_id,stage,report_leaf_fingerprint,apply_leaf_fingerprint,enabled,not_before,not_after)
		VALUES($1,$2,$3,2,$4,'trunk_lookup_failed',$5,$6,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute')`,
		fixture.tenant, fixture.attempt, fixture.task, request, reportFingerprint[:], applyFingerprint[:])

	// Resolve only a local disposable trunk descriptor. An exact ENOENT occurs
	// before the reporter builds an input or any switch origination is possible.
	trunk, err := os.Open(filepath.Join(t.TempDir(), "unprovisioned-local-trunk.json"))
	if trunk != nil {
		_ = trunk.Close()
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fixture trunk lookup did not fail locally before forwarding: %v", err)
	}
	input := voicewire.CallbackPlatformFaultReport{Tenant: fixture.tenant, Attempt: fixture.attempt,
		Interaction: fixture.task, Revision: 2, Request: request, Stage: "trunk_lookup_failed"}
	if err := owner.QueryRowContext(ctx, `SELECT clock_timestamp()`).Scan(&input.ObservedAt); err != nil {
		t.Fatal(err)
	}
	input.ObservedAt = input.ObservedAt.UTC()
	body, err := json.Marshal(input)
	if err != nil || !input.Valid() {
		t.Fatalf("local fault failed canonical validation: %v", err)
	}
	digest := sha256.Sum256(body)
	apply := voicewire.CallbackPlatformFaultApply{Tenant: fixture.tenant, Attempt: fixture.attempt, Digest: hex.EncodeToString(digest[:])}

	type lostReply struct {
		outcome voicewire.CallbackPlatformFaultOutcome
		err     error
	}
	lost := make(chan lostReply, 1)
	handler := newCallbackPlatformFaultHandler(reportDB, applyDB)
	spy := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != voicewire.CallbackPlatformFaultApplyPath || r.Header.Get("X-Callback-Link-QA-Lose-Reply") != "1" {
			handler.ServeHTTP(w, r)
			return
		}
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, r)
		var outcome voicewire.CallbackPlatformFaultOutcome
		err := json.Unmarshal(recorder.Body.Bytes(), &outcome)
		if err == nil && (recorder.Code != http.StatusOK || outcome.Outcome != "stored" || !outcome.Valid()) {
			err = fmt.Errorf("first fault apply returned HTTP %d or invalid outcome", recorder.Code)
		}
		if err == nil {
			// A separate administrator pool must see the complete committed write
			// while the first real network response is still unsent.
			err = readCommittedPlatformFaultHTTP(r.Context(), owner, fixture, queue, source, rank, digest, outcome)
		}
		if err != nil {
			lost <- lostReply{err: err}
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		connection, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			err = connection.Close()
		}
		lost <- lostReply{outcome: outcome, err: err}
	})
	server := httptest.NewUnstartedServer(spy)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pki.ca,
		Certificates: []tls.Certificate{pki.issue(voicewire.ServerName, x509.ExtKeyUsageServerAuth)},
		VerifyConnection: func(state tls.ConnectionState) error {
			if callbackStationVerifiedLeaf(&state, voicewire.CallbackPlatformFaultReportName) != nil ||
				callbackStationVerifiedLeaf(&state, voicewire.CallbackPlatformFaultApplyName) != nil {
				return nil
			}
			return errors.New("unauthorized Platform fault fixture TLS purpose")
		},
	}
	server.StartTLS()
	t.Cleanup(server.Close)
	reporter, applier, unregistered := pki.client(t, reportLeaf), pki.client(t, applyLeaf), pki.client(t, wrongReportLeaf)
	post := func(client *http.Client, path string, input any, drop bool) (browserLinkFixtureResponse, error) {
		return browserLinkFixturePost(ctx, client, server, voicewire.ServerName, path, nil, input, drop)
	}
	expect := func(client *http.Client, path string, input any, code int) browserLinkFixtureResponse {
		t.Helper()
		reply, err := post(client, path, input, false)
		if err != nil || reply.code != code || (code == http.StatusForbidden && len(reply.body) != 0) {
			t.Fatalf("Platform fault HTTP reply should be %d, got %d, body length %d, err %v", code, reply.code, len(reply.body), err)
		}
		return reply
	}
	expect(applier, voicewire.CallbackPlatformFaultApplyPath, apply, http.StatusForbidden)
	expect(applier, voicewire.CallbackPlatformFaultReportPath, input, http.StatusForbidden)
	expect(reporter, voicewire.CallbackPlatformFaultApplyPath, apply, http.StatusForbidden)
	expect(unregistered, voicewire.CallbackPlatformFaultReportPath, input, http.StatusForbidden)
	expect(reporter, voicewire.CallbackPlatformFaultReportPath+"/unknown", input, http.StatusNotFound)
	wrong := input
	wrong.Attempt, wrong.Interaction = other.attempt, other.task
	expect(reporter, voicewire.CallbackPlatformFaultReportPath, wrong, http.StatusForbidden)
	first := expect(reporter, voicewire.CallbackPlatformFaultReportPath, json.RawMessage(body), http.StatusOK)
	var receipt voicewire.CallbackPlatformFaultReceipt
	if err := json.Unmarshal(first.body, &receipt); err != nil || receipt.Outcome != "stored" || receipt.Digest != apply.Digest ||
		receipt.RecordedAt == nil || receipt.RecordedAt.Before(input.ObservedAt) {
		t.Fatalf("invalid original scoped fault acknowledgment: %v", err)
	}
	assertPlatformFaultHTTPHeld(t, ctx, owner, fixture, queue, rank)

	if reply, err := post(applier, voicewire.CallbackPlatformFaultApplyPath, apply, true); reply.code != 0 || len(reply.body) != 0 ||
		(!errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF)) {
		t.Fatalf("first committed apply did not lose the actual TLS response before any bytes: status %d, body length %d, err %v",
			reply.code, len(reply.body), err)
	}
	var committed lostReply
	select {
	case committed = <-lost:
		if committed.err != nil {
			t.Fatal(committed.err)
		}
	case <-ctx.Done():
		t.Fatal("no independent committed apply readback before TLS close")
	}
	if committed.outcome.FaultCount != 1 || committed.outcome.State != "callback_deferred" || committed.outcome.Revision != input.Revision+1 ||
		committed.outcome.DueAt.Sub(*committed.outcome.OccurredAt) != 5*time.Minute {
		t.Fatal("stored result did not schedule the exact original task and policy")
	}
	replay := expect(applier, voicewire.CallbackPlatformFaultApplyPath, apply, http.StatusOK)
	committed.outcome.Outcome = "replayed"
	canonical, err := json.Marshal(committed.outcome)
	if err != nil || !bytes.Equal(replay.body, append(canonical, '\n')) {
		t.Fatal("exact replay changed the original attempt result after loss")
	}
	if err := readCommittedPlatformFaultHTTP(ctx, owner, fixture, queue, source, rank, digest, committed.outcome); err != nil {
		t.Fatal(err)
	}
	t.Log("CALLBACK_PLATFORM_FAULT_HTTP applied_preclaim_loss_replayed_once_original_rank")
}

func openPlatformFaultHTTPLogin(t *testing.T, ctx context.Context, config *pgx.ConnConfig, role, passwordEnv string) *sql.DB {
	t.Helper()
	login := config.Copy()
	login.User, login.Password = role, os.Getenv(passwordEnv)
	delete(login.RuntimeParams, "role")
	if login.Password == "" || login.Password == config.Password {
		t.Fatal("missing isolated Platform fault login credentials")
	}
	db := stdlib.OpenDB(*login)
	t.Cleanup(func() { _ = db.Close() })
	var exact bool
	if err := db.QueryRowContext(ctx, `SELECT session_user::text=$1 AND current_user::text=$1`, role).Scan(&exact); err != nil || !exact {
		t.Fatalf("could not authenticate the exact Platform fault login %s", role)
	}
	return db
}

func assertPlatformFaultHTTPHeld(t *testing.T, ctx context.Context, owner *sql.DB, f stationServiceAttemptFixture, queue string, rank time.Time) {
	t.Helper()
	var exact bool
	err := owner.QueryRowContext(ctx, `SELECT r.state='reserved' AND i.state='callback_reserved' AND i.revision=2
		AND i.assigned_agent_id=r.agent_id AND i.queue_id=r.queue_id AND i.queue_id=$3 AND i.enqueued_at=$4
		AND EXISTS(SELECT FROM v2_voice.callback_platform_fault_pilot_reports w WHERE (w.tenant_id,w.attempt_id)=(r.tenant_id,r.attempt_id))
		AND NOT EXISTS(SELECT FROM v2_voice.callback_platform_retry_pilot_episodes h WHERE (h.tenant_id,h.attempt_id)=(r.tenant_id,r.attempt_id))
		AND NOT EXISTS(SELECT FROM v2_voice.callback_deferral_pilot_outstanding d WHERE (d.tenant_id,d.attempt_id)=(r.tenant_id,r.attempt_id))
		AND NOT EXISTS(SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id))
		AND NOT EXISTS(SELECT FROM v2_voice.callback_station_service_intents n WHERE (n.tenant_id,n.attempt_id)=(r.tenant_id,r.attempt_id) AND n.claimed_at IS NOT NULL)
		FROM v2_voice.callback_reservations r JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
		WHERE (r.tenant_id,r.attempt_id)=($1,$2)`, f.tenant, f.attempt, queue, rank).Scan(&exact)
	if err != nil || !exact {
		t.Fatalf("stored report did not keep the exact original pre-claim capacity held: %v", err)
	}
}

func readCommittedPlatformFaultHTTP(ctx context.Context, owner *sql.DB, f stationServiceAttemptFixture, queue, source string,
	rank time.Time, digest [32]byte, result voicewire.CallbackPlatformFaultOutcome) error {
	var exact bool
	err := owner.QueryRowContext(ctx, `SELECT i.state='callback_deferred' AND i.assigned_agent_id IS NULL AND i.revision=$6
		AND i.enqueued_at=$5 AND i.callback_source_id=$4 AND i.queue_id=$3 AND r.state='platform_fault' AND r.queue_id=$3
		AND a.available AND a.idle_since=$8
		AND h.original_enqueued_at=$5 AND h.queue_id=$3 AND h.source_task=$4 AND h.platform_fault_count=1
		AND h.with_report_digest=$7 AND h.applied_at=$8 AND h.due_at=$9
		AND d.queue_id=$3 AND d.original_enqueued_at=$5 AND d.source_task=$4 AND d.due_at=$9 AND d.revision=$6 AND ds.source_kind='platform_fault'
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.revision)=(i.tenant_id,i.id,i.revision)
		 AND o.event_kind='interaction.callback_platform_fault_deferred' AND o.occurred_at=$8 AND o.agent_id=r.agent_id)=1
		AND (SELECT count(*) FROM v2_voice.callback_platform_retry_pilot_episodes x WHERE (x.tenant_id,x.interaction_id)=(i.tenant_id,i.id))=1
		AND NOT EXISTS(SELECT FROM v2_voice.callback_no_answer_apply_pilot_consumptions x WHERE (x.tenant_id,x.interaction_id)=(i.tenant_id,i.id))
		AND NOT EXISTS(SELECT FROM v2_voice.callback_station_claims c WHERE (c.tenant_id,c.attempt_id)=(r.tenant_id,r.attempt_id))
		AND NOT EXISTS(SELECT FROM v2_voice.callback_station_service_intents n WHERE (n.tenant_id,n.attempt_id)=(r.tenant_id,r.attempt_id) AND n.claimed_at IS NOT NULL)
		FROM v2_voice.callback_platform_retry_pilot_episodes h JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(h.tenant_id,h.interaction_id)
		JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
		JOIN v2_voice.callback_deferral_pilot_outstanding d ON (d.tenant_id,d.attempt_id)=(h.tenant_id,h.attempt_id)
		JOIN v2_voice.callback_deferral_pilot_sources ds ON (ds.tenant_id,ds.attempt_id)=(d.tenant_id,d.attempt_id)
		WHERE (h.tenant_id,h.attempt_id)=($1,$2)`, f.tenant, f.attempt, queue, source, rank, result.Revision,
		digest[:], result.OccurredAt, result.DueAt).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("independent committed Platform fault count, capacity, rank, and due did not agree: exact %t, err %v", exact, err)
	}
	return nil
}
