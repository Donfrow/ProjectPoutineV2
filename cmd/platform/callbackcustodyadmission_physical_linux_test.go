//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	physicalTransferClass     = "physical-admission-v1"
	physicalTransferRoleQA    = "v2_callback_physical_custody_transfer"
	physicalTransferDir       = "/station-custody-transfer"
	physicalTransferSecretDir = "/station-custody-transfer-secret"
)

type physicalAdmissionFixture struct {
	mode, nonce      string
	recipientFixture bool
	leaf             tls.Certificate
	mu               sync.Mutex
	scope            voicewire.CallbackPhysicalTransferScope
	plan             physicalCustodyPlan
	readyDigest      [sha256.Size]byte
	readyProof       string
	transfers        chan physicalAdmissionEvent
	pairs            chan physicalRecipientHTTP
}

type physicalAdmissionEvent struct {
	physicalRecipientHTTP
	dropped bool
}

func newPhysicalAdmissionFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	app *application, trust browserLinkFixturePKI, mode, nonce string, recipientFixture bool) *physicalAdmissionFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	db := deliveryProjectionFixtureLogin(t, ctx, owner, config, physicalTransferRoleQA)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	service, err := newCallbackPhysicalCustodyTransferService(ctx, db)
	if err != nil {
		t.Fatal("initialize isolated physical transfer purpose:", err)
	}
	app.callbackCustodyTransfer.physicalTransfer = service.physicalTransfer
	return &physicalAdmissionFixture{mode: mode, nonce: nonce, recipientFixture: recipientFixture,
		leaf:      trust.issue(voicewire.CallbackPhysicalCustodyTransferName, x509.ExtKeyUsageClientAuth),
		transfers: make(chan physicalAdmissionEvent, 4), pairs: make(chan physicalRecipientHTTP, 2)}
}

func (f *physicalAdmissionFixture) prepare(t *testing.T, pki stationServiceFixtureTLS, plan physicalCustodyPlan,
	planDigest [sha256.Size]byte, challenge, request string) {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var proof [32]byte
	if _, err := rand.Read(proof[:]); err != nil {
		t.Fatal("generate isolated transfer readiness proof:", err)
	}
	f.readyDigest = sha256.Sum256(proof[:])
	f.readyProof = hex.EncodeToString(proof[:])
	f.plan = plan
	f.scope = voicewire.CallbackPhysicalTransferScope{Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime,
		Request: request, Recipient: plan.Recipient, ReadinessNonce: stationServiceFixtureUUID(t),
		PlanDigest: hex.EncodeToString(planDigest[:]), Challenge: challenge, Deadline: plan.Deadline}
	writeStationPairPKI(t, physicalTransferDir, pki, f.leaf)
	requireStationPairDir(t, physicalTransferSecretDir, os.ModeSetgid|0o750)
	writeStationPairJSON(t, physicalTransferSecretDir, "scope.json", f.scope, 0o440)
	writeStationPairJSON(t, physicalTransferSecretDir, "ready.json", voicewire.CallbackPhysicalTransferReadiness{
		ReadinessNonce: f.scope.ReadinessNonce, ReadinessProof: f.readyProof}, 0o440)
	writeStationPairJSON(t, physicalTransferDir, "scope.json", f.scope, 0o440)
	if f.recipientFixture {
		writeStationPairJSON(t, stationPairControl, "admission-stage.json", struct {
			Scope           voicewire.CallbackPhysicalTransferScope `json:"scope"`
			ReadinessDigest string                                  `json:"readinessDigest"`
		}{f.scope, hex.EncodeToString(f.readyDigest[:])}, 0o640)
	}
}

func (f *physicalAdmissionFixture) trace(t *testing.T, ctx context.Context, owner *sql.DB, base http.Handler) http.Handler {
	if f == nil {
		return base
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || (r.URL.Path != voicewire.CallbackPhysicalCustodyTransferPath && r.URL.Path != callbackStationServicePairPath) {
			base.ServeHTTP(w, r)
			return
		}
		event, reply := recordPhysicalRecipientHTTP(w, r, base)
		if reply == nil {
			return
		}
		if event.path == callbackStationServicePairPath {
			select {
			case f.pairs <- event:
			default:
				t.Error("too many legacy P3 requests in the physical transfer fixture")
			}
			_ = relayStationPairResponse(w, reply)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		var issued voicewire.CallbackPhysicalTransferResponse
		committed := event.status == http.StatusOK && wirejson.Decode(event.response, &issued) && issued.Outcome == "stored"
		dropped := false
		if committed {
			if err := f.auditFresh(ctx, owner, event, issued); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if f.recipientFixture {
				writeStationPairJSON(t, physicalCustodyPlanDir, "admission-test.json", struct {
					Attempt      string    `json:"attempt"`
					Station      string    `json:"station"`
					Recipient    string    `json:"recipient"`
					ExecuteUntil time.Time `json:"executeUntil"`
				}{issued.Attempt, issued.Station, issued.Recipient, *issued.ExecuteUntil}, 0o440)
			}
			fmt.Printf("STATION_BROWSER_CUSTODY_TRANSFER_COMMITTED %s %s %d\n", f.nonce, f.scope.Attempt, issued.ExecuteUntil.UnixMicro())
			if f.mode == "loss" {
				if !time.Now().Before(*issued.ExecuteUntil) {
					t.Error("physical transfer did not retain an executable window at the intended loss")
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Error("could not drop the physical transfer TLS acknowledgement:", err)
					return
				}
				_ = conn.Close()
				dropped = true
				fmt.Printf("STATION_BROWSER_CUSTODY_TRANSFER_ACK_DROPPED %s %s %d\n", f.nonce, f.scope.Attempt, issued.ExecuteUntil.UnixMicro())
			}
		}
		select {
		case f.transfers <- physicalAdmissionEvent{physicalRecipientHTTP: event, dropped: dropped}:
		default:
			t.Error("too many physical transfer requests in the disposable fixture")
		}
		if !dropped {
			_ = relayStationPairResponse(w, reply)
		}
	})
}

func (f *physicalAdmissionFixture) auditFresh(ctx context.Context, owner *sql.DB, event physicalRecipientHTTP,
	output voicewire.CallbackPhysicalTransferResponse) error {
	var request voicewire.CallbackPhysicalTransferRequest
	if !event.exactPeer(f.leaf, voicewire.CallbackPhysicalCustodyTransferName) || !wirejson.Decode(event.request, &request) ||
		!output.Matches(request) || request.Tenant != f.scope.Tenant || request.Attempt != f.scope.Attempt ||
		request.Runtime != f.scope.Runtime || request.Request != f.scope.Request || request.ReadinessNonce != f.scope.ReadinessNonce ||
		request.ReadinessProof != f.readyProof || output.ReadinessDigest != hex.EncodeToString(f.readyDigest[:]) ||
		output.Recipient != f.scope.Recipient || output.SwitchCore != f.plan.Core || output.AdapterBoot != f.plan.Generation ||
		!output.OriginalDeadline.Equal(f.scope.Deadline) ||
		!event.completedAt.Before(*output.ExecuteUntil) {
		return errors.New("first physical transfer response failed exact caller, scope or live execution-window checks")
	}
	requestJSON, requestErr := json.Marshal(request)
	responseJSON, responseErr := json.Marshal(output)
	if requestErr != nil || responseErr != nil || !bytes.Equal(event.request, requestJSON) ||
		!bytes.Equal(event.response, append(responseJSON, '\n')) {
		return errors.New("first physical transfer did not retain the exact canonical request and response")
	}
	var exact bool
	err := owner.QueryRowContext(ctx, `SELECT g.runtime_id=$3 AND g.request_id=$4 AND g.eligibility_id=$5
		AND g.switch_core=$6 AND g.adapter_boot=$7 AND g.station_leg=$8 AND g.recipient_leg=$9 AND g.custody_digest=decode($10,'hex')
		AND g.readiness_nonce=$11 AND g.readiness_digest=$12 AND g.original_deadline=$13 AND g.execute_until=$14
		AND p.proof_source='physical-admission-v1' AND p.transfer_leaf_fingerprint=$15
		AND p.transfer_role_oid='v2_callback_physical_custody_transfer'::regrole::oid
		AND p.readiness_nonce=g.readiness_nonce AND p.readiness_digest=g.readiness_digest
		AND g.execute_until=least(a.expires_at,e.expires_at,b.ready_until,g.original_deadline,p.not_after,r.not_after)
		AND clock_timestamp()<g.execute_until AND a.recorded_at<=g.granted_at AND g.granted_at=g2.transferred_at AND j.claimed_at=g.granted_at
		AND a.eligibility_id=g.eligibility_id AND a.station_leg=g.station_leg
		AND j.station_leg=g.station_leg AND j.recipient_leg=g.recipient_leg AND j.park_seq=a.park_sequence AND j.park_at=a.park_commit_at
		AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
			j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
		FROM v2_voice.callback_custody_execution_grants g
		JOIN v2_voice.callback_custody_preparations p USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_custody_attestations a USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_custody_transfers g2 USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_recipient_eligibilities e USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_recipient_eligibility_preparations r USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_browser_station_links b USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
		WHERE g.tenant_id=$1 AND g.attempt_id=$2 AND a.digest=g.custody_digest AND e.eligibility_id=g.eligibility_id`,
		output.Tenant, output.Attempt, output.Runtime, output.Request, output.EligibilityID, output.SwitchCore, output.AdapterBoot, output.Station,
		output.Recipient, output.CustodyDigest, output.ReadinessNonce, f.readyDigest[:], *output.OriginalDeadline, *output.ExecuteUntil,
		event.fingerprint[:]).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("first physical transfer did not commit the exact held join and immutable execution grant before acknowledgement: %v", err)
	}
	return nil
}

func (f *physicalAdmissionFixture) awaitCase(t *testing.T, ctx context.Context, owner *sql.DB, pki stationServiceFixtureTLS,
	committed stationPairCommitted, beforeTerminal func()) callbackStationServicePair {
	t.Helper()
	await := func(stage string) physicalAdmissionEvent {
		t.Helper()
		select {
		case event := <-f.transfers:
			return event
		case <-ctx.Done():
			t.Fatalf("physical transfer timed out waiting for %s", stage)
			return physicalAdmissionEvent{}
		}
	}
	first := await("first committed transfer")
	var issued voicewire.CallbackPhysicalTransferResponse
	if first.status != http.StatusOK || first.dropped != (f.mode == "loss") || !wirejson.Decode(first.response, &issued) ||
		issued.Outcome != "stored" || issued.ExecuteUntil == nil {
		t.Fatal("physical transfer did not commit the one exact first outcome with the required handling of its TLS response")
	}
	if beforeTerminal == nil {
		f.replayExpired(t, ctx, owner, pki, first.request, *issued.ExecuteUntil)
		replay := await("exact replay after native readiness is no longer usable")
		if replay.status != http.StatusOK || replay.dropped || !replay.exactPeer(f.leaf, voicewire.CallbackPhysicalCustodyTransferName) ||
			!bytes.Equal(replay.request, first.request) || string(replay.response) != custodyReplayOnly ||
			replay.receivedAt.Before(*issued.ExecuteUntil) || !replay.completedAt.Before(committed.Deadline) {
			t.Fatal("exact physical transfer replay disclosed more than the historical outcome")
		}
		fmt.Printf("STATION_BROWSER_CUSTODY_TRANSFER_REPLAY_VERIFIED %s %s\n", f.nonce, f.scope.Attempt)
	} else {
		// The connected check starts at pickup. The expiry probe above requires a still-reserved attempt.
		beforeTerminal()
	}
	var event physicalRecipientHTTP
	select {
	case event = <-f.pairs:
	case <-ctx.Done():
		t.Fatal("independent legacy P3 witness did not submit the exact A-only terminal pair")
	}
	var pair callbackStationServicePair
	if event.status != http.StatusForbidden || len(event.response) != 0 ||
		!event.exactPeer(pki.witness, callbackStationServiceWitnessName) || !wirejson.Decode(event.request, &pair) || !pair.Valid() ||
		pair.Tenant != committed.Tenant || pair.Attempt != committed.Attempt || pair.Runtime != committed.Runtime ||
		pair.SwitchCore != committed.SwitchCore || pair.AdapterBoot != committed.AdapterBoot || pair.ObservationID != committed.ObservationID ||
		pair.Leg != issued.Station || pair.Leg == issued.Recipient || pair.Terminal.RawAt.Before(committed.IssuedAt) ||
		pair.Terminal.RawAt.After(event.receivedAt) {
		t.Fatal("actual legacy P3 receiver did not deny the exact independent native A-only terminal under transferred custody")
	}
	fmt.Printf("STATION_BROWSER_CUSTODY_OLD_P3_DENIED %s %s %s %d %d\n", f.nonce, f.scope.Attempt, pair.Leg,
		pair.Terminal.Sequence, pair.Terminal.RawAt.UnixMicro())
	return pair
}

func (f *physicalAdmissionFixture) replayExpired(t *testing.T, ctx context.Context, owner *sql.DB, pki stationServiceFixtureTLS,
	original []byte, cutoff time.Time) {
	t.Helper()
	var request voicewire.CallbackPhysicalTransferRequest
	if !wirejson.Decode(original, &request) {
		t.Fatal("could not decode the original physical transfer for exact trusted replay")
	}
	client, err := voicewire.NewCallbackStationPrivateClient(f.leaf, pki.root)
	if err != nil {
		t.Fatal("could not initialize the trusted scratch replay client")
	}
	defer client.CloseIdleConnections()
	for {
		var elapsed, open bool
		err := owner.QueryRowContext(ctx, `WITH sample AS MATERIALIZED (SELECT clock_timestamp() AS now)
			SELECT sample.now>=g.execute_until,sample.now<least(g.original_deadline,p.not_after)
			AND sample.now>=p.not_before AND p.enabled AND r.state='reserved' AND r.deadline=g.original_deadline
			FROM sample,v2_voice.callback_custody_execution_grants g
			JOIN v2_voice.callback_custody_preparations p USING (tenant_id,attempt_id)
			JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
			WHERE g.tenant_id=$1 AND g.attempt_id=$2 AND g.execute_until=$3`,
			f.scope.Tenant, f.scope.Attempt, cutoff).Scan(&elapsed, &open)
		if err != nil || !open {
			t.Fatal("could not isolate physical transfer expiry while the original held reservation and actor lease were current:", err)
		}
		if elapsed {
			break
		}
		waitStationPairTick(t, ctx, "the immutable physical transfer window to elapse")
	}
	replayCtx, stop := context.WithDeadline(ctx, f.scope.Deadline)
	defer stop()
	reply, err := voicewire.RequestPhysicalCallbackCustodyTransfer(replayCtx, client, request)
	if err != nil && replayCtx.Err() == nil {
		reply, err = voicewire.RequestPhysicalCallbackCustodyTransfer(replayCtx, client, request)
	}
	if err != nil || reply != (voicewire.CallbackPhysicalTransferResponse{Outcome: "replayed"}) {
		t.Fatal("trusted scratch mTLS replay did not receive the exact historical outcome")
	}
}

func (f *physicalAdmissionFixture) assertFinal(t *testing.T, ctx context.Context, owner *sql.DB, attempt stationServiceAttemptFixture) {
	t.Helper()
	if f == nil {
		return
	}
	requireStationServicePairCount(t, ctx, owner, attempt, 0)
	assertStationServiceFixtureCapacity(t, ctx, owner, attempt, true)
	var held bool
	err := owner.QueryRowContext(ctx, `SELECT j.station_leg=g.station_leg AND j.recipient_leg=g.recipient_leg AND j.claimed_at=g.granted_at
		AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
			j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
		AND (SELECT count(*) FROM v2_voice.callback_custody_transfer_legs l
			WHERE l.tenant_id=g.tenant_id AND l.attempt_id=g.attempt_id AND l.switch_core=g.switch_core
			AND l.leg IN (g.station_leg,g.recipient_leg))=2
		FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_custody_execution_grants g USING (tenant_id,attempt_id)
		WHERE g.tenant_id=$1 AND g.attempt_id=$2`, attempt.tenant, attempt.attempt).Scan(&held)
	if err != nil || !held {
		t.Fatal("durable physical transfer did not retain the original capacity and two untouched joined legs:", err)
	}
	select {
	case <-f.transfers:
		t.Fatal("unexpected additional physical transfer request")
	case <-f.pairs:
		t.Fatal("unexpected additional legacy P3 request")
	default:
	}
}
