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
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalPickupFixtureMode = "V2_CALLBACK_PHYSICAL_PICKUP_QA"
	physicalPickupAuditDir    = "/station-physical-pickup-audit/input"
)

type physicalPickupFixtureLane struct {
	kind, role, purpose, directory, source string
	leaf                                   tls.Certificate
}

type physicalPickupFixtureReceipt struct {
	proof voicewire.CallbackPhysicalPickupEvidence
	ack   voicewire.CallbackPhysicalPickupEvidenceAck
}

type physicalPickupFixture struct {
	mode, nonce string
	audit       *sql.DB
	dbs         [4]*sql.DB
	roots       *x509.CertPool
	handler     http.Handler
	transport   *callbackPhysicalDeliveryTransport
	transportQA *physicalPickupTransportQA
	lanes       [4]physicalPickupFixtureLane
	mu          sync.Mutex
	v4          voicewire.CallbackPhysicalTransferResponse
	bridge      voicewire.CallbackPhysicalBridgeGrantResponse
	receipts    map[string]physicalPickupFixtureReceipt
	projectRaw  []byte
	projected   bool
	dropped     bool
	requests    int
	done        chan error
	afterCommit func(context.Context) error
	connected   *physicalConnectedLeaseFixture
}

func newPhysicalPickupFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	trust browserLinkFixturePKI, mode, nonce string) *physicalPickupFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	f := &physicalPickupFixture{mode: mode, nonce: nonce, roots: trust.ca, receipts: make(map[string]physicalPickupFixtureReceipt, 3), done: make(chan error, 1)}
	f.lanes = [4]physicalPickupFixtureLane{
		{kind: "native_bridge", role: callbackPhysicalPickupNativeRole, purpose: voicewire.CallbackPhysicalPickupNativeName, directory: "/station-physical-pickup-native-tls/input"},
		{kind: "station_media", role: callbackPhysicalPickupStationRole, purpose: voicewire.CallbackPhysicalPickupStationName, directory: "/station-physical-pickup-station-tls/input"},
		{kind: "recipient_media", role: callbackPhysicalPickupRecipientRole, purpose: voicewire.CallbackPhysicalPickupRecipientName, directory: "/station-physical-pickup-recipient-tls/input"},
		{kind: "project", role: callbackPhysicalPickupProjectRole, purpose: voicewire.CallbackPhysicalPickupProjectName},
	}
	var roles [4]string
	for i := range f.lanes {
		lane := &f.lanes[i]
		lane.role = deliveryProjectionFixtureRole(config, lane.role)
		roles[i] = lane.role
		lane.source = stationServiceFixtureUUID(t)
		lane.leaf = trust.issue(lane.purpose, x509.ExtKeyUsageClientAuth)
		laneConfig := config
		if os.Getenv(physicalDeliveryTransportFixture) == "1" {
			laneConfig = config.Copy()
			laneConfig.RuntimeParams["join_collapse_limit"] = "8"
		}
		f.dbs[i] = deliveryProjectionFixtureLogin(t, ctx, owner, laneConfig, lane.role)
		f.dbs[i].SetMaxOpenConns(1)
		f.dbs[i].SetMaxIdleConns(1)
	}
	f.handler = callbackPhysicalPickupHandler(f.dbs[0], f.dbs[1], f.dbs[2], f.dbs[3], roles)
	f.audit = stdlib.OpenDB(*config)
	f.audit.SetMaxOpenConns(1)
	f.audit.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = f.audit.Close() })
	var auditLogin string
	if err := f.audit.QueryRowContext(ctx, "SELECT session_user").Scan(&auditLogin); err != nil || auditLogin != "station_qa" {
		t.Fatal("physical pickup readback requires an independent disposable audit login")
	}
	return f
}

func (f *physicalPickupFixture) prepare(t *testing.T, pki stationServiceFixtureTLS) {
	t.Helper()
	if f == nil {
		return
	}
	requireStationPairDir(t, physicalPickupAuditDir, os.ModeSetgid|0o750)
	for _, lane := range f.lanes {
		if lane.directory != "" {
			writeStationPairPKI(t, lane.directory, pki, lane.leaf)
			writeStationPairFile(t, lane.directory, "source-id", []byte(lane.source), 0o440)
		}
	}
}

func (f *physicalPickupFixture) prepareGrantedScope(ctx context.Context, owner *sql.DB, grant voicewire.CallbackPhysicalTransferResponse) error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.v4.Outcome != "" || grant.Outcome != "stored" || grant.OriginalDeadline == nil {
		return errors.New("physical pickup registry did not use the first original V4 grant")
	}
	tx, err := owner.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, lane := range f.lanes {
		fingerprint := sha256.Sum256(lane.leaf.Certificate[0])
		if _, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.callback_physical_pickup_registry
			(tenant_id,attempt_id,runtime_id,kind,source_id,role_oid,leaf_fingerprint,enabled,not_before,not_after)
			VALUES ($1,$2,$3,$4,$5,pg_catalog.to_regrole($6)::oid,$7,true,clock_timestamp(),$8)`,
			grant.Tenant, grant.Attempt, grant.Runtime, lane.kind, lane.source, lane.role, fingerprint[:], grant.OriginalDeadline); err != nil {
			return fmt.Errorf("prepare exact physical pickup lane %s: %w", lane.kind, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if err := f.connected.prepare(ctx, owner, grant); err != nil {
		return err
	}
	f.v4 = grant
	return nil
}

func (f *physicalPickupFixture) publishGrant(grant voicewire.CallbackPhysicalBridgeGrantResponse) error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.bridge.Outcome != "" || grant.Outcome != "stored" || grant.OriginalDeadline == nil ||
		grant.Tenant != f.v4.Tenant || grant.Attempt != f.v4.Attempt || grant.Runtime != f.v4.Runtime ||
		grant.SwitchCore != f.v4.SwitchCore || grant.AdapterBoot != f.v4.AdapterBoot ||
		grant.Station != f.v4.Station || grant.Recipient != f.v4.Recipient {
		return errors.New("physical pickup grant did not preserve the original V4 preparation")
	}
	f.bridge = grant
	return nil
}

func (f *physicalPickupFixture) verifyTLS(state tls.ConnectionState, fallback func(tls.ConnectionState) error) error {
	if f != nil && f.transport == nil {
		for i := range f.lanes {
			if callbackStationVerifiedLeaf(&state, f.lanes[i].purpose) != nil {
				return nil
			}
		}
	}
	return fallback(state)
}

func (f *physicalPickupFixture) trace(t *testing.T, ctx context.Context, base http.Handler) http.Handler {
	if f == nil {
		return base
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case voicewire.CallbackPhysicalPickupEvidencePath:
			f.handleEvidence(t, ctx, w, r)
		case voicewire.CallbackPhysicalPickupProjectPath:
			f.handleProject(t, ctx, w, r)
		default:
			base.ServeHTTP(w, r)
		}
	})
}

func (f *physicalPickupFixture) handleEvidence(t *testing.T, ctx context.Context, w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	reject := func(err error) {
		t.Error(err)
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	var proof voicewire.CallbackPhysicalPickupEvidence
	if err != nil || !wirejson.Decode(raw, &proof) || !proof.Valid() {
		reject(errors.New("physical pickup evidence did not use the exact bounded wire"))
		return
	}
	var authorized bool
	for _, lane := range f.lanes[:3] {
		leaf := callbackStationVerifiedLeaf(r.TLS, lane.purpose)
		if lane.kind == proof.Kind && lane.source == proof.SourceID && leaf != nil && bytes.Equal(leaf.Raw, lane.leaf.Certificate[0]) {
			authorized = true
		}
	}
	g := f.bridge
	if !authorized || r.Method != http.MethodPost || g.Outcome != "stored" || f.receipts[proof.Kind].ack.Outcome != "" ||
		(proof.Tenant != g.Tenant || proof.Attempt != g.Attempt || proof.Runtime != g.Runtime ||
			proof.SwitchCore != g.SwitchCore || proof.AdapterBoot != g.AdapterBoot || proof.Station != g.Station ||
			proof.Recipient != g.Recipient || proof.GrantID != g.GrantID || proof.Nonce != f.v4.ReadinessNonce || proof.ProofDigest != g.ProofDigest) ||
		g.ExecuteUntil == nil || !proof.CommitAt.Before(*g.ExecuteUntil) {
		reject(errors.New("physical pickup evidence did not preserve the exact qualified grant and separate source"))
		return
	}
	if proof.Kind != "native_bridge" {
		native := f.receipts["native_bridge"].proof.Anchor()
		if proof.Anchor() != native || (f.mode == "one-way" && len(f.receipts) >= 2) {
			reject(errors.New("physical pickup media did not preserve its original observed bridge anchor"))
			return
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	reply := httptest.NewRecorder()
	started := time.Now()
	f.handler.ServeHTTP(reply, r)
	if f.transportQA != nil {
		fmt.Printf("Pickup %s protected authenticated handler elapsed: %s\n", proof.Kind, time.Since(started).Round(time.Microsecond))
		f.transportQA.confirmSetting(t, ctx, f.dbs[pickupEvidenceLane(proof.Kind)])
	}
	var ack voicewire.CallbackPhysicalPickupEvidenceAck
	digest := sha256.Sum256(raw)
	if reply.Code != http.StatusOK || !wirejson.Decode(reply.Body.Bytes(), &ack) ||
		ack.Outcome != "stored" || ack.Digest != hex.EncodeToString(digest[:]) || ack.RecordedAt == nil {
		reject(fmt.Errorf("physical pickup %s returned HTTP %d without its first exact receipt", proof.Kind, reply.Code))
		return
	}
	var storedExactly bool
	err = f.audit.QueryRowContext(ctx, `SELECT (e.grant_id,e.switch_core,e.bridge_sequence,e.commit_at,e.observed_at,e.recorded_at,
		e.digest,e.canonical_body)=($4,$5,$6,$7,$8,$9,$10,$11) AND
		NOT EXISTS (SELECT FROM v2_voice.callback_physical_pickups p WHERE (p.tenant_id,p.attempt_id)=(e.tenant_id,e.attempt_id))
		FROM v2_voice.callback_physical_pickup_evidence AS e WHERE (e.tenant_id,e.attempt_id,e.kind)=($1,$2,$3)`,
		proof.Tenant, proof.Attempt, proof.Kind, proof.GrantID, proof.SwitchCore, proof.BridgeSequence, proof.CommitAt, proof.ObservedAt,
		ack.RecordedAt, digest[:], raw).Scan(&storedExactly)
	if err != nil || !storedExactly {
		reject(fmt.Errorf("independent readback did not see the exact committed %s pickup receipt: %v", proof.Kind, err))
		return
	}
	f.receipts[proof.Kind] = physicalPickupFixtureReceipt{proof: proof, ack: ack}
	if proof.Kind == "native_bridge" {
		if err := publishPhysicalBridgeAuditFile(physicalPickupAuditDir, "bridge.json", proof.Anchor()); err != nil {
			reject(err)
			return
		}
		fmt.Printf("STATION_BROWSER_PHYSICAL_PICKUP_NATIVE_COMMITTED %s %s %s\n", f.nonce, proof.Attempt, proof.GrantID)
	} else {
		fmt.Printf("STATION_BROWSER_PHYSICAL_PICKUP_MEDIA_COMMITTED %s %s %s\n", f.nonce, proof.Attempt, proof.Kind)
	}
	if err := relayStationPairResponse(w, reply); err != nil {
		t.Error("flush physical pickup evidence acknowledgement:", err)
		return
	}
	want := 3
	if f.mode == "one-way" {
		want = 2
	}
	if len(f.receipts) == want {
		input := voicewire.CallbackPhysicalPickupRequest{Tenant: proof.Tenant, Attempt: proof.Attempt, Runtime: proof.Runtime, GrantID: proof.GrantID}
		go func() { f.done <- f.exerciseProjection(ctx, input) }()
	}
}

func (f *physicalPickupFixture) handleProject(t *testing.T, ctx context.Context, w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	reject := func(err error) {
		t.Error(err)
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512))
	leaf := callbackStationVerifiedLeaf(r.TLS, f.lanes[3].purpose)
	g := f.bridge
	exact, _ := json.Marshal(voicewire.CallbackPhysicalPickupRequest{Tenant: g.Tenant, Attempt: g.Attempt, Runtime: g.Runtime, GrantID: g.GrantID})
	if err != nil || leaf == nil || !bytes.Equal(leaf.Raw, f.lanes[3].leaf.Certificate[0]) || !bytes.Equal(raw, exact) ||
		r.Method != http.MethodPost || f.requests > 2 || (f.requests > 1 && f.mode != "loss") {
		reject(errors.New("physical pickup projection request did not match the original scoped private caller"))
		return
	}
	if f.transportQA != nil && time.Until(f.connected.setupUntil) > 450*time.Millisecond {
		request := voicewire.CallbackPhysicalPickupRequest{Tenant: g.Tenant, Attempt: g.Attempt, Runtime: g.Runtime, GrantID: g.GrantID}
		baseline, err := physicalPickupBaselineProjection(r.Context(), f.dbs[3], f.lanes[3].leaf, request)
		if err != nil {
			reject(err)
			return
		}
		fmt.Printf("Pickup equivalent default-planner DB projection with rollback: %s\n", baseline.Round(time.Microsecond))
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	reply := httptest.NewRecorder()
	started := time.Now()
	f.handler.ServeHTTP(reply, r)
	if f.transportQA != nil {
		f.transportQA.projectElapsed = time.Since(started)
		f.transportQA.confirmSetting(t, ctx, f.dbs[3])
	}
	if f.mode == "one-way" {
		if reply.Code != http.StatusForbidden || reply.Body.Len() != 0 {
			reject(fmt.Errorf("one-direction pickup returned %d instead of denying the incomplete evidence", reply.Code))
			return
		}
		fmt.Printf("STATION_BROWSER_PHYSICAL_PICKUP_HELD %s %s %s\n", f.nonce, g.Attempt, g.GrantID)
		_ = relayStationPairResponse(w, reply)
		return
	}
	want := "{\"outcome\":\"stored\"}\n"
	if f.requests == 2 {
		want = "{\"outcome\":\"replayed\"}\n"
	}
	if reply.Code != http.StatusOK || reply.Body.String() != want {
		reject(fmt.Errorf("physical pickup projector returned unexpected outcome or bytes: HTTP %d", reply.Code))
		return
	}
	if err := f.auditProjection(ctx); err != nil {
		reject(err)
		return
	}
	if f.requests == 1 && f.connected != nil {
		if err := f.connected.broker.publish(ctx, f, f.connected.setupUntil); err != nil {
			reject(err)
			return
		}
	}
	if f.connected != nil && f.connected.broker != nil {
		// Broker publication independently reads the minted lease. Keep the
		// standalone replay and trigger probes out of the initial setup window.
		fmt.Printf("STATION_BROWSER_PHYSICAL_CONNECTED_LEASE_VERIFIED %s %s %s\n", f.nonce, g.Attempt, f.connected.mode)
	} else if err := f.connected.observe(ctx, f, r, raw); err != nil {
		reject(err)
		return
	}
	if !f.projected {
		f.projected, f.projectRaw = true, raw
		if f.afterCommit != nil {
			if err := f.afterCommit(ctx); err != nil {
				reject(err)
				return
			}
		}
		fmt.Printf("STATION_BROWSER_PHYSICAL_PICKUP_COMMITTED %s %s %s\n", f.nonce, g.Attempt, g.GrantID)
		if f.mode == "loss" {
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				reject(fmt.Errorf("drop physical pickup TLS reply before its first byte: %w", err))
				return
			}
			_ = conn.Close()
			f.dropped = true
			fmt.Printf("STATION_BROWSER_PHYSICAL_PICKUP_ACK_DROPPED %s %s %s\n", f.nonce, g.Attempt, g.GrantID)
			return
		}
	} else {
		if !f.dropped || !bytes.Equal(raw, f.projectRaw) {
			reject(errors.New("physical pickup replay did not match its discarded committed request"))
			return
		}
		fmt.Printf("STATION_BROWSER_PHYSICAL_PICKUP_REPLAY_VERIFIED %s %s %s\n", f.nonce, g.Attempt, g.GrantID)
	}
	_ = relayStationPairResponse(w, reply)
}

func (f *physicalPickupFixture) exerciseProjection(ctx context.Context, request voicewire.CallbackPhysicalPickupRequest) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	post := func() (int, []byte, error) {
		client, err := voicewire.NewCallbackStationPrivateClient(f.lanes[3].leaf, f.roots)
		if err != nil {
			return 0, nil, err
		}
		defer client.CloseIdleConnections()
		r, err := http.NewRequestWithContext(ctx, http.MethodPost,
			"https://"+voicewire.ServerName+voicewire.CallbackPhysicalPickupProjectPath, bytes.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		r.Header.Set("Content-Type", "application/json")
		r.GetBody = nil
		resp, err := client.Do(r)
		if err != nil {
			return 0, nil, err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 513))
		return resp.StatusCode, raw, err
	}
	status, reply, err := post()
	switch f.mode {
	case "one-way":
		if status == http.StatusForbidden && err == nil && len(reply) == 0 {
			return nil
		}
	case "loss":
		f.mu.Lock()
		knownLost := f.projected && f.dropped
		f.mu.Unlock()
		if err == nil || status != 0 || len(reply) != 0 || !knownLost || ctx.Err() != nil {
			return errors.New("physical pickup originally returned data or failed before committing")
		}
		status, reply, err = post()
		if status == http.StatusOK && err == nil && string(reply) == "{\"outcome\":\"replayed\"}\n" {
			return nil
		}
	default:
		if status == http.StatusOK && err == nil && string(reply) == "{\"outcome\":\"stored\"}\n" {
			if f.transportQA != nil {
				return f.transportQA.replayAndDeny(ctx, f, request)
			}
			return nil
		}
	}
	return fmt.Errorf("unexpected physical pickup projector result in %s mode: %d, %v", f.mode, status, err)
}

func (f *physicalPickupFixture) auditProjection(ctx context.Context) error {
	g := f.bridge
	native, station, recipient := f.receipts["native_bridge"], f.receipts["station_media"], f.receipts["recipient_media"]
	var exact bool
	err := f.audit.QueryRowContext(ctx, `SELECT p.grant_id=$3 AND p.bridge_sequence=$4 AND p.commit_at=$5
		AND (p.native_digest,p.station_digest,p.recipient_digest)=(decode($6,'hex'),decode($7,'hex'),decode($8,'hex'))
		AND p.revision=r.offer_revision+2 AND p.interaction_id=r.interaction_id AND p.revision=i.revision
		AND i.state='callback_active' AND i.work_kind='callback' AND i.assigned_agent_id=r.agent_id AND r.state='connected' AND a.available
		AND (o.event_kind,o.agent_id,o.occurred_at,o.revision)=('interaction.callback_bridged',r.agent_id,p.commit_at,p.revision)
		AND (SELECT count(*) FROM v2_routing.outbox AS e WHERE (e.tenant_id,e.interaction_id)=(p.tenant_id,p.interaction_id))=1
		AND (j.station_leg,j.recipient_leg,j.claimed_at)=(v.station_leg,v.recipient_leg,v.granted_at)
		AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
			j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
		AND c.settled_at IS NULL AND c.station_leg IS NULL AND c.deadline=g.original_deadline
		AND p.projected_at<least(c.deadline,l.ready_until,p.commit_at+interval '2 seconds')
		AND NOT EXISTS (SELECT FROM v2_voice.callback_station_service_evidence e WHERE (e.tenant_id,e.attempt_id)=(p.tenant_id,p.attempt_id))
		FROM v2_voice.callback_physical_pickups AS p
		JOIN v2_voice.callback_physical_bridge_grants AS g USING (tenant_id,attempt_id,grant_id)
		JOIN v2_voice.callback_custody_execution_grants AS v USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_browser_station_links AS l USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_station_claims AS c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_reservations AS r USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions AS i ON (i.tenant_id,i.id)=(p.tenant_id,p.interaction_id)
		JOIN v2_routing.agent_state AS a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
		JOIN v2_routing.outbox AS o ON (o.tenant_id,o.id,o.interaction_id)=(p.tenant_id,p.event_id,p.interaction_id)
		WHERE (p.tenant_id,p.attempt_id)=($1,$2)`, g.Tenant, g.Attempt, g.GrantID, native.proof.BridgeSequence, native.proof.CommitAt,
		native.ack.Digest, station.ack.Digest, recipient.ack.Digest).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("independent pickup audit did not see one exact event, active original work and unchanged custody: exact=%t, err=%v", exact, err)
	}
	return nil
}

func (f *physicalPickupFixture) projects() bool { return f != nil && f.mode != "one-way" }

func (f *physicalPickupFixture) publishTerminalAudit(t *testing.T, ctx context.Context, natural bool) error {
	const auditDir = "/station-physical-terminal-pair-audit/input"
	const planDir = "/station-physical-terminal-pair-plan/input"
	pickup, err := physicalTerminalPickupAudit(ctx, f)
	if err != nil {
		return err
	}
	captureUntil := f.bridge.OriginalDeadline.Add(20 * time.Second)
	// The cover sheet repeats the immutable pickup scope for the independent
	// reporter. Only the original writer receives the committed bridge lineage.
	plan := struct {
		Pickup       stationrelay.PhysicalTerminalCustodyV6Pickup `json:"pickup"`
		CaptureUntil time.Time                                    `json:"captureUntil"`
	}{Pickup: pickup, CaptureUntil: captureUntil}
	writeStationPairJSON(t, planDir, "scope.json", plan, 0o440)
	writeStationPairJSON(t, auditDir, "pickup.json", stationrelay.PhysicalTerminalCustodyV6Audit{
		Pickup: pickup, CaptureUntil: captureUntil, Grant: f.bridge, Bridge: f.receipts["native_bridge"].proof,
	}, 0o440)
	if natural {
		writeStationPairJSON(t, physicalPickupAuditDir, "recipient-bye.prepared", stationrelay.RecipientPeerByePlan{
			Pickup: pickup, CaptureUntil: captureUntil,
		}, 0o440)
	}
	return nil
}

func (f *physicalPickupFixture) await(t *testing.T, ctx context.Context) {
	t.Helper()
	if f == nil {
		return
	}
	select {
	case err := <-f.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("physical pickup projector did not see the expected live evidence")
	}
}

func (f *physicalPickupFixture) assertFinal(t *testing.T, ctx context.Context, owner *sql.DB, fixture stationServiceAttemptFixture) {
	t.Helper()
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	wantEvidence, wantRequests, wantPickups := 3, 1, 1
	switch f.mode {
	case "one-way":
		wantEvidence, wantPickups = 2, 0
	case "loss":
		wantRequests = 2
	}
	var evidence, pickups int
	if err := f.audit.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM v2_voice.callback_physical_pickup_evidence WHERE (tenant_id,attempt_id)=($1,$2)),
		(SELECT count(*) FROM v2_voice.callback_physical_pickups WHERE (tenant_id,attempt_id)=($1,$2))`,
		fixture.tenant, fixture.attempt).Scan(&evidence, &pickups); err != nil ||
		evidence != wantEvidence || pickups != wantPickups || len(f.receipts) != evidence ||
		f.requests != wantRequests || f.projected != (wantPickups == 1) || f.dropped != (f.mode == "loss") {
		t.Fatalf("physical pickup requests/evidence/ledger = %d/%d/%d, want %d/%d/%d: %v",
			f.requests, evidence, pickups, wantRequests, wantEvidence, wantPickups, err)
	}
	if f.projects() {
		if err := f.auditProjection(ctx); err != nil {
			t.Fatal(err)
		}
	} else {
		assertStationServiceFixtureCapacity(t, ctx, owner, fixture, true)
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_PICKUP_VERIFIED %s %s %s\n", f.nonce, fixture.attempt, f.mode)
	if f.transport != nil {
		fmt.Println("Dedicated Bridge and four Pickup mTLS lanes verified with five SCRAM roles")
	}
}
