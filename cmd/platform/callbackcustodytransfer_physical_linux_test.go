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
	"net/http"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalCustodyPlanDir    = "/station-terminal-plan"
	physicalCustodyProofDir   = "/station-custody-proof"
	physicalCustodyHandoffDir = "/station-recipient-handoff"
	physicalCustodyWitnessQA  = "v2_callback_physical_custody_witness"
)

type physicalCustodyPlan struct {
	Tenant       string    `json:"tenant"`
	Attempt      string    `json:"attempt"`
	Runtime      string    `json:"runtime"`
	Core         string    `json:"core"`
	Generation   string    `json:"generation"`
	Recipient    string    `json:"recipient"`
	Deadline     time.Time `json:"deadline"`
	CaptureUntil time.Time `json:"captureUntil"`
}

func (f *physicalCustodyFixture) handoff(t *testing.T, recipient *physicalRecipientFixture, event physicalRecipientHTTP) error {
	t.Helper()
	if f == nil || event.status != http.StatusOK {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if event.path == voicewire.CallbackStationParkCheckpointPath {
		var checkpoint voicewire.CallbackStationParkCheckpoint
		var ack voicewire.CallbackStationParkCheckpointResponse
		digest := sha256.Sum256(event.request)
		expected := recipient.parkScope
		if f.parkReady || !event.exactPeer(recipient.parkLeaf, voicewire.CallbackStationParkWitnessName) ||
			!wirejson.Decode(event.request, &checkpoint) || !checkpoint.Valid() ||
			!wirejson.Decode(event.response, &ack) || ack.Outcome != "stored" || ack.RecordedAt == nil ||
			ack.RecordedAt.Before(checkpoint.ObservedAt) || !ack.RecordedAt.Before(f.plan.Deadline) ||
			ack.Digest != hex.EncodeToString(digest[:]) || checkpoint.Tenant != expected.Tenant || checkpoint.Attempt != expected.Attempt ||
			checkpoint.Runtime != expected.Runtime || checkpoint.SwitchCore != expected.SwitchCore || checkpoint.AdapterBoot != expected.AdapterBoot ||
			checkpoint.ObservationID != expected.ObservationID || checkpoint.Challenge != expected.Challenge ||
			checkpoint.Leg == f.plan.Recipient {
			return errors.New("physical custody did not receive the original authenticated live P8 Park acknowledgement")
		}
		f.input.Checkpoint, f.input.ParkAck = checkpoint, ack
		f.parkReady = true
		writeStationPairFile(t, physicalCustodyHandoffDir, "digest", []byte(ack.Digest+"\n"), 0o440)
		return nil
	}
	expected := recipient.controllerScope
	want := voicewire.CallbackRecipientEligibilityRequest{Tenant: expected.Tenant, Attempt: expected.Attempt, Runtime: expected.Runtime,
		Request: expected.Request, Recipient: expected.Recipient, ParkDigest: f.input.ParkAck.Digest}
	request, err := json.Marshal(want)
	if err != nil || !f.parkReady || !event.exactPeer(recipient.eligibilityLeaf, voicewire.CallbackRecipientEligibilityName) ||
		!bytes.Equal(event.request, request) {
		return errors.New("physical custody did not receive the exact authenticated P8 eligibility request")
	}
	if string(event.response) == custodyReplayOnly {
		if !f.eligibilityReady {
			return errors.New("historical P8 outcome cannot provision physical custody")
		}
		return nil
	}
	if f.eligibilityReady || !wirejson.Decode(event.response, &f.input.Eligibility) || !f.input.Valid() ||
		!event.completedAt.Before(*f.input.Eligibility.ExpiresAt) {
		return errors.New("physical custody did not receive one current first P8 eligibility acknowledgement")
	}
	writeStationPairJSON(t, physicalCustodyPlanDir, "custody-p8.json", f.input, 0o440)
	f.eligibilityReady = true
	return nil
}

func (f *physicalCustodyFixture) trace(t *testing.T, base http.Handler) http.Handler {
	if f == nil {
		return base
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != voicewire.CallbackCustodyAttestationPath {
			base.ServeHTTP(w, r)
			return
		}
		event, reply := recordPhysicalRecipientHTTP(w, r, base)
		if reply == nil {
			return
		}
		select {
		case f.events <- event:
		default:
			t.Error("unexpected additional physical custody request")
		}
		_ = relayStationPairResponse(w, reply)
	})
}

type physicalCustodyFixture struct {
	mode       string
	leaf       tls.Certificate
	mu         sync.Mutex
	plan       physicalCustodyPlan
	supplement struct {
		ObservationID string `json:"observationId"`
		Challenge     string `json:"challenge"`
	}
	planDigest                  [sha256.Size]byte
	input                       voicewire.CallbackPhysicalCustodyInput
	parkReady, eligibilityReady bool
	events                      chan physicalRecipientHTTP
	transfer                    *physicalAdmissionFixture
}

func newPhysicalCustodyFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	app *application, trust browserLinkFixturePKI, mode string) *physicalCustodyFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	db := deliveryProjectionFixtureLogin(t, ctx, owner, config, physicalCustodyWitnessQA)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	service, err := newCallbackPhysicalCustodyWitnessService(ctx, db)
	if err != nil {
		t.Fatal("initialize physical custody witness authority:", err)
	}
	app.callbackCustodyTransfer = service
	return &physicalCustodyFixture{mode: mode, leaf: trust.issue(voicewire.CallbackPhysicalCustodyWitnessName, x509.ExtKeyUsageClientAuth),
		events: make(chan physicalRecipientHTTP, 2)}
}

func (f *physicalCustodyFixture) prepare(t *testing.T, ctx context.Context, owner *sql.DB, pki stationServiceFixtureTLS,
	recipient *physicalRecipientFixture, deadline time.Time, admission *physicalAdmissionFixture) {
	t.Helper()
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	scope := recipient.parkScope
	control := recipient.controllerScope
	f.plan = physicalCustodyPlan{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Core: scope.SwitchCore,
		Generation: scope.AdapterBoot, Recipient: control.Recipient, Deadline: deadline.UTC(), CaptureUntil: deadline.UTC().Add(20 * time.Second)}
	f.supplement.ObservationID = scope.ObservationID
	f.supplement.Challenge = scope.Challenge
	body, err := json.Marshal(f.plan)
	if err != nil {
		t.Fatal(err)
	}
	f.planDigest = sha256.Sum256(body)
	witness := sha256.Sum256(f.leaf.Certificate[0])
	transfer := sha256.Sum256([]byte(stationServiceFixtureUUID(t)))
	transferRole, source := custodyTransferQA, "physical-v1"
	var readyNonce, readyDigest any
	f.transfer = admission
	if admission != nil {
		admission.prepare(t, pki, f.plan, f.planDigest, f.supplement.Challenge, control.Request)
		transfer = sha256.Sum256(admission.leaf.Certificate[0])
		transferRole, source = physicalTransferRoleQA, physicalTransferClass
		readyNonce, readyDigest = admission.scope.ReadinessNonce, admission.readyDigest[:]
	}
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_custody_preparations
		(tenant_id,attempt_id,runtime_id,request_id,recipient_id,plan_digest,challenge,witness_leaf_fingerprint,
		 transfer_leaf_fingerprint,witness_role_oid,transfer_role_oid,proof_source,readiness_nonce,readiness_digest,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'v2_callback_physical_custody_witness'::regrole::oid,
		 pg_catalog.to_regrole($10)::oid,$11,$12,$13,true,clock_timestamp(),clock_timestamp()+interval '1 minute')`,
		control.Tenant, control.Attempt, control.Runtime, control.Request, control.Recipient, f.planDigest[:], f.supplement.Challenge,
		witness[:], transfer[:], transferRole, source, readyNonce, readyDigest)
	requireStationPairDir(t, physicalCustodyPlanDir, os.ModeSetgid|0o750)
	requireStationPairDir(t, physicalCustodyHandoffDir, os.ModeSetgid|0o750)
	writeStationPairPKI(t, physicalCustodyProofDir, pki, f.leaf)
	writeStationPairJSON(t, physicalCustodyPlanDir, "physical.json", f.supplement, 0o440)
	writeStationPairFile(t, physicalCustodyPlanDir, "scope.json", body, 0o440)
}

func (f *physicalCustodyFixture) proofSource() string {
	if f.transfer != nil {
		return physicalTransferClass
	}
	return "physical-v1"
}

func (f *physicalCustodyFixture) confirm(t *testing.T, ctx context.Context, owner *sql.DB, pair callbackStationServicePair) {
	t.Helper()
	if f == nil {
		return
	}
	f.mu.Lock()
	input, handoff := f.input, f.eligibilityReady
	f.mu.Unlock()
	if !handoff || !input.Valid() || input.Checkpoint.Leg != pair.Leg || input.Checkpoint.Sequence != pair.Park.Sequence ||
		!input.Checkpoint.RawAt.Equal(pair.Park.RawAt) || !input.Checkpoint.CommitAt.Equal(pair.CommitAt) {
		t.Fatal("physical custody did not bind the exact live P8 inputs to the independent native A-only pair")
	}
	if f.mode == "live" {
		var event physicalRecipientHTTP
		select {
		case event = <-f.events:
		case <-ctx.Done():
			t.Fatal("physical custody witness did not submit a durable report")
		}
		f.auditReport(t, ctx, owner, input, event)
	}
	f.assertFinal(t, ctx, owner)
}

func (f *physicalCustodyFixture) auditReport(t *testing.T, ctx context.Context, owner *sql.DB,
	p8 voicewire.CallbackPhysicalCustodyInput, event physicalRecipientHTTP) {
	t.Helper()
	var report voicewire.CallbackCustodyAttestation
	var ack voicewire.CallbackCustodyAttestationResponse
	digest := sha256.Sum256(event.request)
	if event.status != http.StatusOK || !event.exactPeer(f.leaf, voicewire.CallbackPhysicalCustodyWitnessName) ||
		!wirejson.Decode(event.request, &report) || !report.Valid() || !wirejson.Decode(event.response, &ack) ||
		ack.Outcome != "stored" || ack.Digest != hex.EncodeToString(digest[:]) || ack.RecordedAt == nil ||
		report.Tenant != f.plan.Tenant || report.Attempt != f.plan.Attempt || report.Runtime != f.plan.Runtime ||
		report.SwitchCore != f.plan.Core || report.AdapterBoot != f.plan.Generation || report.Recipient != f.plan.Recipient ||
		report.PlanDigest != hex.EncodeToString(f.planDigest[:]) || report.ObservationID != f.supplement.ObservationID ||
		report.Challenge != f.supplement.Challenge || report.Station != p8.Checkpoint.Leg || report.ParkSequence != p8.Checkpoint.Sequence ||
		!report.ParkRawAt.Equal(p8.Checkpoint.RawAt) || !report.ParkCommitAt.Equal(p8.Checkpoint.CommitAt) ||
		report.ParkDigest != p8.ParkAck.Digest || report.EligibilityID != p8.Eligibility.EligibilityID ||
		report.BoundAt.Before(*p8.ParkAck.RecordedAt) || report.BoundAt.After(event.receivedAt) ||
		ack.RecordedAt.Before(report.BoundAt) || !ack.RecordedAt.Before(report.BoundAt.Add(voicewire.CallbackCustodyAttestationTTL)) ||
		!ack.RecordedAt.Before(*p8.Eligibility.ExpiresAt) || ack.RecordedAt.After(event.completedAt) {
		t.Fatal("physical custody response did not preserve the exact timely native A, current P8 authority and verified witness")
	}
	var exact bool
	err := owner.QueryRowContext(ctx, `SELECT a.eligibility_id=$3 AND a.park_digest=decode($4,'hex')
		AND a.station_leg=$5 AND a.park_sequence=$6 AND a.park_raw_at=$7 AND a.park_commit_at=$8
		AND a.bound_at=$9 AND a.canonical_body=$10 AND a.digest=$11 AND a.recorded_at=$12
		AND a.recorded_at< a.expires_at AND a.expires_at<= $13 AND a.expires_at<= $14
		AND p.proof_source=$19 AND p.witness_role_oid='v2_callback_physical_custody_witness'::regrole::oid
		AND p.witness_leaf_fingerprint=$15 AND p.plan_digest=$16 AND p.challenge=$17 AND p.recipient_id=$18
		FROM v2_voice.callback_custody_attestations a JOIN v2_voice.callback_custody_preparations p USING (tenant_id,attempt_id)
		WHERE a.tenant_id=$1 AND a.attempt_id=$2`,
		report.Tenant, report.Attempt, report.EligibilityID, report.ParkDigest, report.Station, report.ParkSequence, report.ParkRawAt,
		report.ParkCommitAt, report.BoundAt, event.request, digest[:], *ack.RecordedAt, *p8.Eligibility.ExpiresAt,
		report.BoundAt.Add(voicewire.CallbackCustodyAttestationTTL), event.fingerprint[:], f.planDigest[:], f.supplement.Challenge,
		f.plan.Recipient, f.proofSource()).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("committed physical custody attestation did not match exact reported bytes, identities and deadlines:", err)
	}
}

func (f *physicalCustodyFixture) assertFinal(t *testing.T, ctx context.Context, owner *sql.DB) {
	t.Helper()
	if f == nil {
		return
	}
	want := 1
	if f.mode == "kill" {
		want = 0
	}
	wantTransfers := 0
	if f.transfer != nil {
		wantTransfers = 1
	}
	var attestations, transfers, legs int
	var prepared bool
	witness := sha256.Sum256(f.leaf.Certificate[0])
	err := owner.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM v2_voice.callback_custody_attestations WHERE tenant_id=$1 AND attempt_id=$2),
		(SELECT count(*) FROM v2_voice.callback_custody_transfers WHERE tenant_id=$1 AND attempt_id=$2),
		(SELECT count(*) FROM v2_voice.callback_custody_transfer_legs WHERE tenant_id=$1 AND attempt_id=$2),
		proof_source=$8 AND runtime_id=$3 AND recipient_id=$4 AND plan_digest=$5 AND challenge=$6
		AND witness_leaf_fingerprint=$7 AND witness_role_oid='v2_callback_physical_custody_witness'::regrole::oid
		FROM v2_voice.callback_custody_preparations WHERE tenant_id=$1 AND attempt_id=$2`,
		f.plan.Tenant, f.plan.Attempt, f.plan.Runtime, f.plan.Recipient, f.planDigest[:], f.supplement.Challenge,
		witness[:], f.proofSource()).Scan(&attestations, &transfers, &legs, &prepared)
	if err != nil || !prepared || attestations != want || transfers != wantTransfers || legs != 2*wantTransfers {
		t.Fatalf("physical custody scope valid=%t and %d reports, %d transfers, %d fenced legs, wanted %d/%d/%d: %v",
			prepared, attestations, transfers, legs, want, wantTransfers, 2*wantTransfers, err)
	}
	select {
	case <-f.events:
		t.Fatal("unexpected physical custody request after disposition or from the killed pair")
	default:
	}
}
