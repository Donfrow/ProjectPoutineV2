//go:build callbackstationqa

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
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalConnectedBrokerFixtureMode = "V2_CALLBACK_PHYSICAL_CONNECTED_BROKER_QA"
	physicalConnectedBrokerPlanDir     = "/station-physical-connected-plan/input"
	physicalConnectedBrokerTLSDir      = "/station-physical-connected-tls/input"
	physicalConnectedBrokerSignerDir   = "/station-physical-connected-attestation/input"
	physicalConnectedEndFixtureMode    = "V2_CALLBACK_PHYSICAL_CONNECTED_END_QA"
)

type physicalConnectedEndPlan struct {
	Nonce            string    `json:"nonce"`
	SwitchCore       string    `json:"switchCore"`
	Runtime          string    `json:"runtime"`
	AdapterBoot      string    `json:"adapterBoot"`
	Attempt          string    `json:"attempt"`
	CapabilityDigest string    `json:"capabilityDigest"`
	Station          string    `json:"station"`
	Recipient        string    `json:"recipient"`
	BridgeGrant      string    `json:"bridgeGrant"`
	BridgeCommit     time.Time `json:"bridgeCommit"`
	LeaseID          string    `json:"leaseId"`
	ScopeDigest      string    `json:"scopeDigest"`
	SetupUntil       time.Time `json:"setupUntil"`
	ConnectedUntil   time.Time `json:"connectedUntil"`
}

type physicalConnectedBrokerPlan struct {
	Tenant               string    `json:"tenant"`
	Attempt              string    `json:"attempt"`
	Runtime              string    `json:"runtime"`
	Request              string    `json:"request"`
	SwitchCore           string    `json:"switchCore"`
	AdapterBoot          string    `json:"adapterBoot"`
	CapabilityDigest     string    `json:"capabilityDigest"`
	Station              string    `json:"station"`
	Recipient            string    `json:"recipient"`
	BridgeGrant          string    `json:"bridgeGrant"`
	BridgeCommit         time.Time `json:"bridgeCommit"`
	SetupUntil           time.Time `json:"setupUntil"`
	HardDeadline         time.Time `json:"hardDeadline"`
	AttestationPublicKey string    `json:"attestationPublicKey"`
}

type physicalConnectedBrokerFixture struct {
	mode, nonce, request    string
	role                    string
	audit                   *sql.DB
	browser                 *callbackBrowserLinkService
	slot                    *callbackBrowserLinkSlot
	handler                 http.Handler
	roots                   *x509.CertPool
	leaf                    tls.Certificate
	public                  ed25519.PublicKey
	mu                      sync.Mutex
	prepared                voicewire.CallbackPhysicalConnectedClaimRequest
	plan                    physicalConnectedBrokerPlan
	lease, scope            string
	connectedUntil, claimed time.Time
	dropped                 bool
	claimAcknowledged       bool
	replayArmed             bool
	requests                int
	confirmed               bool
	confirmationDigest      string
	verified                chan error
	finishOnce              sync.Once
}

func newPhysicalConnectedBrokerFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	trust browserLinkFixturePKI, pki stationServiceFixtureTLS, pickup *physicalPickupFixture,
	browser *callbackBrowserLinkService, mode, nonce string) *physicalConnectedBrokerFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	var seed [ed25519.SeedSize]byte
	if _, err := rand.Read(seed[:]); err != nil {
		t.Fatal("generate disposable broker attestation key")
	}
	key := ed25519.NewKeyFromSeed(seed[:])
	f := &physicalConnectedBrokerFixture{mode: mode, nonce: nonce, request: stationServiceFixtureUUID(t), audit: pickup.audit,
		browser: browser,
		roots:   trust.ca, leaf: trust.issue(voicewire.CallbackPhysicalConnectedBrokerName, x509.ExtKeyUsageClientAuth),
		public: key.Public().(ed25519.PublicKey), verified: make(chan error, 1)}
	clear(key)
	for _, dir := range []string{physicalConnectedBrokerTLSDir, physicalConnectedBrokerPlanDir, physicalConnectedBrokerSignerDir} {
		requireStationPairDir(t, dir, os.ModeSetgid|0o750)
	}
	writeStationPairPKI(t, physicalConnectedBrokerTLSDir, pki, f.leaf)
	writeStationPairFile(t, physicalConnectedBrokerSignerDir, "seed", []byte(hex.EncodeToString(seed[:])), 0o440)
	clear(seed[:])
	f.role = deliveryProjectionFixtureRole(config, callbackPhysicalConnectedBrokerRole)
	db := deliveryProjectionFixtureLogin(t, ctx, owner, config, f.role)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	f.handler = callbackPhysicalConnectedBrokerHandler(db, browser, f.role)
	return f
}

func (f *physicalConnectedBrokerFixture) bind(ctx context.Context, owner *sql.DB, scope voicewire.CallbackBrowserLinkScope, hard time.Time) error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	input := voicewire.CallbackPhysicalConnectedClaimRequest{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Request: f.request}
	if f.prepared.Valid() || !input.Valid() || !hard.After(time.Now()) {
		return errors.New("connected broker preparation escaped its original enrollment")
	}
	leaf := sha256.Sum256(f.leaf.Certificate[0])
	result, err := owner.ExecContext(ctx, `INSERT INTO v2_voice.callback_connected_broker_workers
		(tenant_id,attempt_id,runtime_id,request_id,role_oid,leaf,public_key,not_after)
		SELECT e.tenant_id,e.attempt_id,$3,$4,to_regrole($5)::oid,$6,$7,e.connected_limit
		FROM v2_voice.callback_physical_connected_enrollments e
		WHERE (e.tenant_id,e.attempt_id,e.connected_limit)=($1,$2,$8) AND e.enabled`,
		input.Tenant, input.Attempt, input.Runtime, input.Request, f.role, leaf[:], f.public, hard)
	if err != nil {
		return fmt.Errorf("prepare exact disposable connected broker registry: %w", err)
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		return fmt.Errorf("expected one registered connected broker: %d, %v", rows, err)
	}
	f.prepared = input
	return nil
}

func (f *physicalConnectedBrokerFixture) publish(ctx context.Context, pickup *physicalPickupFixture, setup time.Time) error {
	if f == nil {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	proof := pickup.receipts["native_bridge"].proof
	if f.plan.Request != "" || !f.prepared.Valid() || !proof.Valid() || proof.Tenant != f.prepared.Tenant || proof.Attempt != f.prepared.Attempt ||
		proof.Runtime != f.prepared.Runtime || proof.GrantID != pickup.bridge.GrantID || pickup.bridge.OriginalDeadline == nil ||
		!setup.After(time.Now()) || !proof.CommitAt.Before(setup) {
		return errors.New("connected broker has no current exact pickup and bridge")
	}
	plan := physicalConnectedBrokerPlan{Tenant: proof.Tenant, Attempt: proof.Attempt, Runtime: proof.Runtime, Request: f.prepared.Request,
		SwitchCore: proof.SwitchCore, AdapterBoot: proof.AdapterBoot, Station: proof.Station, Recipient: proof.Recipient,
		BridgeGrant: proof.GrantID, BridgeCommit: proof.CommitAt, SetupUntil: setup.UTC(), HardDeadline: pickup.bridge.OriginalDeadline.UTC(),
		AttestationPublicKey: hex.EncodeToString(f.public)}
	var exact bool
	brokerLeaf := sha256.Sum256(f.leaf.Certificate[0])
	err := f.audit.QueryRowContext(ctx, `SELECT encode(m.capability_digest,'hex'),m.lease_id,encode(m.scope_digest,'hex'),m.connected_until,
		(m.runtime_id,m.switch_core,m.adapter_boot,m.station_leg,m.recipient_leg,m.physical_grant_id,m.bridge_sequence,m.bridge_commit_at,m.setup_until)
		=($3,$4,$5,$6,$7,$8,$9,$10,$11) AND (p.event_id,p.revision,p.grant_id,p.bridge_sequence,p.commit_at)
		=(m.pickup_event_id,m.pickup_revision,m.physical_grant_id,m.bridge_sequence,m.bridge_commit_at)
		AND (w.runtime_id,w.request_id,w.not_after,w.public_key,w.role_oid,w.leaf)=(m.runtime_id,$12,$13,$14,to_regrole($15)::oid,$16)
		AND (r.state,i.state,i.revision)=('connected','callback_active',p.revision) AND r.deadline=$13
		AND m.connected_until>m.setup_until AND m.connected_until<=r.deadline
		AND NOT EXISTS(SELECT FROM v2_voice.callback_connected_broker_claims c WHERE (c.tenant_id,c.attempt_id)=(m.tenant_id,m.attempt_id))
		FROM v2_voice.callback_physical_connected_leases m
		JOIN v2_voice.callback_connected_broker_workers w ON (w.tenant_id,w.attempt_id)=(m.tenant_id,m.attempt_id)
		JOIN v2_voice.callback_physical_pickups p ON (p.tenant_id,p.attempt_id)=(m.tenant_id,m.attempt_id)
		JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id)=(m.tenant_id,m.attempt_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
		WHERE (m.tenant_id,m.attempt_id)=($1,$2)`, plan.Tenant, plan.Attempt, plan.Runtime, plan.SwitchCore, plan.AdapterBoot,
		plan.Station, plan.Recipient, plan.BridgeGrant, proof.BridgeSequence, plan.BridgeCommit, plan.SetupUntil, plan.Request, plan.HardDeadline,
		[]byte(f.public), f.role, brokerLeaf[:]).
		Scan(&plan.CapabilityDigest, &f.lease, &f.scope, &f.connectedUntil, &exact)
	if err != nil || !exact {
		return fmt.Errorf("independent connected broker plan readback: %t, %v", exact, err)
	}
	if f.mode == "native-ack-loss" {
		f.slot = f.browser.currentSlot()
		if f.slot == nil || f.slot.scope.Attempt != plan.Attempt || f.slot.scope.Runtime != plan.Runtime || f.slot.closed.Load() {
			return errors.New("connected broker plan did not retain the exact original browser slot")
		}
	}
	if err := publishPhysicalBridgeAuditFile(physicalConnectedBrokerPlanDir, "request.json", plan); err != nil {
		return fmt.Errorf("publish broker plan after pickup: %w", err)
	}
	f.plan = plan
	fmt.Printf("STATION_BROWSER_PHYSICAL_CONNECTED_PLAN %s %s %s\n", f.nonce, plan.Attempt, plan.Request)
	return nil
}

func (f *physicalConnectedBrokerFixture) verifyTLS(state tls.ConnectionState, fallback func(tls.ConnectionState) error) error {
	if f != nil {
		if leaf := callbackStationVerifiedLeaf(&state, voicewire.CallbackPhysicalConnectedBrokerName); leaf != nil {
			if bytes.Equal(leaf.Raw, f.leaf.Certificate[0]) {
				return nil
			}
			return errors.New("unexpected connected media broker leaf")
		}
	}
	return fallback(state)
}

func (f *physicalConnectedBrokerFixture) finish(err error) {
	f.finishOnce.Do(func() { f.verified <- err })
}

func (f *physicalConnectedBrokerFixture) trace(t *testing.T, ctx context.Context, fallback http.Handler) http.Handler {
	if f == nil {
		return fallback
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claim := r.URL.Path == voicewire.CallbackPhysicalConnectedClaimPath
		if !claim && r.URL.Path != voicewire.CallbackPhysicalConnectedConfirmPath {
			fallback.ServeHTTP(w, r)
			return
		}
		leaf := callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackPhysicalConnectedBrokerName)
		if leaf == nil || !bytes.Equal(leaf.Raw, f.leaf.Certificate[0]) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		reject := func(err error) { t.Error(err); f.finish(err); w.WriteHeader(http.StatusServiceUnavailable) }
		if f.plan.Request == "" {
			reject(errors.New("broker tried to use authority before the original pickup minted"))
			return
		}
		if f.mode == "native-ack-loss" && (!claim || (f.requests > 0 && !f.replayArmed)) {
			reject(errors.New("native acknowledgment loss must not confirm or replay before the final audit"))
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		reply := httptest.NewRecorder()
		f.handler.ServeHTTP(reply, r)
		if claim {
			var result voicewire.CallbackPhysicalConnectedClaimResponse
			expected, _ := json.Marshal(f.prepared)
			f.requests++
			if !bytes.Equal(expected, body) || reply.Code != http.StatusOK || !wirejson.Decode(reply.Body.Bytes(), &result) || !result.ValidFor(f.prepared) {
				reject(fmt.Errorf("broker claim did not acknowledge the exact scoped input: HTTP %d", reply.Code))
				return
			}
			claimed, confirmation, err := f.auditEffects(ctx)
			if err != nil || confirmation != "" || claimed.IsZero() {
				reject(fmt.Errorf("broker claim independent readback failed: %v", err))
				return
			}
			if f.requests == 1 {
				if result.Outcome != "stored" || result.LeaseID != f.lease || result.ScopeDigest != f.scope ||
					result.SwitchCore != f.plan.SwitchCore || result.AdapterBoot != f.plan.AdapterBoot || result.BridgeGrant != f.plan.BridgeGrant ||
					result.CapabilityDigest != f.plan.CapabilityDigest || result.Station != f.plan.Station || result.Recipient != f.plan.Recipient ||
					!result.BridgeCommit.Equal(f.plan.BridgeCommit) || !result.SetupUntil.Equal(f.plan.SetupUntil) ||
					!result.ConnectedUntil.Equal(f.connectedUntil) {
					reject(errors.New("first connected broker claim returned different native authority"))
					return
				}
				f.claimed = claimed
				if f.mode == "claim-loss" {
					conn, _, err := http.NewResponseController(w).Hijack()
					if err != nil {
						reject(fmt.Errorf("discard real connected broker reply before HTTP bytes: %w", err))
						return
					}
					if err := conn.Close(); err != nil {
						f.finish(err)
						return
					}
					f.dropped = true
					fmt.Printf("STATION_BROWSER_PHYSICAL_CONNECTED_CLAIM_ACK_DROPPED %s %s %s\n", f.nonce, f.prepared.Attempt, f.request)
					go f.exerciseClaimReplay(ctx, f.prepared)
					return
				}
			} else if f.requests != 2 || !(f.dropped || (f.replayArmed && f.claimAcknowledged)) ||
				!claimed.Equal(f.claimed) || reply.Body.String() != "{\"outcome\":\"replayed\"}\n" {
				reject(errors.New("connected broker claim did not replay one redacted stored claim"))
				return
			}
		} else {
			var confirmation voicewire.CallbackPhysicalConnectedConfirmation
			var ack voicewire.CallbackPhysicalConnectedConfirmationAck
			if f.mode != "live" || f.requests != 1 || f.confirmed || reply.Code != http.StatusOK || !wirejson.Decode(body, &confirmation) ||
				!wirejson.Decode(reply.Body.Bytes(), &ack) || ack.Outcome != "stored" || !confirmation.Verify(f.public) || !ack.Matches(confirmation) ||
				(voicewire.CallbackPhysicalConnectedClaimRequest{Tenant: confirmation.Tenant, Attempt: confirmation.Attempt,
					Runtime: confirmation.Runtime, Request: confirmation.Request}) != f.prepared ||
				confirmation.LeaseID != f.lease || confirmation.ScopeDigest != f.scope || !ack.RecordedAt.Before(f.plan.SetupUntil) {
				reject(fmt.Errorf("broker did not commit exactly one signed native confirmation: HTTP %d", reply.Code))
				return
			}
			claimed, digest, err := f.auditEffects(ctx)
			if err != nil || !claimed.Equal(f.claimed) || digest != ack.Digest {
				reject(fmt.Errorf("connected broker confirmation independent readback: %v", err))
				return
			}
			connected := struct {
				Attempt        string    `json:"attempt"`
				GrantID        string    `json:"grantId"`
				SetupUntil     time.Time `json:"setupUntil"`
				ConnectedUntil time.Time `json:"connectedUntil"`
			}{f.plan.Attempt, f.plan.BridgeGrant, f.plan.SetupUntil, f.connectedUntil.UTC()}
			if err := publishPhysicalBridgeAuditFile(physicalPickupAuditDir, "connected.json", connected); err != nil {
				reject(err)
				return
			}
			if os.Getenv(physicalConnectedEndFixtureMode) == "1" {
				end := physicalConnectedEndPlan{
					Nonce: f.nonce, SwitchCore: f.plan.SwitchCore, Runtime: f.plan.Runtime,
					AdapterBoot: f.plan.AdapterBoot, Attempt: f.plan.Attempt, CapabilityDigest: f.plan.CapabilityDigest,
					Station: f.plan.Station, Recipient: f.plan.Recipient, BridgeGrant: f.plan.BridgeGrant,
					BridgeCommit: f.plan.BridgeCommit, LeaseID: f.lease, ScopeDigest: f.scope,
					SetupUntil: f.plan.SetupUntil, ConnectedUntil: f.connectedUntil.UTC(),
				}
				if err := publishPhysicalBridgeAuditFile(physicalEndFixturePlan, "connected-end.json", end); err != nil {
					reject(err)
					return
				}
			}
			f.confirmed = true
			f.confirmationDigest = digest
		}
		if err := relayStationPairResponse(w, reply); err != nil {
			f.finish(err)
			return
		}
		if f.mode == "native-ack-loss" && f.requests == 1 {
			if err := http.NewResponseController(w).Flush(); err != nil {
				f.finish(fmt.Errorf("flush original broker TLS claim reply: %w", err))
				return
			}
			f.claimAcknowledged = true
			fmt.Printf("STATION_BROWSER_PHYSICAL_CONNECTED_CLAIM_ACK_DELIVERED %s %s %s\n", f.nonce, f.prepared.Attempt, f.request)
		}
		if f.confirmed {
			f.finish(nil)
		}
	})
}

func (f *physicalConnectedBrokerFixture) exerciseClaimReplay(ctx context.Context, input voicewire.CallbackPhysicalConnectedClaimRequest) {
	client, err := voicewire.NewCallbackStationPrivateClient(f.leaf, f.roots)
	if err != nil {
		f.finish(err)
		return
	}
	defer client.CloseIdleConnections()
	result, err := voicewire.RequestCallbackPhysicalConnectedClaim(ctx, client, input)
	if err != nil || result != (voicewire.CallbackPhysicalConnectedClaimResponse{Outcome: "replayed"}) {
		f.finish(fmt.Errorf("connected broker redacted replay on fresh mTLS request: %v", err))
		return
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_CONNECTED_CLAIM_REPLAY_VERIFIED %s %s %s\n", f.nonce, input.Attempt, input.Request)
	f.finish(nil)
}

func (f *physicalConnectedBrokerFixture) auditEffects(ctx context.Context) (time.Time, string, error) {
	var claimed time.Time
	var digest string
	var exact bool
	err := f.audit.QueryRowContext(ctx, `SELECT c.claimed_at,coalesce(encode(a.digest,'hex'),''),
		c.claimed_at>=m.minted_at AND c.claimed_at<m.setup_until AND
		(a.digest IS NULL OR (a.acknowledged_at>=c.claimed_at AND a.acknowledged_at<=a.recorded_at AND a.recorded_at<m.setup_until))
		AND (m.lease_id,encode(m.scope_digest,'hex'),m.connected_until)=($3,$4,$5)
		FROM v2_voice.callback_connected_broker_claims c
		JOIN v2_voice.callback_physical_connected_leases m ON (m.tenant_id,m.attempt_id)=(c.tenant_id,c.attempt_id)
		LEFT JOIN v2_voice.callback_connected_broker_confirmations a ON (a.tenant_id,a.attempt_id)=(c.tenant_id,c.attempt_id)
		WHERE (c.tenant_id,c.attempt_id)=($1,$2)`, f.prepared.Tenant, f.prepared.Attempt, f.lease, f.scope, f.connectedUntil).Scan(&claimed, &digest, &exact)
	if err == nil && !exact {
		err = errors.New("broker audit changed the original minted lease or bounded clocks")
	}
	return claimed, digest, err
}

func (f *physicalConnectedBrokerFixture) await(t *testing.T, ctx context.Context) {
	t.Helper()
	if f == nil {
		return
	}
	select {
	case err := <-f.verified:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("no independently audited physical connected broker result:", ctx.Err())
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	claimed, digest, err := f.auditEffects(ctx)
	live := f.mode == "live"
	wantRequests := 2
	if live {
		wantRequests = 1
	}
	if err != nil || !claimed.Equal(f.claimed) || (digest != "") != live || f.confirmed != live ||
		f.dropped != (f.mode == "claim-loss") || f.requests != wantRequests || f.claimAcknowledged != (f.mode == "native-ack-loss") {
		t.Fatalf("connected broker final authority count and scope did not match its case: %v", err)
	}
	if !live {
		if _, err := os.Lstat(physicalPickupAuditDir + "/connected.json"); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("unconfirmed connected broker published recipient media authority")
		}
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_CONNECTED_BROKER_VERIFIED %s %s %s\n", f.nonce, f.prepared.Attempt, f.mode)
}

func (f *physicalConnectedBrokerFixture) verifyFinalAuthority(t *testing.T, ctx context.Context, marker string) {
	t.Helper()
	if f == nil || f.mode != "live" {
		t.Fatal("connected teardown requires the original live broker fixture")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	claimed, digest, err := f.auditEffects(ctx)
	if err != nil || f.requests != 1 || !claimed.Equal(f.claimed) || digest == "" || digest != f.confirmationDigest {
		t.Fatalf("connected teardown changed the original lease, claim or confirmation: %v", err)
	}
	fmt.Printf("%s %s %s %d\n", marker, f.nonce, f.prepared.Attempt, f.connectedUntil.UnixMicro())
}

func (f *physicalConnectedBrokerFixture) verifyNativeAckLoss(t *testing.T, ctx context.Context, pickup *physicalPickupFixture) {
	t.Helper()
	f.mu.Lock()
	var expired bool
	err := f.audit.QueryRowContext(ctx, `SELECT clock_timestamp()>=setup_until AND
		(lease_id,encode(scope_digest,'hex'))=($3,$4)
		FROM v2_voice.callback_physical_connected_leases WHERE (tenant_id,attempt_id)=($1,$2)`,
		f.prepared.Tenant, f.prepared.Attempt, f.lease, f.scope).Scan(&expired)
	ready := err == nil && expired && f.requests == 1 && f.claimAcknowledged && !f.dropped && f.slot != nil
	if ready {
		f.slot.mu.Lock()
		ready = !f.slot.setupLive(time.Now()) && !f.slot.nativeConfirmed.Load() && !f.slot.ownerPresented &&
			!f.slot.adapterPresented && f.slot.connected.id == ""
		f.slot.mu.Unlock()
	}
	f.replayArmed = ready
	f.mu.Unlock()
	if !ready {
		t.Fatalf("native acknowledgment loss did not preserve the original claim and expire the unconfirmed browser slot: %v", err)
	}
	readLease := func() (string, error) {
		pickup.mu.Lock()
		defer pickup.mu.Unlock()
		return pickup.connected.readback(ctx, pickup)
	}
	original, err := readLease()
	if err != nil || original == "" {
		t.Fatalf("native acknowledgment loss did not retain the original connected lease before replay: %v", err)
	}
	f.exerciseClaimReplay(ctx, f.prepared)
	snapshot, err := readLease()
	if err != nil || snapshot != original {
		t.Fatalf("native acknowledgment loss replay changed the original immutable connected lease or pickup: %v", err)
	}
	f.await(t, ctx)
}
