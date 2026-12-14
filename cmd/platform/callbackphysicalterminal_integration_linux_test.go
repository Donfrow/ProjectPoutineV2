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
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const physicalTerminalFixtureTLS = "/station-physical-terminal-pair-tls/input"

type physicalTerminalFixture struct {
	mode, nonce  string
	reportRole   string
	wrapRole     string
	audit        *sql.DB
	roots        *x509.CertPool
	report, wrap tls.Certificate
	handler      http.Handler
	result       chan error
	mu           sync.Mutex
	scope        voicewire.CallbackBrowserLinkScope
	captureUntil time.Time
	accepted     callbackPhysicalTerminalReceipt
	sealed       stationrelay.PhysicalTerminalCustodyV6State
	wrapStarted  bool
	wrapRequests int
}

func newPhysicalTerminalFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	trust browserLinkFixturePKI, pki stationServiceFixtureTLS, mode, nonce string) *physicalTerminalFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	if mode != "live" && mode != "loss" {
		t.Fatal("physical terminal fixture mode must be live or loss")
	}
	f := &physicalTerminalFixture{mode: mode, nonce: nonce, roots: trust.ca,
		report: trust.issue(callbackPhysicalTerminalReportName, x509.ExtKeyUsageClientAuth),
		wrap:   trust.issue(callbackPhysicalTerminalWrapName, x509.ExtKeyUsageClientAuth), result: make(chan error, 1)}
	f.reportRole = deliveryProjectionFixtureRole(config, callbackPhysicalTerminalReportRole)
	f.wrapRole = deliveryProjectionFixtureRole(config, callbackPhysicalTerminalWrapRole)
	report := deliveryProjectionFixtureLogin(t, ctx, owner, config, f.reportRole)
	wrap := deliveryProjectionFixtureLogin(t, ctx, owner, config, f.wrapRole)
	f.handler = callbackPhysicalTerminalHandler(report, wrap, f.reportRole, f.wrapRole, callbackPhysicalEndScope{}, "")
	f.audit = stdlib.OpenDB(*config)
	f.audit.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = f.audit.Close() })
	var login string
	if err := f.audit.QueryRowContext(ctx, `SELECT session_user`).Scan(&login); err != nil || login != "station_qa" {
		t.Fatal("physical terminal qualification needs its independent audit login")
	}
	writeStationPairPKI(t, physicalTerminalFixtureTLS, pki, f.report)
	return f
}

func (f *physicalTerminalFixture) bind(t *testing.T, ctx context.Context, owner *sql.DB, scope voicewire.CallbackBrowserLinkScope, deadline time.Time) {
	t.Helper()
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.scope.Attempt != "" {
		t.Fatal("physical terminal scope can bind only once")
	}
	f.scope = scope
	f.captureUntil = deadline.UTC().Add(20 * time.Second)
	report := sha256.Sum256(f.report.Certificate[0])
	wrap := sha256.Sum256(f.wrap.Certificate[0])
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_physical_terminal_pilot_registry
		(tenant_id,attempt_id,runtime_id,purpose,role_oid,leaf_fingerprint,enabled,not_before,not_after,capture_until)
		VALUES ($1,$2,$3,'report',pg_catalog.to_regrole($4)::oid,$5,true,clock_timestamp(),$7::timestamptz+interval '30 seconds',$7),
		       ($1,$2,$3,'wrap',pg_catalog.to_regrole($6)::oid,$8,true,clock_timestamp(),$7::timestamptz+interval '30 seconds',NULL)`,
		scope.Tenant, scope.Attempt, scope.Runtime, f.reportRole, report[:], f.wrapRole,
		f.captureUntil, wrap[:])
}

func (f *physicalTerminalFixture) verifyTLS(state tls.ConnectionState, fallback func(tls.ConnectionState) error) error {
	if f != nil {
		if leaf := callbackStationVerifiedLeaf(&state, callbackPhysicalTerminalReportName); leaf != nil && bytes.Equal(leaf.Raw, f.report.Certificate[0]) {
			return nil
		}
		if leaf := callbackStationVerifiedLeaf(&state, callbackPhysicalTerminalWrapName); leaf != nil && bytes.Equal(leaf.Raw, f.wrap.Certificate[0]) {
			return nil
		}
	}
	return fallback(state)
}

func (f *physicalTerminalFixture) tracePrivate(t *testing.T, _ context.Context, base http.Handler) http.Handler {
	if f == nil {
		return base
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case callbackPhysicalTerminalReportPath:
			f.handleReport(t, w, r)
		case callbackPhysicalTerminalWrapPath:
			f.handleWrap(t, w, r)
		default:
			base.ServeHTTP(w, r)
		}
	})
}

// The caller holds pickup.mu and has audited the first committed Pickup.
func physicalTerminalPickupAudit(ctx context.Context, pickup *physicalPickupFixture) (stationrelay.PhysicalTerminalCustodyV6Pickup, error) {
	var audit stationrelay.PhysicalTerminalCustodyV6Pickup
	if !pickup.projects() {
		return audit, errors.New("physical terminal capture requires committed physical pickup")
	}
	if !pickup.projected {
		return audit, errors.New("physical terminal capture attempted to publish before Pickup commit")
	}
	bridge := pickup.receipts["native_bridge"].proof
	audit.Anchor = bridge.Anchor()
	err := pickup.audit.QueryRowContext(ctx, `SELECT interaction_id,revision,event_id,projected_at
		FROM v2_voice.callback_physical_pickups WHERE (tenant_id,attempt_id,grant_id,bridge_sequence,commit_at)=($1,$2,$3,$4,$5)`,
		bridge.Tenant, bridge.Attempt, bridge.GrantID, bridge.BridgeSequence, bridge.CommitAt).
		Scan(&audit.InteractionID, &audit.Revision, &audit.EventID, &audit.ProjectedAt)
	audit.ProjectedAt = audit.ProjectedAt.UTC()
	return audit, err
}

func (f *physicalTerminalFixture) complete(err error) {
	select {
	case f.result <- err:
	default:
	}
}

func (f *physicalTerminalFixture) reject(t *testing.T, w http.ResponseWriter, err error) {
	t.Error(err)
	f.complete(err)
	w.WriteHeader(http.StatusServiceUnavailable)
}

func (f *physicalTerminalFixture) handleReport(t *testing.T, w http.ResponseWriter, r *http.Request) {
	leaf := callbackStationVerifiedLeaf(r.TLS, callbackPhysicalTerminalReportName)
	if leaf == nil || !bytes.Equal(leaf.Raw, f.report.Certificate[0]) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	var state stationrelay.PhysicalTerminalCustodyV6State
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 8192))
	if err != nil || !wirejson.Decode(raw, &state) || r.Method != http.MethodPost || state.Version != 6 || state.Disputed ||
		state.Station == nil || state.Recipient == nil || !state.Anchor.CaptureUntil.Equal(f.captureUntil) {
		f.reject(t, w, errors.New("reporter did not deliver a sealed pair with its original capture horizon"))
		return
	}
	bridge := state.Anchor.Bridge
	if bridge.Tenant != f.scope.Tenant || bridge.Attempt != f.scope.Attempt || bridge.Runtime != f.scope.Runtime || bridge.AdapterBoot != f.scope.AdapterBoot {
		f.reject(t, w, errors.New("physical terminal pair did not match the original protected browser attempt"))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	reply := httptest.NewRecorder()
	f.handler.ServeHTTP(reply, r)
	var ack callbackPhysicalTerminalReceipt
	digest := sha256.Sum256(raw)
	first := f.accepted.Outcome == ""
	want := "replayed"
	if first {
		want = "stored"
	}
	if reply.Code != http.StatusOK || !wirejson.Decode(reply.Body.Bytes(), &ack) || ack.Outcome != want ||
		ack.Digest != hex.EncodeToString(digest[:]) || (!first && (ack.Digest != f.accepted.Digest || !ack.RecordedAt.Equal(f.accepted.RecordedAt))) {
		f.reject(t, w, fmt.Errorf("physical terminal intake returned HTTP %d without an exact %s receipt", reply.Code, want))
		return
	}
	if err := f.auditPair(r.Context(), state, ack, raw, !f.wrapStarted); err != nil {
		f.reject(t, w, err)
		return
	}
	if first {
		f.accepted, f.sealed = ack, state
		fmt.Printf("STATION_BROWSER_PHYSICAL_TERMINAL_PAIR_COMMITTED %s %s %s\n", f.nonce, bridge.Attempt, ack.Digest)
		if f.mode == "loss" {
			connection, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				f.reject(t, w, fmt.Errorf("drop committed physical terminal receipt before HTTP bytes: %w", err))
				return
			}
			_ = connection.Close()
			fmt.Printf("STATION_BROWSER_PHYSICAL_TERMINAL_PAIR_ACK_DROPPED %s %s %s\n", f.nonce, bridge.Attempt, ack.Digest)
			return
		}
	} else if f.mode == "loss" && !f.wrapStarted {
		fmt.Printf("STATION_BROWSER_PHYSICAL_TERMINAL_PAIR_REPLAYED %s %s %s\n", f.nonce, bridge.Attempt, ack.Digest)
	}
	f.complete(relayStationPairResponse(w, reply))
}

func (f *physicalTerminalFixture) auditPair(ctx context.Context, state stationrelay.PhysicalTerminalCustodyV6State,
	ack callbackPhysicalTerminalReceipt, raw []byte, beforeWrap bool) error {
	bridge, pickup := state.Anchor.Bridge, state.Anchor.Pickup
	a, b := state.Station.Receipt, state.Recipient.Receipt
	fingerprint := sha256.Sum256(f.report.Certificate[0])
	var exact bool
	err := f.audit.QueryRowContext(ctx, `SELECT
		(h.runtime_id,h.bridge_grant_id,h.switch_core,h.station_leg,h.recipient_leg,h.station_sequence,h.recipient_sequence,
		 h.station_raw_at,h.recipient_raw_at,h.station_observed_at,h.recipient_observed_at,h.bridge_sequence,h.bridge_commit_at,
		 h.pickup_event_id,h.pickup_revision,h.capture_until,encode(h.anchor_digest,'hex'),encode(h.station_digest,'hex'),
		 encode(h.recipient_digest,'hex'),h.canonical_body,encode(h.digest,'hex'),h.recorded_at)
		=($3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23,$24)
		AND h.reporter_role_oid=pg_catalog.to_regrole($25)::oid AND h.reporter_leaf_fingerprint=$26
		AND (SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_sequences q
		     WHERE (q.tenant_id,q.attempt_id,q.switch_core)=(h.tenant_id,h.attempt_id,h.switch_core)
		       AND (q.leg,q.native_sequence) IN ((h.station_leg,h.station_sequence),(h.recipient_leg,h.recipient_sequence)))=2
		AND r.state='connected' AND i.assigned_agent_id=r.agent_id
		AND (NOT $27::boolean OR (i.state='callback_active' AND i.revision=h.pickup_revision AND NOT EXISTS
		     (SELECT FROM v2_voice.callback_physical_terminal_pilot_wraps w WHERE (w.tenant_id,w.attempt_id)=(h.tenant_id,h.attempt_id))))
		FROM v2_voice.callback_physical_terminal_pilot_receipts h
		JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id)=(h.tenant_id,h.attempt_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
		WHERE (h.tenant_id,h.attempt_id)=($1,$2)`, bridge.Tenant, bridge.Attempt, bridge.Runtime, bridge.GrantID, bridge.SwitchCore,
		bridge.Station, bridge.Recipient, a.Terminal.Sequence, b.Terminal.Sequence, a.Terminal.RawAt, b.Terminal.RawAt, a.ObservedAt, b.ObservedAt,
		bridge.BridgeSequence, bridge.CommitAt, pickup.EventID, pickup.Revision, state.Anchor.CaptureUntil, state.AnchorDigest,
		state.Station.Digest, state.Recipient.Digest, raw, ack.Digest, ack.RecordedAt, f.reportRole, fingerprint[:], beforeWrap).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("independent physical terminal audit did not find the exact pair and connected assignment: %v", err)
	}
	return nil
}

func (f *physicalTerminalFixture) handleWrap(t *testing.T, w http.ResponseWriter, r *http.Request) {
	leaf := callbackStationVerifiedLeaf(r.TLS, callbackPhysicalTerminalWrapName)
	if leaf == nil || !bytes.Equal(leaf.Raw, f.wrap.Certificate[0]) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	bridge := f.sealed.Anchor.Bridge
	expected, err := json.Marshal(callbackPhysicalTerminalWrap{Tenant: bridge.Tenant, Attempt: bridge.Attempt, Runtime: bridge.Runtime,
		GrantID: bridge.GrantID, Digest: f.accepted.Digest})
	body, readErr := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	if !f.wrapStarted || f.wrapRequests != 0 || r.Method != http.MethodPost || err != nil || readErr != nil || !bytes.Equal(body, expected) {
		f.reject(t, w, errors.New("physical Wrap worker did not request the exact independently accepted terminal pair once"))
		return
	}
	f.wrapRequests++
	r.Body = io.NopCloser(bytes.NewReader(body))
	f.handler.ServeHTTP(w, r)
}

func (f *physicalTerminalFixture) await(t *testing.T, ctx context.Context) {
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
		t.Fatal("missing exact physical terminal pair acknowledgement")
	}
	f.mu.Lock()
	if f.wrapStarted || f.accepted.Outcome != "stored" {
		f.mu.Unlock()
		t.Fatal("physical Wrap was requested without its first committed and acknowledged terminal pair")
	}
	f.wrapStarted = true
	state, digest := f.sealed, f.accepted.Digest
	f.mu.Unlock()
	bridge := state.Anchor.Bridge
	input := callbackPhysicalTerminalWrap{Tenant: bridge.Tenant, Attempt: bridge.Attempt, Runtime: bridge.Runtime, GrantID: bridge.GrantID, Digest: digest}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if err := f.projectWrap(ctx, input); err != nil {
		t.Fatal(err)
	}
	revision := state.Anchor.Pickup.Revision + 1
	if err := f.auditWrap(ctx, state, digest, revision); err != nil {
		t.Fatal(err)
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_WRAP_VERIFIED %s %s %d\n", f.nonce, bridge.Attempt, revision)
}

func (f *physicalTerminalFixture) projectWrap(ctx context.Context, input callbackPhysicalTerminalWrap) error {
	client, err := voicewire.NewCallbackStationPrivateClient(f.wrap, f.roots)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+voicewire.ServerName+callbackPhysicalTerminalWrapPath, bytes.NewReader(body))
	if err != nil {
		return err
	}
	r.Header.Set("Content-Type", "application/json")
	r.GetBody = nil
	reply, err := client.Do(r)
	if err != nil {
		return err
	}
	defer reply.Body.Close()
	ack, err := io.ReadAll(io.LimitReader(reply.Body, 65))
	if err != nil || reply.StatusCode != http.StatusOK || string(ack) != "{\"outcome\":\"stored\"}\n" {
		return fmt.Errorf("physical Wrap worker received HTTP %d without an exact committed outcome: %v", reply.StatusCode, err)
	}
	return nil
}

func (f *physicalTerminalFixture) auditWrap(ctx context.Context, state stationrelay.PhysicalTerminalCustodyV6State, digest string, revision int64) error {
	bridge, pickup := state.Anchor.Bridge, state.Anchor.Pickup
	station, recipient := state.Station.Receipt.Terminal.RawAt, state.Recipient.Receipt.Terminal.RawAt
	later := station
	if recipient.After(station) {
		later = recipient
	}
	var exact bool
	err := f.audit.QueryRowContext(ctx, `SELECT (encode(w.receipt_digest,'hex'),w.interaction_id,w.revision,w.occurred_at,
		 h.station_raw_at,h.recipient_raw_at,h.pickup_event_id,h.pickup_revision)=($3,$4,$5,$6,$7,$8,$9,$10)
		AND (o.interaction_id,o.agent_id,o.revision,o.event_kind,o.occurred_at)=
		    (w.interaction_id,w.agent_id,w.revision,'interaction.callback_wrap_up',w.occurred_at)
		AND (i.state,i.assigned_agent_id,i.revision)=('callback_wrap_up',r.agent_id,w.revision)
		AND w.agent_id=r.agent_id AND r.state='connected' AND c.settled_at IS NULL
		AND (j.station_leg,j.recipient_leg)=(h.station_leg,h.recipient_leg)
		AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
		    j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
		AND (SELECT count(*) FROM v2_routing.outbox d WHERE (d.tenant_id,d.interaction_id)=(w.tenant_id,w.interaction_id)
		     AND d.revision>h.pickup_revision)=1
		FROM v2_voice.callback_physical_terminal_pilot_wraps w
		JOIN v2_voice.callback_physical_terminal_pilot_receipts h ON (h.tenant_id,h.attempt_id,h.digest)=(w.tenant_id,w.attempt_id,w.receipt_digest)
		JOIN v2_routing.outbox o ON (o.tenant_id,o.id)=(w.tenant_id,w.event_id)
		JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id)=(w.tenant_id,w.attempt_id,w.interaction_id)
		JOIN v2_voice.callback_station_claims c ON (c.tenant_id,c.attempt_id)=(w.tenant_id,w.attempt_id)
		JOIN v2_voice.callback_joined_attempts j ON (j.tenant_id,j.attempt_id)=(w.tenant_id,w.attempt_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(w.tenant_id,w.interaction_id)
		WHERE (w.tenant_id,w.attempt_id)=($1,$2)`, bridge.Tenant, bridge.Attempt, digest, pickup.InteractionID, revision, later,
		station, recipient, pickup.EventID, pickup.Revision).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("physical Wrap did not preserve original terminal clocks, a single event and held assignment: %v", err)
	}
	return nil
}
