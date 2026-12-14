//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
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
	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalParkProofFixtureMode = "V2_CALLBACK_PHYSICAL_PARK_PROOF_QA"
	physicalParkTransportFixture = "V2_CALLBACK_PHYSICAL_PARK_TRANSPORT_QA"
	physicalParkProofPin         = "/station-recipient-park-pins/input/public-key"
	physicalParkProofPlanDir     = "/station-recipient-park-proof-plan/input"
	physicalParkProofTLSDir      = "/station-recipient-park-proof-tls/input"
)

type physicalParkProofFixtureEnvelope struct {
	Version       int             `json:"version"`
	Proof         json.RawMessage `json:"proof"`
	ProofDigest   string          `json:"proofDigest"`
	AnchorDigest  string          `json:"anchorDigest"`
	V4GrantDigest string          `json:"v4GrantDigest"`
}

type physicalParkProofFixtureACK struct {
	Outcome    string    `json:"outcome"`
	Digest     string    `json:"digest"`
	RecordedAt time.Time `json:"recordedAt"`
}

type physicalParkProofFixtureEvent struct {
	request []byte
	ack     physicalParkProofFixtureACK
	dropped bool
}

type physicalParkProofFixture struct {
	mode, nonce string
	role        string
	leaf        tls.Certificate
	transport   *callbackPhysicalParkTransport
	audit       *sql.DB
	handler     http.Handler
	mu          sync.Mutex
	scope       voicewire.CallbackPhysicalParkProofScope
	epoch       int64
	grant       voicewire.CallbackPhysicalTransferResponse
	first       *physicalParkProofFixtureEvent
	events      chan physicalParkProofFixtureEvent
	requests    int
	bridge      *physicalBridgeGrantFixture
}

func newPhysicalParkProofFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	trust browserLinkFixturePKI, mode, nonce string) *physicalParkProofFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	role := deliveryProjectionFixtureRole(config, callbackPhysicalParkProofRole)
	db := deliveryProjectionFixtureLogin(t, ctx, owner, config, role)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	handler := callbackPhysicalParkProofHandler(db, role)
	leaf := trust.issue(voicewire.CallbackPhysicalParkProofName, x509.ExtKeyUsageClientAuth)
	var transport *callbackPhysicalParkTransport
	if os.Getenv(physicalParkTransportFixture) != "" {
		if os.Getenv(physicalParkTransportFixture) != "1" || !deliveryProjectionFixtureRequested() ||
			mode != "loss" || role != parkLocalRole {
			t.Fatal("dedicated Park transport requires the exact independent local lost-response fixture")
		}
		tx, err := beginCallbackStationServiceTransaction(ctx, db, parkLocalRole)
		if err != nil {
			t.Fatal("authenticate the isolated Park receiver role:", err)
		}
		var ready bool
		err = tx.QueryRowContext(ctx, `SELECT v2_voice.callback_local_park_receiver_ready()
			AND has_function_privilege(current_user,'v2_voice.resolve_callback_physical_park_proof(bytea,uuid,uuid,uuid)','EXECUTE')
			AND has_function_privilege(current_user,'v2_voice.pilot_record_callback_physical_park_proof(bytea,bytea,bytea,bytea,bytea,smallint)','EXECUTE')`).Scan(&ready)
		_ = tx.Rollback()
		if err != nil || !ready {
			t.Fatal("verify the isolated Park receiver release and exact ACL:", err)
		}
		parkTrust := newBrowserLinkFixturePKI(t)
		leaf = parkTrust.issue(voicewire.CallbackPhysicalParkProofName, x509.ExtKeyUsageClientAuth)
		transport = &callbackPhysicalParkTransport{db: db, clientCA: parkTrust.issuer, leaf: sha256.Sum256(leaf.Certificate[0])}
		legacyCA := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: trust.issuer.Raw})
		if err := transport.addClientCA(trust.ca, legacyCA); err != nil {
			t.Fatal("add the distinct Park client trust root:", err)
		}
	}
	audit := stdlib.OpenDB(*config)
	audit.SetMaxOpenConns(1)
	audit.SetMaxIdleConns(1)
	t.Cleanup(func() { _ = audit.Close() })
	var auditLogin string
	if err := audit.QueryRowContext(ctx, `SELECT session_user`).Scan(&auditLogin); err != nil || auditLogin != "station_qa" {
		t.Fatal("private proof readback requires an independent disposable audit login")
	}
	return &physicalParkProofFixture{mode: mode, nonce: nonce, role: role, handler: handler, audit: audit,
		leaf: leaf, transport: transport, events: make(chan physicalParkProofFixtureEvent, 2)}
}

func (f *physicalParkProofFixture) prepare(t *testing.T, pki stationServiceFixtureTLS, transfer *physicalAdmissionFixture,
	native stationPairNative, epoch int64, setupPending bool) {
	t.Helper()
	if f == nil {
		return
	}
	pin := readPhysicalParkProofFixturePin(t)
	f.mu.Lock()
	defer f.mu.Unlock()
	scope := transfer.scope
	f.scope = voicewire.CallbackPhysicalParkProofScope{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime,
		SwitchCore: native.SwitchCore, AdapterBoot: native.AdapterBoot, Recipient: scope.Recipient, CapabilityDigest: native.TokenDigest,
		Nonce: scope.ReadinessNonce, ReceiptPublicKey: hex.EncodeToString(pin), OriginalDeadline: scope.Deadline}
	if !f.scope.Valid() {
		t.Fatal("reporter setup does not match the prepared custody transfer")
	}
	if f.transport != nil {
		f.transport.scope = callbackPhysicalEndScope{tenant: scope.Tenant, runtime: scope.Runtime}
		f.handler = f.transport.privateHandler(http.NotFoundHandler())
	}
	f.epoch = epoch
	writeStationPairPKI(t, physicalParkProofTLSDir, pki, f.leaf)
	requireStationPairDir(t, physicalParkProofPlanDir, os.ModeSetgid|0o750)
	if !setupPending {
		writeStationPairJSON(t, physicalParkProofPlanDir, "scope.json", f.scope, 0o440)
	}
	f.bridge.prepare(t, pki, f.scope, setupPending)
}

func (f *physicalParkProofFixture) publishConnectedScope(t *testing.T, setupUntil time.Time) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	// The reporter checks the bridge provision as soon as its own scope is visible.
	f.bridge.publishConnectedScope(t, setupUntil)
	writeStationPairJSON(t, physicalParkProofPlanDir, "scope.json", f.scope, 0o440)
}

func readPhysicalParkProofFixturePin(t *testing.T) []byte {
	t.Helper()
	fd, err := unix.Open(physicalParkProofPin, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal("open the protected switch's pinned Ed25519 public-key file:", err)
	}
	file := os.NewFile(uintptr(fd), "physical Park proof public pin")
	defer file.Close()
	var info unix.Stat_t
	var filesystem unix.Statfs_t
	if unix.Fstat(fd, &info) != nil || info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0440 || info.Nlink != 1 ||
		info.Uid != 65532 || info.Gid != 65532 || info.Size != 64 || unix.Fstatfs(fd, &filesystem) != nil ||
		filesystem.Flags&unix.ST_RDONLY == 0 {
		t.Fatal("public verifier pin is outside the private read-only switch setup boundary")
	}
	raw, err := io.ReadAll(io.LimitReader(file, 65))
	key, keyErr := hex.DecodeString(string(raw))
	if err != nil || keyErr != nil || len(key) != ed25519.PublicKeySize || hex.EncodeToString(key) != string(raw) ||
		bytes.Equal(key, make([]byte, ed25519.PublicKeySize)) {
		t.Fatal("native Ed25519 public pin is malformed")
	}
	return key
}

func (f *physicalParkProofFixture) verifyTLS(state tls.ConnectionState, fallback func(tls.ConnectionState) error) error {
	if f != nil {
		if f.transport != nil {
			if verified, belongs := f.transport.privateClient(&state); belongs {
				if !verified {
					return errors.New("dedicated Park transport rejected the client identity")
				}
				return nil
			}
		} else if callbackStationVerifiedLeaf(&state, voicewire.CallbackPhysicalParkProofName) != nil {
			return nil
		}
	}
	return fallback(state)
}

func (f *physicalParkProofFixture) prepareGrantedScope(ctx context.Context, owner *sql.DB, grant voicewire.CallbackPhysicalTransferResponse) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	scope := f.scope
	if f.grant.Outcome != "" || grant.Tenant != scope.Tenant || grant.Attempt != scope.Attempt || grant.Runtime != scope.Runtime ||
		grant.SwitchCore != scope.SwitchCore || grant.AdapterBoot != scope.AdapterBoot || grant.Recipient != scope.Recipient ||
		grant.ReadinessNonce != scope.Nonce || grant.OriginalDeadline == nil || !grant.OriginalDeadline.Equal(scope.OriginalDeadline) ||
		grant.ExecuteUntil == nil || !time.Now().Before(*grant.ExecuteUntil) || f.epoch <= 0 {
		return errors.New("proof preparation did not receive the first exact physical admission grant")
	}
	fingerprint := sha256.Sum256(f.leaf.Certificate[0])
	if _, err := owner.ExecContext(ctx, `INSERT INTO v2_voice.callback_physical_park_proof_preparations
		(tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,station_leg,recipient_leg,bound_epoch,proof_leaf_fingerprint,
		 proof_role_oid,native_public_key,proof_version,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,pg_catalog.to_regrole($10)::oid,decode($11,'hex'),1,
		 true,clock_timestamp(),$12)`, scope.Tenant, scope.Attempt, scope.Runtime, scope.SwitchCore, scope.AdapterBoot,
		grant.Station, grant.Recipient, f.epoch, fingerprint[:], f.role, scope.ReceiptPublicKey, scope.OriginalDeadline); err != nil {
		return fmt.Errorf("prepare one exact proof-only role after physical transfer commits: %w", err)
	}
	f.grant = grant
	return f.bridge.prepareGrantedScope(ctx, owner, grant)
}

func (f *physicalParkProofFixture) trace(t *testing.T, ctx context.Context, owner *sql.DB, base http.Handler) http.Handler {
	if f == nil {
		return base
	}
	if f.transport != nil {
		base = f.transport.privateHandler(base)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == voicewire.CallbackPhysicalCustodyTransferPath {
			// The existing transfer fixture and true handler complete first.
			// Keep the grant behind this recorder until its committed pair
			// has an exact independently registered proof preparation.
			reply := httptest.NewRecorder()
			base.ServeHTTP(reply, r)
			var grant voicewire.CallbackPhysicalTransferResponse
			if reply.Code == http.StatusOK && wirejson.Decode(reply.Body.Bytes(), &grant) && grant.Outcome == "stored" {
				if err := f.prepareGrantedScope(ctx, owner, grant); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
			}
			_ = relayStationPairResponse(w, reply)
			return
		}
		if r.URL.Path != voicewire.CallbackPhysicalParkProofPath {
			base.ServeHTTP(w, r)
			return
		}
		f.handleProof(t, ctx, w, r)
	})
}

func (f *physicalParkProofFixture) handleProof(t *testing.T, ctx context.Context, w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	reject := func(err error) {
		t.Error(err)
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	if f.mode == "preack" {
		reject(errors.New("proof reporter reached HTTP before the original writer acknowledgement"))
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, voicewire.MaxCallbackPhysicalParkProofBytes))
	if err != nil {
		reject(errors.New("proof fixture request exceeded its private body limit"))
		return
	}
	leaf := callbackStationVerifiedLeaf(r.TLS, voicewire.CallbackPhysicalParkProofName)
	if r.Method != http.MethodPost || leaf == nil || !bytes.Equal(leaf.Raw, f.leaf.Certificate[0]) || f.requests > 2 {
		reject(errors.New("proof intake received an unprepared caller or additional request"))
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	reply := httptest.NewRecorder()
	f.handler.ServeHTTP(reply, r)
	var ack physicalParkProofFixtureACK
	if reply.Code != http.StatusOK || !wirejson.Decode(reply.Body.Bytes(), &ack) {
		reject(fmt.Errorf("physical proof intake returned HTTP %d without an exact acknowledgement", reply.Code))
		return
	}
	answer, err := json.Marshal(ack)
	if err != nil || !bytes.Equal(reply.Body.Bytes(), append(answer, '\n')) {
		reject(errors.New("private proof acknowledgement leaked unexpected fields"))
		return
	}
	event := physicalParkProofFixtureEvent{request: raw, ack: ack}
	if err := f.auditProof(ctx, event); err != nil {
		reject(err)
		return
	}
	if f.first == nil {
		if ack.Outcome != "stored" {
			reject(errors.New("first physical proof did not return the commit outcome"))
			return
		}
		if err := f.bridge.recordProof(event); err != nil {
			reject(err)
			return
		}
		fmt.Printf("STATION_BROWSER_PHYSICAL_PARK_PROOF_COMMITTED %s %s %s\n", f.nonce, f.scope.Attempt, ack.Digest)
		if f.mode == "loss" {
			connection, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				reject(fmt.Errorf("drop the physical proof TLS response before its first byte: %w", err))
				return
			}
			_ = connection.Close()
			event.dropped = true
			fmt.Printf("STATION_BROWSER_PHYSICAL_PARK_PROOF_ACK_DROPPED %s %s %s\n", f.nonce, f.scope.Attempt, ack.Digest)
		}
		f.first = &event
	} else {
		if f.mode != "loss" || !f.first.dropped || ack.Outcome != "replayed" || !bytes.Equal(raw, f.first.request) ||
			ack.Digest != f.first.ack.Digest || !ack.RecordedAt.Equal(f.first.ack.RecordedAt) {
			reject(errors.New("replacement proof reporter did not replay the exact body and original outcome"))
			return
		}
		fmt.Printf("STATION_BROWSER_PHYSICAL_PARK_PROOF_REPLAY_VERIFIED %s %s %s\n", f.nonce, f.scope.Attempt, ack.Digest)
	}
	f.events <- event
	if !event.dropped {
		_ = relayStationPairResponse(w, reply)
	}
}

func (f *physicalParkProofFixture) auditProof(ctx context.Context, event physicalParkProofFixtureEvent) error {
	var envelope physicalParkProofFixtureEnvelope
	var proof stationrelay.RecipientAdmissionParkProof
	if !wirejson.Decode(event.request, &envelope) || envelope.Version != 1 || !wirejson.Decode(envelope.Proof, &proof) ||
		f.grant.Outcome != "stored" || f.grant.ExecuteUntil == nil {
		return errors.New("private physical proof did not use the exact V5 wire and original admission grant")
	}
	scope := f.scope
	expect := stationrelay.RecipientAdmissionScope{Nonce: scope.Nonce, SwitchCore: scope.SwitchCore, Runtime: scope.Runtime,
		AdapterBoot: scope.AdapterBoot, Attempt: scope.Attempt, CapabilityDigest: scope.CapabilityDigest, Station: f.grant.Station,
		Recipient: scope.Recipient, OriginalDeadline: scope.OriginalDeadline, EffectiveDeadline: *f.grant.ExecuteUntil,
		ReceiptPublicKey: scope.ReceiptPublicKey}
	grant, grantErr := json.Marshal(f.grant)
	whole, wholeErr := json.Marshal(envelope)
	body, bodyErr := json.Marshal(proof)
	digest, wholeDigest, grantDigest := sha256.Sum256(body), sha256.Sum256(event.request), sha256.Sum256(grant)
	if grantErr != nil || wholeErr != nil || bodyErr != nil || !bytes.Equal(whole, event.request) || !bytes.Equal(body, envelope.Proof) ||
		!proof.Verify(proof.StationPark, f.grant, expect) || envelope.ProofDigest != hex.EncodeToString(digest[:]) ||
		envelope.AnchorDigest != f.grant.CustodyDigest || envelope.V4GrantDigest != hex.EncodeToString(grantDigest[:]) ||
		event.ack.Digest != envelope.ProofDigest || event.ack.RecordedAt.Before(proof.ObservedAt) {
		return errors.New("physical proof changed the original pinned native receipt, V5 digest, V4 grant, or canonical body")
	}
	invite := proof.Admission
	var committed bool
	err := f.audit.QueryRowContext(ctx, `SELECT p.proof_version=1 AND p.native_public_key=decode($3,'hex')
		AND p.grant_digest=$4 AND p.anchor_digest=decode($5,'hex') AND p.envelope_digest=$6 AND p.digest=$7
		AND p.canonical_body=$8 AND p.recorded_at=$9
		AND (p.branch,p.cseq,p.kernel_rx_ns,p.native_sent_us,p.native_commit_us,p.wire_digest)=($10,$11,$12,$13,$14,decode($15,'hex'))
		AND (p.answer_sequence,p.answer_raw_at,p.park_sequence,p.park_raw_at,p.observed_at)=($16,$17,$18,$19,$20)
		AND (p.switch_core,p.station_leg,p.recipient_leg)=(g.switch_core,g.station_leg,g.recipient_leg)
		AND (a.park_sequence,a.park_raw_at,a.park_commit_at)=($21,$22,$23)
		AND r.state='reserved' AND i.state='callback_reserved' AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL
		AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL
		AND (SELECT count(*) FROM v2_voice.callback_physical_park_proof_sequences s
			WHERE (s.tenant_id,s.attempt_id,s.switch_core)=(p.tenant_id,p.attempt_id,p.switch_core)
			  AND s.sequence IN (p.answer_sequence,p.park_sequence))=2
		AND NOT EXISTS (SELECT FROM v2_routing.outbox o WHERE o.tenant_id=r.tenant_id AND o.interaction_id=i.id)
		FROM v2_voice.callback_physical_park_proofs p
		JOIN v2_voice.callback_custody_execution_grants g USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_custody_attestations a USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(r.tenant_id,r.interaction_id)
		WHERE p.tenant_id=$1 AND p.attempt_id=$2`, scope.Tenant, scope.Attempt, scope.ReceiptPublicKey, grantDigest[:],
		envelope.AnchorDigest, wholeDigest[:], digest[:], event.request, event.ack.RecordedAt, invite.Branch, invite.CSeq,
		invite.KernelRxNs, invite.NativeSentUs, invite.NativeCommitUs, invite.WireDigest,
		proof.Answer.Sequence, proof.Answer.RawAt, proof.RecipientPark.Sequence, proof.RecipientPark.RawAt, proof.ObservedAt,
		proof.StationPark.Park.Sequence, proof.StationPark.Park.RawAt, proof.StationPark.CommitAt).Scan(&committed)
	if err != nil || !committed {
		return fmt.Errorf("independent connection did not see the exact held physical proof committed before HTTP acknowledgement: %v", err)
	}
	return nil
}

func (f *physicalParkProofFixture) await(t *testing.T, ctx context.Context) {
	t.Helper()
	if f == nil || f.mode == "preack" {
		return
	}
	next := func() physicalParkProofFixtureEvent {
		t.Helper()
		select {
		case event := <-f.events:
			return event
		case <-ctx.Done():
			t.Fatal("missing physical proof intake event")
			return physicalParkProofFixtureEvent{}
		}
	}
	first := next()
	if first.ack.Outcome != "stored" || first.dropped != (f.mode == "loss") {
		t.Fatal("physical proof did not use the requested first acknowledgement path")
	}
	if f.mode == "loss" {
		replay := next()
		if replay.dropped || replay.ack.Outcome != "replayed" || replay.ack.Digest != first.ack.Digest ||
			!replay.ack.RecordedAt.Equal(first.ack.RecordedAt) || !bytes.Equal(replay.request, first.request) {
			t.Fatal("physical proof recovery did not preserve the exact original acknowledgement")
		}
	}
}

func (f *physicalParkProofFixture) assertFinal(t *testing.T, ctx context.Context, fixture stationServiceAttemptFixture) {
	t.Helper()
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	wantRequests, wantProofs := 1, 1
	if f.mode == "loss" {
		wantRequests = 2
	}
	if f.mode == "preack" {
		wantRequests, wantProofs = 0, 0
	}
	var proofs, sequences int
	err := f.audit.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM v2_voice.callback_physical_park_proofs WHERE tenant_id=$1 AND attempt_id=$2),
		(SELECT count(*) FROM v2_voice.callback_physical_park_proof_sequences WHERE tenant_id=$1 AND attempt_id=$2)`,
		fixture.tenant, fixture.attempt).Scan(&proofs, &sequences)
	if err != nil || proofs != wantProofs || sequences != 2*wantProofs || f.requests != wantRequests {
		t.Fatalf("physical proof requests, rows and sequence slots = %d/%d/%d, want %d/%d/%d: %v",
			f.requests, proofs, sequences, wantRequests, wantProofs, 2*wantProofs, err)
	}
	for _, relation := range []string{"callback_bridge_pilot_proofs", "callback_bridge_pilot_grants"} {
		var exists bool
		if err := f.audit.QueryRowContext(ctx, `SELECT to_regclass($1) IS NOT NULL`, "v2_voice."+relation).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			continue
		}
		var count int
		if err := f.audit.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.`+relation+` WHERE tenant_id=$1 AND attempt_id=$2`,
			fixture.tenant, fixture.attempt).Scan(&count); err != nil || count != 0 {
			t.Fatalf("physical proof produced an entry in %s: %d, %v", relation, count, err)
		}
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_PARK_PROOF_VERIFIED %s %s %s\n", f.nonce, fixture.attempt, f.mode)
	if f.transport != nil {
		fmt.Println("Dedicated Park mTLS replay verified with one proof and two native sequence slots")
	}
}
