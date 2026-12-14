//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const physicalEndFixtureMode = "V2_CALLBACK_PHYSICAL_END_QA"
const connectedAgentEndFixtureMode = "V2_CALLBACK_PHYSICAL_CONNECTED_AGENT_END_QA"
const physicalEndDispatchFixtureMode = "V2_CALLBACK_PHYSICAL_END_DISPATCH_QA"
const physicalEndFixtureTLS = "/station-physical-end-tls/input"
const physicalEndFixturePlan = "/station-physical-end-plan/input"

type physicalEndFixture struct {
	mode, nonce string
	role        string
	connected   bool
	dispatch    http.Handler
	audit       *sql.DB
	roots       *x509.CertPool
	leaf        tls.Certificate
	probeLeaf   tls.Certificate
	handler     http.Handler
	mu          sync.Mutex
	plan        voicewire.CallbackPhysicalEndScope
	promotion   voicewire.CallbackPhysicalConnectedEndScope
	claims      int
	dropped     bool
	claimedAt   time.Time
	result      chan error
}

func newPhysicalEndFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	trust browserLinkFixturePKI, pki stationServiceFixtureTLS, mode, nonce string, connected, dispatch bool) *physicalEndFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	if mode != "live" && mode != "loss" {
		t.Fatal("physical End fixture mode must be live or loss")
	}
	f := &physicalEndFixture{mode: mode, nonce: nonce, roots: trust.ca, connected: connected,
		leaf: trust.issue(voicewire.CallbackPhysicalEndWorkerName, x509.ExtKeyUsageClientAuth), result: make(chan error, 1)}
	f.role = deliveryProjectionFixtureRole(config, callbackPhysicalEndWorkerRole)
	worker := deliveryProjectionFixtureLogin(t, ctx, owner, config, f.role)
	if dispatch {
		f.dispatch = callbackPhysicalEndDispatchHandler(worker, f.role, callbackPhysicalEndScope{})
		f.probeLeaf = trust.issue(voicewire.CallbackPhysicalEndWorkerName, x509.ExtKeyUsageClientAuth)
	}
	if connected {
		f.handler = callbackPhysicalConnectedEndClaimHandler(worker, f.role, callbackPhysicalEndScope{})
	} else {
		f.handler = callbackPhysicalEndClaimHandler(worker, f.role, callbackPhysicalEndScope{})
	}
	f.audit = stdlib.OpenDB(*config)
	f.audit.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = f.audit.Close() })
	var login string
	if err := f.audit.QueryRowContext(ctx, "SELECT session_user").Scan(&login); err != nil || login != "station_qa" {
		t.Fatal("physical End fixture needs an independent audit login")
	}
	requireStationPairDir(t, physicalEndFixturePlan, os.ModeSetgid|0o750)
	writeStationPairPKI(t, physicalEndFixtureTLS, pki, f.leaf)
	return f
}

func (f *physicalEndFixture) bind(t *testing.T, ctx context.Context, owner *sql.DB, scope voicewire.CallbackBrowserLinkScope, cutoff time.Time) {
	t.Helper()
	if f == nil {
		return
	}
	fingerprint := sha256.Sum256(f.leaf.Certificate[0])
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_physical_end_pilot_workers
		(tenant_id,attempt_id,runtime_id,leaf_fingerprint,enabled,not_before,not_after,connected_enabled)
		VALUES ($1,$2,$3,$4,true,clock_timestamp(),$5,$6)`, scope.Tenant, scope.Attempt, scope.Runtime, fingerprint[:], cutoff, f.connected)
	if f.dispatch != nil {
		writeStationPairJSON(t, physicalEndFixturePlan, "dispatch.json", voicewire.CallbackPhysicalEndDispatchRequest{
			Tenant: scope.Tenant, Runtime: scope.Runtime,
		}, 0o440)
		fmt.Printf("STATION_BROWSER_PHYSICAL_END_DISPATCH_SCOPE %s %s %s\n", f.nonce, scope.Tenant, scope.Runtime)
	}
}

func (f *physicalEndFixture) traceOwner(t *testing.T, base http.Handler) http.Handler {
	if f == nil {
		return base
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != callbackPhysicalEndPath {
			base.ServeHTTP(w, r)
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		f.mu.Lock()
		defer f.mu.Unlock()
		reply := httptest.NewRecorder()
		base.ServeHTTP(reply, r)
		if reply.Code == http.StatusOK {
			var result callbackPhysicalEndResponse
			var input callbackPhysicalEndRequest
			if !wirejson.Decode(reply.Body.Bytes(), &result) || !wirejson.Decode(raw, &input) ||
				(result.Outcome == "stored" && f.publish(t, r.Context(), input, result) != nil) {
				t.Error("physical End owner response did not match its committed intent")
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		}
		_ = relayStationPairResponse(w, reply)
	})
}

func (f *physicalEndFixture) publish(t *testing.T, ctx context.Context, input callbackPhysicalEndRequest, result callbackPhysicalEndResponse) error {
	var plan voicewire.CallbackPhysicalEndScope
	err := f.audit.QueryRowContext(ctx, `SELECT tenant_id,attempt_id,runtime_id,request_id,bridge_grant_id,switch_core,
		adapter_boot,station_leg,recipient_leg,encode(token_digest,'hex'),bridge_sequence,bridge_commit_at,requested_at,deadline
		FROM v2_voice.callback_physical_end_pilot_intents
		WHERE attempt_id=$1 AND request_id=$2 AND interaction_id=$3 AND pickup_revision=$4`,
		input.AttemptID, input.RequestID, input.InteractionID, input.PickupRevision).Scan(
		&plan.Tenant, &plan.Attempt, &plan.Runtime, &plan.Request, &plan.BridgeGrantID, &plan.SwitchCore,
		&plan.AdapterBoot, &plan.Station, &plan.Recipient, &plan.TokenDigest, &plan.BridgeSequence, &plan.BridgeCommitAt,
		&plan.RequestedAt, &plan.Deadline)
	if err != nil {
		return err
	}
	plan.BridgeCommitAt, plan.RequestedAt, plan.Deadline = plan.BridgeCommitAt.UTC(), plan.RequestedAt.UTC(), plan.Deadline.UTC()
	if f.plan.Valid() || !plan.Valid() || result.RequestedAt == nil || result.Deadline == nil ||
		!result.RequestedAt.Equal(plan.RequestedAt) || !result.Deadline.Equal(plan.Deadline) {
		return errors.New("unexpected physical End owner intent")
	}
	f.plan = plan
	if f.connected {
		if err := f.publishPromotion(t, ctx, plan); err != nil {
			return err
		}
	} else if f.dispatch == nil {
		writeStationPairJSON(t, physicalEndFixturePlan, "request.json", plan, 0o440)
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_END_REQUESTED %s %s %s\n", f.nonce, plan.Attempt, plan.Request)
	return nil
}

func (f *physicalEndFixture) verifyTLS(state tls.ConnectionState, fallback func(tls.ConnectionState) error) error {
	if f != nil {
		leaf := callbackStationVerifiedLeaf(&state, voicewire.CallbackPhysicalEndWorkerName)
		if leaf != nil && bytes.Equal(leaf.Raw, f.leaf.Certificate[0]) {
			return nil
		}
		if f.dispatch != nil && leaf != nil && bytes.Equal(leaf.Raw, f.probeLeaf.Certificate[0]) {
			return nil
		}
	}
	return fallback(state)
}

func (f *physicalEndFixture) publishPromotion(t *testing.T, ctx context.Context, plan voicewire.CallbackPhysicalEndScope) error {
	promotion := voicewire.CallbackPhysicalConnectedEndScope{
		Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime, Request: plan.Request, BridgeGrantID: plan.BridgeGrantID,
		SwitchCore: plan.SwitchCore, AdapterBoot: plan.AdapterBoot, Station: plan.Station, Recipient: plan.Recipient,
		TokenDigest: plan.TokenDigest, BridgeSequence: plan.BridgeSequence, BridgeCommitAt: plan.BridgeCommitAt,
		RequestedAt: plan.RequestedAt, Deadline: plan.Deadline,
	}
	err := f.audit.QueryRowContext(ctx, `SELECT i.connected_lease_id,encode(i.connected_scope_digest,'hex'),i.setup_until,i.connected_until
		FROM v2_voice.callback_physical_end_pilot_intents i
		JOIN v2_voice.callback_physical_connected_leases m USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_connected_broker_confirmations c USING (tenant_id,attempt_id)
		WHERE (i.tenant_id,i.attempt_id,i.request_id)=($1,$2,$3)
		AND (i.connected_lease_id,i.connected_scope_digest,i.setup_until,i.connected_until)=(m.lease_id,m.scope_digest,m.setup_until,m.connected_until)`,
		plan.Tenant, plan.Attempt, plan.Request).Scan(&promotion.ConnectedLeaseID, &promotion.ConnectedScopeDigest, &promotion.SetupUntil, &promotion.ConnectedUntil)
	if err != nil {
		return err
	}
	promotion.SetupUntil, promotion.ConnectedUntil = promotion.SetupUntil.UTC(), promotion.ConnectedUntil.UTC()
	if !promotion.Valid() {
		return errors.New("connected End plan did not match the exact confirmed lease")
	}
	f.promotion = promotion
	if f.dispatch == nil {
		writeStationPairJSON(t, physicalEndFixturePlan, "connected-request.json", promotion, 0o440)
	} else if err := f.verifyDispatch(t, ctx, plan); err != nil {
		return err
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_CONNECTED_AGENT_END_LEASE %s %s %s %s\n", f.nonce, plan.Attempt, plan.Request, promotion.ConnectedLeaseID)
	return nil
}

func (f *physicalEndFixture) verifyDispatch(t *testing.T, ctx context.Context, plan voicewire.CallbackPhysicalEndScope) error {
	client, err := voicewire.NewCallbackStationPrivateClient(f.leaf, f.roots)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	input := voicewire.CallbackPhysicalEndDispatchRequest{Tenant: plan.Tenant, Runtime: plan.Runtime}
	for range 2 {
		result, err := voicewire.RequestCallbackPhysicalEndDispatch(ctx, client, input)
		if err != nil || result.Work == nil || result.Work.ClaimRequest() != plan.ClaimRequest() ||
			result.Work.Phase != voicewire.CallbackPhysicalEndPhaseConnected || !result.Work.Deadline.Equal(plan.Deadline) {
			return fmt.Errorf("read-only End dispatch could not recover the same committed intent: %v", err)
		}
	}
	for _, other := range []voicewire.CallbackPhysicalEndDispatchRequest{
		{Tenant: input.Tenant, Runtime: input.Runtime, After: plan.Attempt},
		{Tenant: stationServiceFixtureUUID(t), Runtime: input.Runtime},
		{Tenant: input.Tenant, Runtime: stationServiceFixtureUUID(t)},
	} {
		result, err := voicewire.RequestCallbackPhysicalEndDispatch(ctx, client, other)
		if err != nil || result.Work != nil {
			return fmt.Errorf("End dispatch crossed its tenant, runtime or cursor boundary: %v", err)
		}
	}
	wrong, err := voicewire.NewCallbackStationPrivateClient(f.probeLeaf, f.roots)
	if err != nil {
		return err
	}
	defer wrong.CloseIdleConnections()
	if result, err := voicewire.RequestCallbackPhysicalEndDispatch(ctx, wrong, input); err != nil || result.Work != nil {
		return fmt.Errorf("End dispatch disclosed work to an unenrolled leaf: %v", err)
	}
	var claimed bool
	err = f.audit.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.callback_physical_end_pilot_claims
		WHERE (tenant_id,attempt_id)=($1,$2))`, plan.Tenant, plan.Attempt).Scan(&claimed)
	if err != nil || claimed {
		return fmt.Errorf("discovering the End intent changed its claim state: %v", err)
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_END_DISPATCH_VERIFIED %s %s %s\n", f.nonce, plan.Attempt, plan.Request)
	return nil
}

func (f *physicalEndFixture) tracePrivate(t *testing.T, ctx context.Context, base http.Handler) http.Handler {
	if f == nil {
		return base
	}
	path := voicewire.CallbackPhysicalEndClaimPath
	if f.connected {
		path = voicewire.CallbackPhysicalConnectedEndClaimPath
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.dispatch != nil && r.URL.Path == voicewire.CallbackPhysicalEndDispatchPath {
			f.dispatch.ServeHTTP(w, r)
			return
		}
		if r.URL.Path != path {
			base.ServeHTTP(w, r)
			return
		}
		f.handleClaim(t, ctx, w, r)
	})
}

func (f *physicalEndFixture) handleClaim(t *testing.T, ctx context.Context, w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reject := func(err error) {
		t.Error(err)
		f.complete(err)
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	leaf := callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackPhysicalEndWorkerName)
	if leaf == nil || !bytes.Equal(leaf.Raw, f.leaf.Certificate[0]) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	request := f.plan.ClaimRequest()
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	canonical, canonicalErr := json.Marshal(request)
	if !f.plan.Valid() || r.Method != http.MethodPost || err != nil || canonicalErr != nil || !bytes.Equal(raw, canonical) ||
		f.claims > 1 || f.claims == 1 && !f.dropped {
		reject(errors.New("physical End private request did not match its single prepared owner intent"))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	reply := httptest.NewRecorder()
	f.handler.ServeHTTP(reply, r)
	var valid, exact bool
	var claim any
	if f.connected {
		var promoted voicewire.CallbackPhysicalConnectedEndClaimResponse
		valid = wirejson.Decode(reply.Body.Bytes(), &promoted)
		scope, stored := promoted.Scope()
		exact = stored && scope == f.promotion
		if f.claims > 0 {
			exact = promoted == (voicewire.CallbackPhysicalConnectedEndClaimResponse{Outcome: "replayed"})
		}
		claim = promoted
	} else {
		var classic voicewire.CallbackPhysicalEndClaimResponse
		valid = wirejson.Decode(reply.Body.Bytes(), &classic)
		scope, stored := classic.Scope()
		exact = stored && scope == f.plan
		if f.claims > 0 {
			exact = classic == (voicewire.CallbackPhysicalEndClaimResponse{Outcome: "replayed"})
		}
		claim = classic
	}
	if reply.Code != http.StatusOK || !valid {
		reject(fmt.Errorf("physical End private claim returned HTTP %d without an exact acknowledgement", reply.Code))
		return
	}
	canonical, err = json.Marshal(claim)
	if err != nil || !bytes.Equal(reply.Body.Bytes(), append(canonical, '\n')) {
		reject(errors.New("physical End private acknowledgement has unexpected bytes"))
		return
	}
	if !exact || f.claims == 0 && !f.plan.Deadline.After(time.Now()) {
		reject(errors.New("physical End claim did not carry exactly the expected live scope or replay outcome"))
		return
	}
	claimedAt, err := f.auditClaim(r.Context())
	if err != nil || f.claims > 0 && !claimedAt.Equal(f.claimedAt) {
		if err == nil {
			err = errors.New("physical End replay changed the first acquisition clock")
		}
		reject(err)
		return
	}
	f.claims++
	if f.claims == 2 {
		fmt.Printf("STATION_BROWSER_PHYSICAL_END_CLAIM_REPLAYED %s %s %s\n", f.nonce, request.Attempt, request.Request)
		_ = relayStationPairResponse(w, reply)
		return
	}
	f.claimedAt = claimedAt
	fmt.Printf("STATION_BROWSER_PHYSICAL_END_CLAIM_COMMITTED %s %s %s\n", f.nonce, request.Attempt, request.Request)
	if f.mode == "loss" {
		connection, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			reject(fmt.Errorf("drop committed physical End response before HTTP bytes: %w", err))
			return
		}
		_ = connection.Close()
		f.dropped = true
		fmt.Printf("STATION_BROWSER_PHYSICAL_END_CLAIM_DROPPED %s %s %s\n", f.nonce, request.Attempt, request.Request)
		go func() { f.complete(f.replayClaim(ctx, request)) }()
		return
	}
	f.complete(relayStationPairResponse(w, reply))
}

func (f *physicalEndFixture) complete(err error) {
	select {
	case f.result <- err:
	default:
	}
}

func (f *physicalEndFixture) auditClaim(ctx context.Context) (time.Time, error) {
	plan := f.plan
	fingerprint := sha256.Sum256(f.leaf.Certificate[0])
	var exact bool
	var claimedAt time.Time
	err := f.audit.QueryRowContext(ctx, `SELECT
	  (i.runtime_id,i.request_id,i.bridge_grant_id,i.switch_core,i.adapter_boot,i.station_leg,i.recipient_leg,encode(i.token_digest,'hex'),
	   i.bridge_sequence,i.bridge_commit_at,i.requested_at,i.deadline)=($3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
	  AND c.role_oid=pg_catalog.to_regrole($15)::oid AND c.leaf_fingerprint=$16 AND c.claimed_at>=i.requested_at AND c.claimed_at<i.deadline
	  AND (p.revision,p.commit_at,p.bridge_sequence)=(i.pickup_revision,i.bridge_commit_at,i.bridge_sequence)
	  AND w.state='callback_active' AND w.revision=i.pickup_revision AND r.state='connected'
	  AND (j.station_leg,j.recipient_leg)=(i.station_leg,i.recipient_leg)
	  AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
	      j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0,
	  c.claimed_at
	  FROM v2_voice.callback_physical_end_pilot_intents AS i
	  JOIN v2_voice.callback_physical_end_pilot_claims AS c ON (c.tenant_id,c.attempt_id,c.request_id)=(i.tenant_id,i.attempt_id,i.request_id)
	  JOIN v2_voice.callback_physical_pickups AS p ON (p.tenant_id,p.attempt_id,p.grant_id,p.interaction_id)=(i.tenant_id,i.attempt_id,i.bridge_grant_id,i.interaction_id)
	  JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id)=(i.tenant_id,i.attempt_id,i.interaction_id,i.agent_id)
	  JOIN v2_routing.interactions AS w ON (w.tenant_id,w.id,w.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.agent_id)
	  JOIN v2_voice.callback_joined_attempts AS j ON (j.tenant_id,j.attempt_id)=(i.tenant_id,i.attempt_id)
	  WHERE (i.tenant_id,i.attempt_id)=($1,$2)`, plan.Tenant, plan.Attempt, plan.Runtime, plan.Request, plan.BridgeGrantID,
		plan.SwitchCore, plan.AdapterBoot, plan.Station, plan.Recipient, plan.TokenDigest, plan.BridgeSequence,
		plan.BridgeCommitAt, plan.RequestedAt, plan.Deadline, f.role, fingerprint[:]).Scan(&exact, &claimedAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("independent physical End audit failed: %w", err)
	}
	if !exact || claimedAt.IsZero() {
		return time.Time{}, errors.New("independent readback did not match one committed End claim and retained pickup")
	}
	return claimedAt, nil
}

func (f *physicalEndFixture) replayClaim(ctx context.Context, request voicewire.CallbackPhysicalEndClaimRequest) error {
	client, err := voicewire.NewCallbackStationPrivateClient(f.leaf, f.roots)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if f.connected {
		reply, err := voicewire.RequestCallbackPhysicalConnectedEndClaim(ctx, client, request)
		if err != nil || reply != (voicewire.CallbackPhysicalConnectedEndClaimResponse{Outcome: "replayed"}) {
			return errors.New("independent mTLS caller did not receive an outcome-only connected End claim replay")
		}
		return nil
	}
	reply, err := voicewire.RequestCallbackPhysicalEndClaim(ctx, client, request)
	if err != nil || reply != (voicewire.CallbackPhysicalEndClaimResponse{Outcome: "replayed"}) {
		return errors.New("independent mTLS caller did not receive an outcome-only End claim replay")
	}
	return nil
}

func (f *physicalEndFixture) await(t *testing.T, ctx context.Context) {
	t.Helper()
	if f == nil {
		return
	}
	select {
	case err := <-f.result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("missing physical End claim qualification result")
	}
}
