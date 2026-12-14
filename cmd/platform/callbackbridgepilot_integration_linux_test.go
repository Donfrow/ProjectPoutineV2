//go:build callbackstationqa

package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/voicewire"
)

type bridgePilotFixture struct {
	*custodyTransferFixture
	proofLeaf, grantLeaf tls.Certificate
	proofDB, grantDB     *sql.DB
	handler              http.Handler
	proof                voicewire.CallbackBridgePilotProof
	grant                voicewire.CallbackBridgePilotGrantRequest
	expires              time.Time
}

func newBridgePilotFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig) *bridgePilotFixture {
	t.Helper()
	base := newRecipientEligibilityFixture(t, ctx, owner, config, "v2_callback_park_witness", "v2_callback_recipient_eligibility",
		voicewire.CallbackStationParkWitnessName, voicewire.CallbackRecipientEligibilityName)
	base.private.Close()
	f := &bridgePilotFixture{custodyTransferFixture: &custodyTransferFixture{recipientEligibilityFixture: base}}
	f.proofDB = stationServiceFixtureLogin(t, ctx, owner, config, callbackBridgePilotProofRole)
	f.grantDB = stationServiceFixtureLogin(t, ctx, owner, config, callbackBridgePilotGrantRole)
	f.proofLeaf = f.pki.issue(voicewire.CallbackBridgePilotProofName, x509.ExtKeyUsageClientAuth)
	f.grantLeaf = f.pki.issue(voicewire.CallbackBridgePilotGrantName, x509.ExtKeyUsageClientAuth)
	f.witnessLeaf = f.pki.issue(voicewire.CallbackPhysicalCustodyWitnessName, x509.ExtKeyUsageClientAuth)
	f.transferLeaf = f.pki.issue(voicewire.CallbackPhysicalCustodyTransferName, x509.ExtKeyUsageClientAuth)
	witnessDB := stationServiceFixtureLogin(t, ctx, owner, config, callbackPhysicalCustodyWitnessRole)
	transferDB := stationServiceFixtureLogin(t, ctx, owner, config, physicalTransferRoleQA)
	witness, err := newCallbackPhysicalCustodyWitnessService(ctx, witnessDB)
	if err != nil {
		t.Fatal(err)
	}
	transfer, err := newCallbackPhysicalCustodyTransferService(ctx, transferDB)
	if err != nil {
		t.Fatal(err)
	}
	witness.physicalTransfer = transfer.physicalTransfer
	f.app.callbackCustodyTransfer = witness
	bridge, err := newCallbackBridgePilotService(ctx, f.proofDB, f.grantDB)
	if err != nil {
		t.Fatal("initialize separate scratch bridge purposes:", err)
	}
	f.handler = bridge.privateHandler(f.app.privateVoiceHandler(http.NotFoundHandler()))
	f.startTLS(f.handler)
	f.stageBridgePredecessor()
	return f
}

func (f *bridgePilotFixture) startTLS(handler http.Handler) {
	f.t.Helper()
	f.private = startBrowserLinkFixturePrivate(f.t, f.pki, handler, func(state tls.ConnectionState) error {
		for _, name := range []string{voicewire.CallbackBridgePilotProofName, voicewire.CallbackBridgePilotGrantName} {
			if callbackStationVerifiedLeaf(&state, name) != nil {
				return nil
			}
		}
		return f.app.verifyPrivateVoiceTLS(state)
	}, f.lost)
}

func (f *bridgePilotFixture) stageBridgePredecessor() {
	t, ctx, owner := f.t, f.ctx, f.owner
	t.Helper()
	f.park, f.p8Request = f.prepareRecipient()
	plan := sha256.Sum256([]byte("bridge scratch custody " + stationServiceFixtureUUID(t)))
	witness, transfer := sha256.Sum256(f.witnessLeaf.Certificate[0]), sha256.Sum256(f.transferLeaf.Certificate[0])
	var readiness [32]byte
	if _, err := rand.Read(readiness[:]); err != nil {
		t.Fatal(err)
	}
	readinessHash := sha256.Sum256(readiness[:])
	nonce := stationServiceFixtureUUID(t)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_custody_preparations
		(tenant_id,attempt_id,runtime_id,request_id,recipient_id,plan_digest,challenge,witness_leaf_fingerprint,
		 transfer_leaf_fingerprint,witness_role_oid,transfer_role_oid,proof_source,readiness_nonce,readiness_digest,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,pg_catalog.to_regrole($10)::oid,pg_catalog.to_regrole($11)::oid,
		 'physical-admission-v1',$12,$13,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute')`,
		f.p8Request.Tenant, f.p8Request.Attempt, f.p8Request.Runtime, f.p8Request.Request, f.p8Request.Recipient,
		plan[:], f.park.Challenge, witness[:], transfer[:], callbackPhysicalCustodyWitnessRole, physicalTransferRoleQA, nonce, readinessHash[:])
	f.attestation = voicewire.CallbackCustodyAttestation{Tenant: f.p8Request.Tenant, Attempt: f.p8Request.Attempt, Runtime: f.p8Request.Runtime,
		SwitchCore: f.park.SwitchCore, AdapterBoot: f.park.AdapterBoot, ObservationID: f.park.ObservationID, Station: f.park.Leg,
		Recipient: f.p8Request.Recipient, ParkSequence: f.park.Sequence, ParkRawAt: f.park.RawAt, ParkCommitAt: f.park.CommitAt,
		PlanDigest: hex.EncodeToString(plan[:]), Challenge: f.park.Challenge}
	f.stageEligibility()
	f.attest()
	input := voicewire.CallbackPhysicalTransferRequest{Tenant: f.transfer.Tenant, Attempt: f.transfer.Attempt,
		Runtime: f.transfer.Runtime, Request: f.transfer.Request, EligibilityID: f.transfer.EligibilityID,
		CustodyDigest: f.transfer.CustodyDigest, ReadinessNonce: nonce, ReadinessProof: hex.EncodeToString(readiness[:])}
	var predecessor voicewire.CallbackPhysicalTransferResponse
	raw := f.privatePost(f.transferLeaf, voicewire.CallbackPhysicalCustodyTransferPath, input, http.StatusOK)
	if json.Unmarshal(raw, &predecessor) != nil || predecessor.Outcome != "stored" || predecessor.OriginalDeadline == nil ||
		predecessor.ExecuteUntil == nil || !predecessor.OriginalDeadline.Equal(f.station.deadline) ||
		predecessor.Station != f.park.Leg || predecessor.Recipient != f.attestation.Recipient {
		t.Fatal("fixture did not create the exact held predecessor admission grant through mTLS")
	}
	var grantedAt, admitUntil time.Time
	if err := owner.QueryRowContext(ctx, `SELECT granted_at,execute_until FROM v2_voice.callback_custody_execution_grants
		WHERE tenant_id=$1 AND attempt_id=$2`, f.station.tenant, f.station.attempt).Scan(&grantedAt, &admitUntil); err != nil ||
		!admitUntil.Equal(*predecessor.ExecuteUntil) {
		t.Fatal("read exact original predecessor clock:", err)
	}
	admitted := stationServiceFixtureClock(t, ctx, owner)
	if admitted.Before(grantedAt) || !admitted.Before(admitUntil) {
		t.Fatal("synthetic recipient admission missed its actual predecessor cutoff")
	}
	request := stationServiceFixtureUUID(t)
	proofHash, grantHash := sha256.Sum256(f.proofLeaf.Certificate[0]), sha256.Sum256(f.grantLeaf.Certificate[0])
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_bridge_pilot_preparations
		(tenant_id,attempt_id,runtime_id,request_id,proof_leaf_fingerprint,grant_leaf_fingerprint,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute')`,
		f.station.tenant, f.station.attempt, f.station.runtime, request, proofHash[:], grantHash[:])
	wire := sha256.Sum256([]byte("synthetic SIP transaction " + request))
	f.proof = voicewire.CallbackBridgePilotProof{Tenant: f.station.tenant, Attempt: f.station.attempt, Runtime: f.station.runtime,
		SwitchCore: f.park.SwitchCore, AdapterBoot: f.park.AdapterBoot, Station: f.park.Leg, Recipient: f.attestation.Recipient,
		CustodyDigest: predecessor.CustodyDigest, Request: request, Branch: "z9hG4bK" + request, CSeq: 7,
		WireDigest: hex.EncodeToString(wire[:]), ReceivedAt: grantedAt.UTC(), AdmittedAt: admitted,
		AnswerSequence: f.park.Sequence + 1, AnswerRawAt: admitted, ParkSequence: f.park.Sequence + 2, ParkRawAt: admitted.Add(time.Microsecond)}
	f.grant = voicewire.CallbackBridgePilotGrantRequest{Tenant: f.station.tenant, Attempt: f.station.attempt, Runtime: f.station.runtime, Request: request}
	f.sampleProof()
	f.assertHeld(0, 0)
}

func (f *bridgePilotFixture) sampleProof() []byte {
	f.t.Helper()
	f.proof.ObservedAt = stationServiceFixtureClock(f.t, f.ctx, f.owner)
	body, err := json.Marshal(f.proof)
	if err != nil || !f.proof.Valid() {
		f.t.Fatal("invalid synthetic bridge proof:", err)
	}
	digest := sha256.Sum256(body)
	f.grant.ProofDigest = hex.EncodeToString(digest[:])
	return body
}

func (f *bridgePilotFixture) storeProof() voicewire.CallbackBridgePilotProofResponse {
	f.t.Helper()
	body := f.sampleProof()
	var output voicewire.CallbackBridgePilotProofResponse
	raw := f.privatePost(f.proofLeaf, voicewire.CallbackBridgePilotProofPath, f.proof, http.StatusOK)
	if json.Unmarshal(raw, &output) != nil || output.Outcome != "stored" || output.RecordedAt == nil ||
		output.RecordedAt.Before(f.proof.ObservedAt) || output.Digest != f.grant.ProofDigest {
		f.t.Fatal("private witness did not store its exact synthetic proof")
	}
	digest := sha256.Sum256(body)
	var exact bool
	if err := f.owner.QueryRowContext(f.ctx, `SELECT canonical_body=$3 AND digest=$4 AND recorded_at=$5
		AND (received_at,admitted_at,answer_raw_at,park_raw_at,observed_at)=($6,$7,$8,$9,$10),expires_at
		FROM v2_voice.callback_bridge_pilot_proofs WHERE tenant_id=$1 AND attempt_id=$2`,
		f.station.tenant, f.station.attempt, body, digest[:], *output.RecordedAt,
		f.proof.ReceivedAt, f.proof.AdmittedAt, f.proof.AnswerRawAt, f.proof.ParkRawAt, f.proof.ObservedAt).Scan(&exact, &f.expires); err != nil ||
		!exact || !f.expires.After(*output.RecordedAt) || f.expires.After(f.proof.ObservedAt.Add(time.Second)) {
		f.t.Fatal("bridge proof did not preserve exact clocks and its short original window:", err)
	}
	return output
}

func (f *bridgePilotFixture) assertHeld(proofs, grants int) {
	f.t.Helper()
	f.countRows("callback_bridge_pilot_proofs", proofs)
	f.countRows("callback_bridge_pilot_sequences", 2*proofs)
	f.countRows("callback_bridge_pilot_grants", grants)
	f.countRows("callback_custody_execution_grants", 1)
	var held bool
	if err := f.owner.QueryRowContext(f.ctx, `SELECT g.station_leg=j.station_leg AND g.recipient_leg=j.recipient_leg
		AND j.bridge_claimed_at IS NULL AND j.bridge_seq IS NULL AND j.bridge_at IS NULL
		AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL AND j.finalized_at IS NULL
		FROM v2_voice.callback_custody_execution_grants g JOIN v2_voice.callback_joined_attempts j USING (tenant_id,attempt_id)
		WHERE g.tenant_id=$1 AND g.attempt_id=$2`, f.station.tenant, f.station.attempt).Scan(&held); err != nil || !held {
		f.t.Fatal("scratch bridge authority changed the held joined lifecycle:", err)
	}
	assertStationServiceFixtureCapacity(f.t, f.ctx, f.owner, f.station, true)
}

func (f *bridgePilotFixture) firstGrantMatches(body []byte) bool {
	var result voicewire.CallbackBridgePilotGrantResponse
	if json.Unmarshal(body, &result) != nil || !result.Matches(f.grant) ||
		result.SwitchCore != f.proof.SwitchCore || result.AdapterBoot != f.proof.AdapterBoot ||
		result.Station != f.proof.Station || result.Recipient != f.proof.Recipient ||
		!result.OriginalDeadline.Equal(f.station.deadline) || !result.ExecuteUntil.Equal(f.expires) {
		return false
	}
	digest, _ := f.grant.Digest()
	var exact bool
	err := f.owner.QueryRowContext(f.ctx, `SELECT g.grant_id=$3 AND g.runtime_id=$4 AND g.request_id=$5
		AND g.switch_core=$6 AND g.adapter_boot=$7 AND g.station_leg=$8 AND g.recipient_leg=$9
		AND g.proof_digest=$10 AND g.original_deadline=$11 AND g.execute_until=$12
		AND g.granted_at>=p.recorded_at AND g.granted_at<g.execute_until
		FROM v2_voice.callback_bridge_pilot_grants g JOIN v2_voice.callback_bridge_pilot_proofs p USING (tenant_id,attempt_id)
		WHERE g.tenant_id=$1 AND g.attempt_id=$2`, f.station.tenant, f.station.attempt, result.GrantID, result.Runtime, result.Request,
		result.SwitchCore, result.AdapterBoot, result.Station, result.Recipient, digest[:], *result.OriginalDeadline, *result.ExecuteUntil).Scan(&exact)
	return err == nil && exact
}

func (f *bridgePilotFixture) denied(cert tls.Certificate, path string, input any, status int) {
	f.t.Helper()
	if raw := f.privatePost(cert, path, input, status); len(raw) != 0 {
		f.t.Fatal("denied bridge request disclosed metadata")
	}
}

func (f *bridgePilotFixture) awaitCutoff() {
	f.t.Helper()
	stationServiceFixtureExec(f.t, f.ctx, f.owner, `SELECT pg_sleep(greatest(0,extract(epoch FROM $1::timestamptz-clock_timestamp()))+0.015)`, f.expires)
	now := stationServiceFixtureClock(f.t, f.ctx, f.owner)
	if now.Before(f.expires) || !now.Before(f.browserReady) || !now.Before(f.station.deadline) {
		f.t.Fatal("short proof cutoff could not be isolated from the original station and browser windows")
	}
}

func (f *bridgePilotFixture) assertReplay() {
	f.t.Helper()
	if string(f.privatePost(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant, http.StatusOK)) != custodyReplayOnly {
		f.t.Fatal("exact grant replay disclosed more than its historical outcome")
	}
	f.assertHeld(1, 1)
}

func (f *bridgePilotFixture) assertDedicatedLogins() {
	f.t.Helper()
	for _, db := range []*sql.DB{f.proofDB, f.grantDB} {
		for _, table := range []string{"callback_bridge_pilot_preparations", "callback_bridge_pilot_proofs", "callback_bridge_pilot_grants", "callback_bridge_pilot_sequences"} {
			var denied *pgconn.PgError
			if _, err := db.ExecContext(f.ctx, "SELECT * FROM v2_voice."+table+" LIMIT 0"); !errors.As(err, &denied) || denied.Code != "42501" {
				f.t.Fatalf("bridge SQL login gained direct %s access: %v", table, err)
			}
		}
	}
}

func (f *bridgePilotFixture) qualifyGrantFailureAndLoss() {
	t, ctx, owner := f.t, f.ctx, f.owner
	t.Helper()
	stationServiceFixtureExec(t, ctx, owner, `CREATE FUNCTION public.callback_bridge_qa_commit_failure() RETURNS trigger LANGUAGE plpgsql AS
		$$ BEGIN RAISE EXCEPTION 'disposable bridge commit fault'; END $$`)
	stationServiceFixtureExec(t, ctx, owner, `CREATE CONSTRAINT TRIGGER callback_bridge_qa_commit_failure
		AFTER INSERT ON v2_voice.callback_bridge_pilot_grants DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW EXECUTE FUNCTION public.callback_bridge_qa_commit_failure()`)
	t.Cleanup(func() {
		stationServiceFixtureExec(t, ctx, owner, `DROP TRIGGER IF EXISTS callback_bridge_qa_commit_failure ON v2_voice.callback_bridge_pilot_grants`)
		stationServiceFixtureExec(t, ctx, owner, `DROP FUNCTION IF EXISTS public.callback_bridge_qa_commit_failure()`)
	})
	f.storeProof()
	f.denied(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant, http.StatusServiceUnavailable)
	f.assertHeld(1, 0)
	stationServiceFixtureExec(t, ctx, owner, `DROP TRIGGER callback_bridge_qa_commit_failure ON v2_voice.callback_bridge_pilot_grants`)

	f.private.Close()
	audited := make(chan bool, 1)
	f.startTLS(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Callback-Link-QA-Lose-Reply") != "1" || r.URL.Path != voicewire.CallbackBridgePilotGrantPath {
			f.handler.ServeHTTP(w, r)
			return
		}
		reply := httptest.NewRecorder()
		f.handler.ServeHTTP(reply, r)
		audited <- reply.Code == http.StatusOK && f.firstGrantMatches(reply.Body.Bytes())
		w.WriteHeader(reply.Code)
		_, _ = w.Write(reply.Body.Bytes())
	}))
	raw := f.privateDrop(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant)
	if !<-audited || !f.firstGrantMatches(raw) {
		t.Fatal("lost TLS acknowledgement lacked prior exact committed database state")
	}
	f.assertReplay()
}

func TestCallbackBridgePilotPrivateHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_BRIDGE_PILOT_QA") != "1" {
		t.Skip("requires the disposable PostgreSQL bridge pilot and private mTLS")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	owner, config := stationServiceFixtureDB(t, ctx)
	setup := func(t *testing.T) *bridgePilotFixture { return newBridgePilotFixture(t, ctx, owner, config) }
	t.Run("exact first and redacted historical replay", func(t *testing.T) {
		f := setup(t)
		f.denied(f.grantLeaf, voicewire.CallbackBridgePilotProofPath, f.proof, http.StatusForbidden)
		f.denied(f.proofLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant, http.StatusForbidden)
		wrongLeaf := f.pki.issue(voicewire.CallbackBridgePilotProofName, x509.ExtKeyUsageClientAuth)
		f.denied(wrongLeaf, voicewire.CallbackBridgePilotProofPath, f.proof, http.StatusForbidden)
		wrong := f.proof
		wrong.Recipient = stationServiceFixtureUUID(t)
		f.denied(f.proofLeaf, voicewire.CallbackBridgePilotProofPath, wrong, http.StatusForbidden)
		wrong = f.proof
		wrong.Tenant = stationServiceFixtureUUID(t)
		f.denied(f.proofLeaf, voicewire.CallbackBridgePilotProofPath, wrong, http.StatusForbidden)
		wrong = f.proof
		wrong.ObservedAt = wrong.ObservedAt.Add(2 * time.Second)
		f.denied(f.proofLeaf, voicewire.CallbackBridgePilotProofPath, wrong, http.StatusForbidden)
		f.assertHeld(0, 0)
		f.assertDedicatedLogins()
		first := f.storeProof()
		var replay voicewire.CallbackBridgePilotProofResponse
		raw := f.privatePost(f.proofLeaf, voicewire.CallbackBridgePilotProofPath, f.proof, http.StatusOK)
		if json.Unmarshal(raw, &replay) != nil || replay.Outcome != "replayed" || replay.Digest != first.Digest ||
			replay.RecordedAt == nil || !replay.RecordedAt.Equal(*first.RecordedAt) {
			t.Fatal("bridge evidence replay changed its historic receipt")
		}
		wrong = f.proof
		wrong.CSeq++
		f.denied(f.proofLeaf, voicewire.CallbackBridgePilotProofPath, wrong, http.StatusConflict)
		if !f.firstGrantMatches(f.privatePost(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant, http.StatusOK)) {
			t.Fatal("one fresh grant failed to match its independently committed exact metadata")
		}
		f.awaitCutoff()
		f.assertReplay()
		changed := f.grant
		changed.Request = stationServiceFixtureUUID(t)
		f.denied(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, changed, http.StatusConflict)
	})
	t.Run("no grant after actual signed-in cancellation", func(t *testing.T) {
		f := setup(t)
		f.storeProof()
		reply, err := browserLinkFixturePost(ctx, f.public.Client(), f.public, f.app.host, "/api/agent/voice/callback/cancel",
			f.session, map[string]string{"attemptId": f.station.attempt}, false)
		var reason string
		persisted := owner.QueryRowContext(ctx, `SELECT stop_reason FROM v2_voice.callback_station_claims
			WHERE tenant_id=$1 AND attempt_id=$2`, f.station.tenant, f.station.attempt).Scan(&reason)
		if err != nil || reply.code != http.StatusOK || persisted != nil || reason != "cancelled" {
			t.Fatalf("signed-in cancellation did not persist an exact stop: %d, %v, %v", reply.code, err, persisted)
		}
		f.denied(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant, http.StatusForbidden)
		f.assertHeld(1, 0)
	})
	t.Run("actual proof cutoff blocks a first grant", func(t *testing.T) {
		f := setup(t)
		f.storeProof()
		f.awaitCutoff()
		f.denied(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant, http.StatusForbidden)
		f.assertHeld(1, 0)
	})
	t.Run("live epoch change fences the old proof", func(t *testing.T) {
		f := setup(t)
		f.storeProof()
		var epoch int64
		if err := f.controlDB.QueryRowContext(ctx, `SELECT v2_voice.advance_callback_browser_link_epoch($1)`, f.station.tenant).Scan(&epoch); err != nil ||
			epoch != f.app.callbackBrowserLink.epoch+1 || !stationServiceFixtureClock(t, ctx, owner).Before(f.expires) {
			t.Fatal("could not independently advance the owner epoch inside the exact bridge proof window:", err)
		}
		f.denied(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant, http.StatusForbidden)
		f.assertHeld(1, 0)
	})
	t.Run("failed commit and lost acknowledgement", func(t *testing.T) {
		setup(t).qualifyGrantFailureAndLoss()
	})
	t.Run("concurrent grants disclose metadata once", func(t *testing.T) {
		f := setup(t)
		f.storeProof()
		a := f.request(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant)
		b := f.request(f.grantLeaf, voicewire.CallbackBridgePilotGrantPath, f.grant)
		first := f.response(a, http.StatusOK)
		second := f.response(b, http.StatusOK)
		if string(first) == custodyReplayOnly {
			first, second = second, first
		}
		if !f.firstGrantMatches(first) || string(second) != custodyReplayOnly {
			t.Fatal("two competing grants did not yield one fresh scope and one redacted replay")
		}
		f.assertHeld(1, 1)
	})
}
