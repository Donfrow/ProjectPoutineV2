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
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalDeliveryTransportFixture = "V2_CALLBACK_PHYSICAL_DELIVERY_TRANSPORT_QA"
	physicalBridgeGrantFixtureMode   = "V2_CALLBACK_PHYSICAL_BRIDGE_QA"
	physicalBridgeGrantPlanDir       = "/station-physical-bridge-plan/input"
	physicalBridgeGrantTLSDir        = "/station-physical-bridge-tls/input"
	physicalBridgeGrantAuditDir      = "/station-physical-bridge-audit/input"
)

type physicalBridgeGrantAuditRecord struct {
	Attempt      string    `json:"attempt"`
	Station      string    `json:"station"`
	Recipient    string    `json:"recipient"`
	GrantID      string    `json:"grantId"`
	ExecuteUntil time.Time `json:"executeUntil"`
}

type physicalBridgeGrantFixtureEvent struct {
	raw     []byte
	request voicewire.CallbackPhysicalBridgeGrantRequest
	grant   voicewire.CallbackPhysicalBridgeGrantResponse
	dropped bool
}

type physicalBridgeGrantFixture struct {
	mode, nonce  string
	role         string
	leaf         tls.Certificate
	roots        *x509.CertPool
	audit        *sql.DB
	db           *sql.DB
	handler      http.Handler
	transport    *callbackPhysicalDeliveryTransport
	mu           sync.Mutex
	scope        stationrelay.PhysicalBridgeScope
	v4           voicewire.CallbackPhysicalTransferResponse
	proof        voicewire.CallbackPhysicalParkProofEnvelope
	first        *physicalBridgeGrantFixtureEvent
	events       chan physicalBridgeGrantFixtureEvent
	replay       chan error
	requests     int
	pickup       *physicalPickupFixture
	setupPending bool
}

func newPhysicalBridgeGrantFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	trust browserLinkFixturePKI, mode, nonce string) *physicalBridgeGrantFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	role := deliveryProjectionFixtureRole(config, callbackPhysicalBridgeGrantRole)
	db := deliveryProjectionFixtureLogin(t, ctx, owner, config, role)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	audit := stdlib.OpenDB(*config)
	audit.SetMaxOpenConns(1)
	audit.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = audit.Close() })
	var auditLogin string
	if err := audit.QueryRowContext(ctx, "SELECT session_user").Scan(&auditLogin); err != nil || auditLogin != "station_qa" {
		t.Fatal("physical bridge grant readback requires an independent disposable audit login")
	}
	return &physicalBridgeGrantFixture{mode: mode, nonce: nonce, role: role, audit: audit, db: db, handler: callbackPhysicalBridgeGrantHandler(db, role),
		leaf: trust.issue(voicewire.CallbackPhysicalBridgeGrantName, x509.ExtKeyUsageClientAuth), roots: trust.ca,
		events: make(chan physicalBridgeGrantFixtureEvent, 2), replay: make(chan error, 1)}
}

func configurePhysicalDeliveryFixture(t *testing.T, ctx context.Context, trust browserLinkFixturePKI,
	bridge *physicalBridgeGrantFixture, pickup *physicalPickupFixture, tenant, runtime string) {
	t.Helper()
	optIn := os.Getenv(physicalDeliveryTransportFixture)
	if optIn == "" {
		return
	}
	scope := callbackPhysicalEndScope{tenant: tenant, runtime: runtime}
	if optIn != "1" || !deliveryProjectionFixtureRequested() || bridge == nil || pickup == nil ||
		bridge.mode != "live" || pickup.mode != "live" || !validCallbackPhysicalEndScope(scope) {
		t.Fatal("dedicated Bridge and Pickup require exactly the installed-shaped live joined fixture")
	}
	dedicated := newBrowserLinkFixturePKI(t)
	transport := &callbackPhysicalDeliveryTransport{clientCA: dedicated.issuer, scope: scope}
	transport.dbs[0] = bridge.db
	copy(transport.dbs[1:], pickup.dbs[:])
	seen := make(map[[sha256.Size]byte]bool, len(transport.pins))
	for index, lane := range callbackPhysicalDeliveryLanes {
		cert := dedicated.issue(lane.purpose, x509.ExtKeyUsageClientAuth)
		pin := sha256.Sum256(cert.Certificate[0])
		if seen[pin] || !callbackPhysicalDeliveryRoleReady(ctx, transport.dbs[index], lane.role) {
			t.Fatalf("verify the dedicated SCRAM login, release and distinct pin for %s", lane.actor)
		}
		seen[pin] = true
		transport.pins[index] = pin
		if index == 0 {
			bridge.leaf = cert
		} else {
			pickup.lanes[index-1].leaf = cert
		}
	}
	legacy := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: trust.issuer.Raw})
	if err := transport.addClientCA(trust.ca, legacy); err != nil {
		t.Fatal("add the distinct Bridge and Pickup client trust root:", err)
	}
	bridge.transport = transport
	pickup.transport = transport
	bridge.handler = transport.privateHandler(http.NotFoundHandler())
	pickup.handler = bridge.handler
	pickup.transportQA = newPhysicalPickupTransportQA(t, ctx, trust, dedicated, pickup, transport)
}

func (f *physicalBridgeGrantFixture) prepare(t *testing.T, pki stationServiceFixtureTLS, proof voicewire.CallbackPhysicalParkProofScope, setupPending bool) {
	t.Helper()
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scope = stationrelay.PhysicalBridgeScope{Proof: proof, Request: stationServiceFixtureUUID(t)}
	f.setupPending = setupPending
	if !f.scope.Valid() {
		t.Fatal("physical bridge grant preparation has an invalid scope")
	}
	writeStationPairPKI(t, physicalBridgeGrantTLSDir, pki, f.leaf)
	requireStationPairDir(t, physicalBridgeGrantPlanDir, os.ModeSetgid|0o750)
	requireStationPairDir(t, physicalBridgeGrantAuditDir, os.ModeSetgid|0o750)
	if !setupPending {
		writeStationPairJSON(t, physicalBridgeGrantPlanDir, "scope.json", f.scope, 0o440)
	}
	f.pickup.prepare(t, pki)
}

func (f *physicalBridgeGrantFixture) publishConnectedScope(t *testing.T, setupUntil time.Time) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.setupPending || !setupUntil.After(time.Now()) || f.v4.Outcome != "" {
		t.Fatal("connected bridge scope publication requires the original live setup and pending fixture")
	}
	f.scope.SetupUntil = &setupUntil
	if !f.scope.Valid() {
		t.Fatal("connected bridge scope does not match the original signed setup cutoff")
	}
	writeStationPairJSON(t, physicalBridgeGrantPlanDir, "scope.json", f.scope, 0o440)
	f.setupPending = false
}

func (f *physicalBridgeGrantFixture) prepareGrantedScope(ctx context.Context, owner *sql.DB, grant voicewire.CallbackPhysicalTransferResponse) error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	scope := f.scope.Proof
	if f.setupPending || f.v4.Outcome != "" || grant.Outcome != "stored" ||
		grant.Tenant != scope.Tenant || grant.Attempt != scope.Attempt || grant.Runtime != scope.Runtime ||
		grant.SwitchCore != scope.SwitchCore || grant.AdapterBoot != scope.AdapterBoot || grant.Recipient != scope.Recipient ||
		grant.ReadinessNonce != scope.Nonce || grant.OriginalDeadline == nil || !grant.OriginalDeadline.Equal(scope.OriginalDeadline) ||
		grant.ExecuteUntil == nil || !grant.ExecuteUntil.After(time.Now()) {
		return errors.New("physical bridge preparation did not match the first committed V4 grant")
	}
	fingerprint := sha256.Sum256(f.leaf.Certificate[0])
	if _, err := owner.ExecContext(ctx, `INSERT INTO v2_voice.callback_physical_bridge_grant_preparations
		(tenant_id,attempt_id,runtime_id,request_id,grant_leaf_fingerprint,grant_role_oid,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,pg_catalog.to_regrole($6)::oid,true,clock_timestamp(),$7)`,
		scope.Tenant, scope.Attempt, scope.Runtime, f.scope.Request, fingerprint[:], f.role, scope.OriginalDeadline); err != nil {
		return fmt.Errorf("prepare exact physical bridge grant authority: %w", err)
	}
	f.v4 = grant
	return f.pickup.prepareGrantedScope(ctx, owner, grant)
}

func (f *physicalBridgeGrantFixture) recordProof(event physicalParkProofFixtureEvent) error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var envelope voicewire.CallbackPhysicalParkProofEnvelope
	if f.proof.Version != 0 || f.v4.Outcome != "stored" || event.ack.Outcome != "stored" ||
		!wirejson.Decode(event.request, &envelope) || !f.scope.Proof.Matches(envelope) ||
		envelope.ProofDigest != event.ack.Digest || envelope.AnchorDigest != f.v4.CustodyDigest {
		return errors.New("bridge preparation did not receive the exact original committed Park proof")
	}
	f.proof = envelope
	return nil
}

func (f *physicalBridgeGrantFixture) verifyTLS(state tls.ConnectionState, fallback func(tls.ConnectionState) error) error {
	if f != nil {
		if f.transport != nil {
			if index, belongs := f.transport.clientLane(&state); belongs {
				if index < 0 {
					return errors.New("dedicated Bridge and Pickup transport rejected the client identity")
				}
				return nil
			}
		} else if callbackStationVerifiedLeaf(&state, voicewire.CallbackPhysicalBridgeGrantName) != nil {
			return nil
		}
	}
	return fallback(state)
}

func (f *physicalBridgeGrantFixture) trace(t *testing.T, ctx context.Context, base http.Handler) http.Handler {
	if f == nil {
		return base
	}
	if f.transport != nil {
		base = f.transport.privateHandler(base)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != voicewire.CallbackPhysicalBridgeGrantPath {
			base.ServeHTTP(w, r)
			return
		}
		f.handleGrant(t, ctx, w, r)
	})
}

func (f *physicalBridgeGrantFixture) handleGrant(t *testing.T, ctx context.Context, w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	reject := func(err error) {
		t.Error(err)
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	leaf := callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackPhysicalBridgeGrantName)
	var request voicewire.CallbackPhysicalBridgeGrantRequest
	expected, valid := voicewire.NewCallbackPhysicalBridgeGrantRequest(f.scope.Request, f.proof)
	canonical, canonicalErr := json.Marshal(expected)
	if err != nil || leaf == nil || !bytes.Equal(leaf.Raw, f.leaf.Certificate[0]) || r.Method != http.MethodPost ||
		!valid || canonicalErr != nil || !bytes.Equal(raw, canonical) || !wirejson.Decode(raw, &request) ||
		request != expected || f.requests > 2 || (f.requests > 1 && f.mode != "grant-loss") {
		reject(errors.New("physical bridge grant request did not use one prepared caller and the original proof digests"))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	reply := httptest.NewRecorder()
	f.handler.ServeHTTP(reply, r)
	var grant voicewire.CallbackPhysicalBridgeGrantResponse
	if reply.Code != http.StatusOK || !wirejson.Decode(reply.Body.Bytes(), &grant) {
		reject(fmt.Errorf("physical bridge grant returned HTTP %d without an exact acknowledgement", reply.Code))
		return
	}
	response, err := json.Marshal(grant)
	if err != nil || !bytes.Equal(reply.Body.Bytes(), append(response, '\n')) {
		reject(errors.New("physical bridge grant acknowledgement has unexpected bytes"))
		return
	}
	event := physicalBridgeGrantFixtureEvent{raw: raw, request: request, grant: grant}
	if f.first == nil {
		if !grant.Matches(request) || grant.SwitchCore != f.v4.SwitchCore || grant.AdapterBoot != f.v4.AdapterBoot ||
			grant.Station != f.v4.Station || grant.Recipient != f.v4.Recipient ||
			!grant.OriginalDeadline.Equal(f.scope.Proof.OriginalDeadline) || !grant.ExecuteUntil.After(time.Now()) ||
			grant.ExecuteUntil.After(f.proof.Proof.ObservedAt.Add(time.Second)) {
			reject(errors.New("first grant did not return the exact native bridge scope and window"))
			return
		}
		if err := f.auditGrant(ctx, event, false); err != nil {
			reject(err)
			return
		}
		if err := f.pickup.publishGrant(grant); err != nil {
			reject(err)
			return
		}
		if err := publishPhysicalBridgeAudit(grant); err != nil {
			reject(err)
			return
		}
		fmt.Printf("STATION_BROWSER_PHYSICAL_BRIDGE_GRANT_COMMITTED %s %s %s\n", f.nonce, f.scope.Proof.Attempt, grant.GrantID)
		if f.mode == "grant-loss" {
			connection, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				reject(fmt.Errorf("drop committed bridge grant before its first HTTP byte: %w", err))
				return
			}
			_ = connection.Close()
			event.dropped = true
			fmt.Printf("STATION_BROWSER_PHYSICAL_BRIDGE_GRANT_ACK_DROPPED %s %s %s\n", f.nonce, f.scope.Proof.Attempt, grant.GrantID)
		}
		f.first = &event
		if event.dropped {
			go func(request voicewire.CallbackPhysicalBridgeGrantRequest) {
				f.replay <- f.replayAfterLoss(ctx, request)
			}(request)
		}
	} else {
		if !f.first.dropped || !bytes.Equal(raw, f.first.raw) ||
			grant != (voicewire.CallbackPhysicalBridgeGrantResponse{Outcome: "replayed"}) {
			reject(errors.New("physical bridge replay did not redact every grant field"))
			return
		}
		if err := f.auditGrant(ctx, *f.first, false); err != nil {
			reject(err)
			return
		}
		fmt.Printf("STATION_BROWSER_PHYSICAL_BRIDGE_GRANT_REPLAY_VERIFIED %s %s %s\n", f.nonce, f.scope.Proof.Attempt, f.first.grant.GrantID)
	}
	f.events <- event
	if !event.dropped {
		_ = relayStationPairResponse(w, reply)
	}
}

func (f *physicalBridgeGrantFixture) replayAfterLoss(ctx context.Context, request voicewire.CallbackPhysicalBridgeGrantRequest) error {
	client, err := voicewire.NewCallbackStationPrivateClient(f.leaf, f.roots)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	reply, err := voicewire.RequestCallbackPhysicalBridgeGrant(ctx, client, request)
	if err != nil || reply != (voicewire.CallbackPhysicalBridgeGrantResponse{Outcome: "replayed"}) {
		return errors.New("independent mTLS caller did not receive the redacted bridge grant replay")
	}
	return nil
}

func (f *physicalBridgeGrantFixture) await(t *testing.T, ctx context.Context) {
	t.Helper()
	if f == nil {
		return
	}
	next := func() physicalBridgeGrantFixtureEvent {
		t.Helper()
		select {
		case event := <-f.events:
			return event
		case <-ctx.Done():
			t.Fatal("missing physical bridge grant event")
			return physicalBridgeGrantFixtureEvent{}
		}
	}
	first := next()
	if first.grant.Outcome != "stored" || first.dropped != (f.mode == "grant-loss") {
		t.Fatal("physical bridge grant did not use its configured first reply path")
	}
	if f.mode == "grant-loss" {
		select {
		case err := <-f.replay:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("missing independent bridge grant replay")
		}
		replay := next()
		if replay.dropped || replay.grant.Outcome != "replayed" || !bytes.Equal(replay.raw, first.raw) {
			t.Fatal("bridge grant replay did not use the original request bytes")
		}
	}
}

func (f *physicalBridgeGrantFixture) assertFinal(t *testing.T, ctx context.Context, fixture stationServiceAttemptFixture) {
	t.Helper()
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	want := 1
	if f.mode == "grant-loss" {
		want = 2
	}
	if f.requests != want || f.first == nil || f.first.grant.Attempt != fixture.attempt || f.first.grant.Tenant != fixture.tenant {
		t.Fatalf("physical bridge grant observed %d requests, want %d and the exact held attempt", f.requests, want)
	}
	if err := f.auditGrant(ctx, *f.first, f.pickup.projects()); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_BRIDGE_GRANT_VERIFIED %s %s %s\n", f.nonce, fixture.attempt, f.mode)
}

func publishPhysicalBridgeAudit(grant voicewire.CallbackPhysicalBridgeGrantResponse) error {
	return publishPhysicalBridgeAuditFile(physicalBridgeGrantAuditDir, "bridge.json",
		physicalBridgeGrantAuditRecord{Attempt: grant.Attempt, Station: grant.Station, Recipient: grant.Recipient,
			GrantID: grant.GrantID, ExecuteUntil: *grant.ExecuteUntil})
}

func publishPhysicalBridgeAuditFile(directory, name string, value any) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, ".bridge-before-response-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if n, err := file.Write(body); err != nil || n != len(body) {
		return errors.New("physical bridge audit scope write was unconfirmed")
	}
	if err := file.Chmod(0o440); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return unix.Renameat2(unix.AT_FDCWD, file.Name(), unix.AT_FDCWD, filepath.Join(directory, name), unix.RENAME_NOREPLACE)
}

func (f *physicalBridgeGrantFixture) auditGrant(ctx context.Context, event physicalBridgeGrantFixtureEvent, pickup bool) error {
	input, grant := event.request, event.grant
	var exact bool
	err := f.audit.QueryRowContext(ctx, `SELECT
		(g.grant_id,g.runtime_id,g.request_id,g.switch_core,g.adapter_boot,g.station_leg,g.recipient_leg)
			=($3,$4,$5,$6,$7,$8,$9)
		AND (g.proof_digest,g.anchor_digest,g.v4_grant_digest,g.envelope_digest)
			=(decode($10,'hex'),decode($11,'hex'),decode($12,'hex'),decode($13,'hex'))
		AND (g.proof_digest,g.anchor_digest,g.v4_grant_digest,g.envelope_digest)=(p.digest,p.anchor_digest,p.grant_digest,p.envelope_digest)
		AND (g.original_deadline,g.execute_until)=($14,$15)
		AND g.original_deadline=c.deadline AND g.granted_at>=p.recorded_at
		AND g.execute_until<=least(p.observed_at+interval '1 second',l.ready_until,g.original_deadline)
		AND c.settled_at IS NULL AND i.assigned_agent_id=r.agent_id
		AND (CASE WHEN $16 THEN r.state='connected' AND i.state='callback_active'
			ELSE r.state='reserved' AND i.state='callback_reserved' END)
		AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.finalized_at IS NULL
		AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE o.tenant_id=i.tenant_id AND o.interaction_id=i.id)
			=CASE WHEN $16 THEN 1 ELSE 0 END
		FROM v2_voice.callback_physical_bridge_grants g
		JOIN v2_voice.callback_physical_park_proofs p USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
		WHERE (g.tenant_id,g.attempt_id)=($1,$2)`,
		input.Tenant, input.Attempt, grant.GrantID, input.Runtime, input.Request, grant.SwitchCore, grant.AdapterBoot,
		grant.Station, grant.Recipient, input.ProofDigest, input.AnchorDigest, input.V4GrantDigest, input.EnvelopeDigest,
		grant.OriginalDeadline, grant.ExecuteUntil, pickup).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("independent connection did not see the exact committed physical grant and held routing: exact=%t, err=%v", exact, err)
	}
	return nil
}
