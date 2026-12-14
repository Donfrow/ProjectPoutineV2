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
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const (
	custodyWitnessQA       = "v2_callback_custody_witness"
	custodyTransferQA      = "v2_callback_custody_transfer"
	custodyAttestationRows = "callback_custody_attestations"
	custodyTransferRows    = "callback_custody_transfers"
	custodyReplayOnly      = "{\"outcome\":\"replayed\"}\n"
)

type custodyTransferFixture struct {
	*recipientEligibilityFixture
	witnessLeaf, transferLeaf tls.Certificate
	syntheticWitnessLeaf      tls.Certificate
	witnessDB, transferDB     *sql.DB
	park                      voicewire.CallbackStationParkCheckpoint
	p8Request                 voicewire.CallbackRecipientEligibilityRequest
	attestation               voicewire.CallbackCustodyAttestation
	transfer                  voicewire.CallbackCustodyTransferRequest
	p8Expires                 time.Time
}

func newCustodyTransferFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig, physical bool) *custodyTransferFixture {
	t.Helper()
	base := newRecipientEligibilityFixture(t, ctx, owner, config, "v2_callback_park_witness", "v2_callback_recipient_eligibility",
		voicewire.CallbackStationParkWitnessName, voicewire.CallbackRecipientEligibilityName)
	f := &custodyTransferFixture{recipientEligibilityFixture: base}
	f.private.Close()
	f.witnessDB = stationServiceFixtureLogin(t, ctx, owner, config, custodyWitnessQA)
	f.transferDB = stationServiceFixtureLogin(t, ctx, owner, config, custodyTransferQA)
	service, err := newCallbackCustodyTransferService(ctx, f.witnessDB, f.transferDB)
	if err != nil {
		t.Fatal("initialize exact private custody roles:", err)
	}
	f.witnessLeaf = f.pki.issue(voicewire.CallbackCustodyWitnessName, x509.ExtKeyUsageClientAuth)
	f.transferLeaf = f.pki.issue(voicewire.CallbackCustodyTransferName, x509.ExtKeyUsageClientAuth)
	witnessRole, proofSource := custodyWitnessQA, "synthetic-v1"
	if physical {
		witnessRole, proofSource = callbackPhysicalCustodyWitnessRole, "physical-v1"
		physicalDB := stationServiceFixtureLogin(t, ctx, owner, config, witnessRole)
		physicalService, err := newCallbackPhysicalCustodyWitnessService(ctx, physicalDB)
		if err != nil {
			t.Fatal("initialize the separately authenticated physical witness:", err)
		}
		service.physicalWitness = physicalService.physicalWitness
		f.syntheticWitnessLeaf = f.witnessLeaf
		f.witnessLeaf = f.pki.issue(voicewire.CallbackPhysicalCustodyWitnessName, x509.ExtKeyUsageClientAuth)
	}
	f.app.callbackCustodyTransfer = service
	f.private = startBrowserLinkFixturePrivate(t, f.pki, f.app.privateVoiceHandler(http.NotFoundHandler()), f.app.verifyPrivateVoiceTLS, f.lost)
	f.park, f.p8Request = f.prepareRecipient()

	plan := sha256.Sum256([]byte("callback custody scratch fixture " + stationServiceFixtureUUID(t)))
	witness, transfer := sha256.Sum256(f.witnessLeaf.Certificate[0]), sha256.Sum256(f.transferLeaf.Certificate[0])
	challenge := stationServiceFixtureUUID(t)
	if physical {
		challenge = f.park.Challenge
	}
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_custody_preparations
		(tenant_id,attempt_id,runtime_id,request_id,recipient_id,plan_digest,challenge,
		witness_leaf_fingerprint,transfer_leaf_fingerprint,witness_role_oid,proof_source,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,pg_catalog.to_regrole($10)::oid,$11,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute')`,
		f.p8Request.Tenant, f.p8Request.Attempt, f.p8Request.Runtime, f.p8Request.Request, f.p8Request.Recipient, plan[:], challenge,
		witness[:], transfer[:], witnessRole, proofSource)
	f.attestation = voicewire.CallbackCustodyAttestation{Tenant: f.p8Request.Tenant, Attempt: f.p8Request.Attempt, Runtime: f.p8Request.Runtime,
		SwitchCore: f.park.SwitchCore, AdapterBoot: f.park.AdapterBoot, ObservationID: f.park.ObservationID, Station: f.park.Leg,
		Recipient: f.p8Request.Recipient, ParkSequence: f.park.Sequence, ParkRawAt: f.park.RawAt, ParkCommitAt: f.park.CommitAt,
		PlanDigest: hex.EncodeToString(plan[:]), Challenge: challenge}
	return f
}

func (f *custodyTransferFixture) stageEligibility() {
	f.t.Helper()
	f.park.ObservedAt = stationServiceFixtureClock(f.t, f.ctx, f.owner)
	f.p8Request.ParkDigest = f.parkRecord(f.park).Digest
	var eligibility voicewire.CallbackRecipientEligibilityResponse
	raw := f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, f.p8Request, http.StatusOK)
	if json.Unmarshal(raw, &eligibility) != nil || eligibility.Outcome != "stored" || !voicewire.IsUUID(eligibility.EligibilityID) || eligibility.ExpiresAt == nil {
		f.t.Fatal("could not create the original exact short P8 recipient eligibility")
	}
	f.p8Expires = *eligibility.ExpiresAt
	f.attestation.ParkDigest, f.attestation.EligibilityID = f.p8Request.ParkDigest, eligibility.EligibilityID
	f.attestation.BoundAt = stationServiceFixtureClock(f.t, f.ctx, f.owner)
	f.transfer = voicewire.CallbackCustodyTransferRequest{Tenant: f.p8Request.Tenant, Attempt: f.p8Request.Attempt, Runtime: f.p8Request.Runtime,
		Request: f.p8Request.Request, EligibilityID: eligibility.EligibilityID}
}

func (f *custodyTransferFixture) attest() voicewire.CallbackCustodyAttestationResponse {
	f.t.Helper()
	f.attestation.BoundAt = stationServiceFixtureClock(f.t, f.ctx, f.owner)
	body, err := json.Marshal(f.attestation)
	if err != nil {
		f.t.Fatal(err)
	}
	digest := sha256.Sum256(body)
	var result voicewire.CallbackCustodyAttestationResponse
	raw := f.privatePost(f.witnessLeaf, voicewire.CallbackCustodyAttestationPath, f.attestation, http.StatusOK)
	if json.Unmarshal(raw, &result) != nil || result.Outcome != "stored" || result.Digest != hex.EncodeToString(digest[:]) ||
		result.RecordedAt == nil || result.RecordedAt.Before(f.attestation.BoundAt) || !result.RecordedAt.Before(f.p8Expires) {
		f.t.Fatal("custody attestation did not commit the exact original canonical body before P8 cutoff")
	}
	var exact bool
	var canonical []byte
	err = f.owner.QueryRowContext(f.ctx, `SELECT digest=$3 AND recorded_at=$4,canonical_body FROM v2_voice.callback_custody_attestations
		WHERE tenant_id=$1 AND attempt_id=$2`, f.station.tenant, f.station.attempt, digest[:], *result.RecordedAt).Scan(&exact, &canonical)
	if err != nil || !exact || !bytes.Equal(body, canonical) {
		f.t.Fatal("custody attestation database receipt mismatch:", err)
	}
	f.transfer.CustodyDigest = result.Digest
	return result
}

func (f *custodyTransferFixture) assertTransferCounts(evidence, transfers int) {
	f.t.Helper()
	f.countRows(custodyAttestationRows, evidence)
	f.countRows(custodyTransferRows, transfers)
	f.countRows("callback_joined_attempts", transfers)
	f.countRows("callback_custody_transfer_legs", 2*transfers)
	assertStationServiceFixtureCapacity(f.t, f.ctx, f.owner, f.station, true)
}

func (f *custodyTransferFixture) assertExactTransfer(raw []byte, evidence voicewire.CallbackCustodyAttestationResponse) {
	f.t.Helper()
	if string(raw) != "{\"outcome\":\"stored\"}\n" {
		f.t.Fatal("custody transfer exposed dispatchable or changed response fields")
	}
	digest, err := hex.DecodeString(evidence.Digest)
	if err != nil {
		f.t.Fatal(err)
	}
	var exact bool
	err = f.owner.QueryRowContext(f.ctx, `SELECT m.eligibility_id=$3 AND m.custody_digest=$4
		AND m.transferred_at>=$5 AND m.transferred_at<$6 AND m.station_leg=$7 AND m.recipient_leg=$8
		AND m.park_sequence=$9 AND m.park_commit_at=$10 AND m.request_id=$11
		AND j.station_leg=m.station_leg AND j.recipient_leg=m.recipient_leg AND j.park_seq=m.park_sequence
		AND j.park_at=m.park_commit_at AND j.claimed_at=m.transferred_at
		AND num_nonnulls(j.bridge_claimed_at,j.bridge_seq,j.bridge_at,j.station_terminal_seq,j.station_terminal_at,
			j.recipient_terminal_seq,j.recipient_terminal_at,j.final_outcome,j.finalized_at)=0
		AND (SELECT count(*) FROM v2_voice.callback_custody_transfer_legs AS l WHERE l.tenant_id=m.tenant_id
			AND l.attempt_id=m.attempt_id AND l.switch_core=m.switch_core AND l.leg IN (m.station_leg,m.recipient_leg))=2
		FROM v2_voice.callback_custody_transfers AS m JOIN v2_voice.callback_joined_attempts AS j USING (tenant_id,attempt_id)
		WHERE m.tenant_id=$1 AND m.attempt_id=$2`,
		f.station.tenant, f.station.attempt, f.transfer.EligibilityID, digest, *evidence.RecordedAt, f.p8Expires,
		f.attestation.Station, f.attestation.Recipient, f.attestation.ParkSequence, f.attestation.ParkCommitAt, f.transfer.Request).Scan(&exact)
	if err != nil || !exact {
		f.t.Fatal("custody transfer database row did not preserve the one exact eligible recipient and attestation:", err)
	}
	f.assertTransferCounts(1, 1)
}

func (f *custodyTransferFixture) assertLegacyCustodyDenied() {
	f.t.Helper()
	var digest []byte
	err := f.owner.QueryRowContext(f.ctx, `SELECT token_digest FROM v2_voice.callback_station_claims
		WHERE tenant_id=$1 AND attempt_id=$2`, f.station.tenant, f.station.attempt).Scan(&digest)
	if err != nil || len(digest) != sha256.Size {
		f.t.Fatal("read exact historical station commitment for legacy release test:", err)
	}
	proof := routing.CallbackStationProof{Kind: "station-terminal", StationLeg: f.pair.Leg,
		Scope: routing.CallbackStationScope{RuntimeID: f.pair.Runtime, AdapterBoot: f.pair.AdapterBoot,
			SwitchCore: f.pair.SwitchCore, ObservationID: f.pair.ObservationID},
		At: f.pair.Terminal.RawAt, TokenDigest: [sha256.Size]byte(digest)}
	if _, err := f.app.router.SettleCallbackStation(f.ctx, f.station.tenant, f.station.attempt, proof); err == nil {
		f.t.Fatal("transferred custody accepted an old station release")
	}
	var guarded *pgconn.PgError
	_, err = f.owner.ExecContext(f.ctx, `UPDATE v2_voice.callback_joined_attempts SET bridge_claimed_at=clock_timestamp()
		WHERE tenant_id=$1 AND attempt_id=$2`, f.station.tenant, f.station.attempt)
	if !errors.As(err, &guarded) || guarded.Code != "23514" {
		f.t.Fatal("transferred custody allowed the old join lifecycle to mutate:", err)
	}
	_, err = f.owner.ExecContext(f.ctx, `DELETE FROM v2_voice.callback_joined_attempts WHERE tenant_id=$1 AND attempt_id=$2`,
		f.station.tenant, f.station.attempt)
	if !errors.As(err, &guarded) || guarded.Code != "23514" {
		f.t.Fatal("transferred custody allowed old join deletion:", err)
	}
	f.assertTransferCounts(1, 1)
}

func (f *custodyTransferFixture) request(cert tls.Certificate, path string, input any) <-chan custodyConcurrentReply {
	client := f.pki.client(f.t, cert)
	results := make(chan custodyConcurrentReply, 1)
	go func() {
		reply, err := browserLinkFixturePost(f.ctx, client, f.private, voicewire.ServerName, path, nil, input, false)
		results <- custodyConcurrentReply{reply, err}
	}()
	return results
}

type custodyConcurrentReply struct {
	reply browserLinkFixtureResponse
	err   error
}

func (f *custodyTransferFixture) response(result <-chan custodyConcurrentReply, expected int) []byte {
	f.t.Helper()
	select {
	case r := <-result:
		if r.err != nil || r.reply.code != expected {
			f.t.Fatalf("concurrent custody response HTTP %d, want %d: %v", r.reply.code, expected, r.err)
		}
		return r.reply.body
	case <-f.ctx.Done():
		f.t.Fatal("concurrent custody request did not finish")
		return nil
	}
}

func (f *custodyTransferFixture) qualifyScopesAndLoss() {
	t, ctx, owner := f.t, f.ctx, f.owner
	t.Helper()
	wrongWitness := f.pki.issue(voicewire.CallbackCustodyWitnessName, x509.ExtKeyUsageClientAuth)
	wrongTransfer := f.pki.issue(voicewire.CallbackCustodyTransferName, x509.ExtKeyUsageClientAuth)
	for _, db := range []*sql.DB{f.witnessDB, f.transferDB} {
		for _, table := range []string{"callback_custody_preparations", custodyAttestationRows, custodyTransferRows} {
			var denied *pgconn.PgError
			if _, err := db.ExecContext(ctx, "SELECT * FROM v2_voice."+table+" LIMIT 0"); !errors.As(err, &denied) || denied.Code != "42501" {
				t.Fatalf("custody LOGIN gained direct %s access: %v", table, err)
			}
		}
	}
	stationServiceFixtureExec(t, ctx, owner, `CREATE FUNCTION public.p9b_custody_qa_abort() RETURNS trigger LANGUAGE plpgsql
		AS $$ BEGIN RAISE EXCEPTION 'disposable P9b commit failure'; END $$`)
	stationServiceFixtureExec(t, ctx, owner, `CREATE CONSTRAINT TRIGGER p9b_custody_qa_abort
		AFTER INSERT ON v2_voice.callback_custody_transfers DEFERRABLE INITIALLY DEFERRED
		FOR EACH ROW EXECUTE FUNCTION public.p9b_custody_qa_abort()`)
	t.Cleanup(func() {
		stationServiceFixtureExec(t, ctx, owner, `DROP TRIGGER IF EXISTS p9b_custody_qa_abort ON v2_voice.callback_custody_transfers`)
		stationServiceFixtureExec(t, ctx, owner, `DROP FUNCTION IF EXISTS public.p9b_custody_qa_abort()`)
	})
	f.stageEligibility()
	var guarded *pgconn.PgError
	_, err := owner.ExecContext(ctx, `INSERT INTO v2_voice.callback_joined_attempts
		(tenant_id,attempt_id,station_leg,recipient_leg,park_seq,park_at,claimed_at)
		VALUES ($1,$2,$3,$4,$5,$6,clock_timestamp())`, f.station.tenant, f.station.attempt,
		f.attestation.Station, f.attestation.Recipient, f.attestation.ParkSequence, f.attestation.ParkCommitAt)
	if !errors.As(err, &guarded) || guarded.Code != "23514" || guarded.Message != "browser callback join requires exact custody transfer" {
		t.Fatal("otherwise valid legacy linked INSERT bypassed the explicit custody guard:", err)
	}
	f.privatePost(f.transferLeaf, voicewire.CallbackCustodyAttestationPath, f.attestation, http.StatusForbidden)
	f.privatePost(wrongWitness, voicewire.CallbackCustodyAttestationPath, f.attestation, http.StatusForbidden)
	wrong := f.attestation
	wrong.Challenge = stationServiceFixtureUUID(t)
	f.privatePost(f.witnessLeaf, voicewire.CallbackCustodyAttestationPath, wrong, http.StatusForbidden)
	receipt := f.attest()
	var replay voicewire.CallbackCustodyAttestationResponse
	raw := f.privatePost(f.witnessLeaf, voicewire.CallbackCustodyAttestationPath, f.attestation, http.StatusOK)
	if json.Unmarshal(raw, &replay) != nil || replay.Outcome != "replayed" || replay.Digest != receipt.Digest ||
		replay.RecordedAt == nil || !replay.RecordedAt.Equal(*receipt.RecordedAt) {
		t.Fatal("custody attestation replay did not preserve its exact historical receipt")
	}
	f.privatePost(f.witnessLeaf, voicewire.CallbackCustodyTransferPath, f.transfer, http.StatusForbidden)
	f.privatePost(wrongTransfer, voicewire.CallbackCustodyTransferPath, f.transfer, http.StatusForbidden)
	mismatch := f.transfer
	mismatch.EligibilityID = stationServiceFixtureUUID(t)
	f.privatePost(f.transferLeaf, voicewire.CallbackCustodyTransferPath, mismatch, http.StatusForbidden)
	f.privatePost(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer, http.StatusServiceUnavailable)
	f.assertTransferCounts(1, 0)

	stationServiceFixtureExec(t, ctx, owner, `DROP TRIGGER p9b_custody_qa_abort ON v2_voice.callback_custody_transfers`)
	raw = f.privateDrop(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer)
	f.assertExactTransfer(raw, receipt)
	if string(f.privatePost(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer, http.StatusOK)) != custodyReplayOnly {
		t.Fatal("replacement caller received more than the historical custody outcome after losing TLS")
	}
	f.privatePost(f.transferLeaf, voicewire.CallbackCustodyTransferPath, mismatch, http.StatusConflict)
	f.waitForEligibilityExpiry()
	if string(f.privatePost(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer, http.StatusOK)) != custodyReplayOnly {
		t.Fatal("an exact historical request after actual eligibility expiry exposed more than its outcome")
	}
	f.assertTransferCounts(1, 1)
}

func (f *custodyTransferFixture) waitForEligibilityExpiry() {
	f.t.Helper()
	stationServiceFixtureExec(f.t, f.ctx, f.owner, `SELECT pg_sleep(greatest(0,extract(epoch FROM $1::timestamptz-clock_timestamp()))+0.02)`, f.p8Expires)
	now := stationServiceFixtureClock(f.t, f.ctx, f.owner)
	if now.Before(f.p8Expires) || !now.Before(f.browserReady) || !now.Before(f.browser.Deadline) {
		f.t.Fatal("P8 custody expiry was not isolated from the original browser and station deadlines")
	}
}

func (f *custodyTransferFixture) qualifyOwnerEnd(logout bool) {
	f.t.Helper()
	f.stageEligibility()
	f.attest()
	path := "/api/agent/voice/callback/cancel"
	var input any = map[string]string{"attemptId": f.station.attempt}
	if logout {
		path, input = "/api/logout", struct{}{}
	}
	reply, err := browserLinkFixturePost(f.ctx, f.public.Client(), f.public, f.app.host, path, f.session, input, false)
	if err != nil || reply.code != http.StatusOK {
		f.t.Fatalf("signed-in original owner transition did not commit: HTTP %d: %v", reply.code, err)
	}
	if logout {
		digest := sha256.Sum256([]byte(f.session.Value))
		var absent bool
		err = f.owner.QueryRowContext(f.ctx, `SELECT NOT EXISTS (SELECT FROM v2_identity.sessions
			WHERE tenant_id=$1 AND token_hash=$2)`, f.station.tenant, digest[:]).Scan(&absent)
		if err != nil || !absent || string(reply.body) != "{\"status\":\"signed_out\"}\n" {
			f.t.Fatal("the actual owner Logout did not delete its exact original session:", err)
		}
	} else {
		var stopped routing.CallbackReservation
		var reason string
		err = f.owner.QueryRowContext(f.ctx, `SELECT stop_reason FROM v2_voice.callback_station_claims
			WHERE tenant_id=$1 AND attempt_id=$2`, f.station.tenant, f.station.attempt).Scan(&reason)
		if err != nil || reason != "cancelled" || json.Unmarshal(reply.body, &stopped) != nil ||
			stopped.State != "reserved" || stopped.AttemptID != f.station.attempt {
			f.t.Fatal("ordinary owner Stop did not preserve the original exact held reservation:", err)
		}
	}
	var liveTime bool
	err = f.owner.QueryRowContext(f.ctx, `SELECT clock_timestamp()<a.expires_at AND clock_timestamp()<e.expires_at
		FROM v2_voice.callback_custody_attestations a JOIN v2_voice.callback_recipient_eligibilities e USING (tenant_id,attempt_id)
		WHERE a.tenant_id=$1 AND a.attempt_id=$2`, f.station.tenant, f.station.attempt).Scan(&liveTime)
	if err != nil || !liveTime {
		f.t.Fatal("owner Stop or Logout did not isolate actual authorization loss from its original clocks:", err)
	}
	if body := f.privatePost(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer, http.StatusForbidden); len(body) != 0 {
		f.t.Fatal("stopped or logged-out owner exposed custody metadata")
	}
	f.assertTransferCounts(1, 0)
}

func TestCallbackCustodyTransferPrivateHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_CUSTODY_TRANSFER_QA") != "1" {
		t.Skip("requires the disposable synthetic custody report in the private PostgreSQL lab")
	}
	ctx, stop := context.WithTimeout(context.Background(), 55*time.Second)
	defer stop()
	owner, config := stationServiceFixtureDB(t, ctx)
	setup := func(t *testing.T) *custodyTransferFixture {
		return newCustodyTransferFixture(t, ctx, owner, config, false)
	}
	t.Run("grant denial, rollback at commit and lost real TLS acknowledgement", func(t *testing.T) {
		setup(t).qualifyScopesAndLoss()
	})
	t.Run("two real transfer sessions yield a single first outcome", func(t *testing.T) {
		f := setup(t)
		f.transferDB.SetMaxOpenConns(2)
		f.stageEligibility()
		receipt := f.attest()
		first := f.request(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer)
		second := f.request(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer)
		bodies := [][]byte{f.response(first, http.StatusOK), f.response(second, http.StatusOK)}
		if string(bodies[0]) == custodyReplayOnly {
			bodies[0], bodies[1] = bodies[1], bodies[0]
		}
		f.assertExactTransfer(bodies[0], receipt)
		if string(bodies[1]) != custodyReplayOnly {
			t.Fatal("concurrent losing controller obtained more than the single historical outcome")
		}
	})
	t.Run("transactional single ownership against the independent P3 intake", func(t *testing.T) {
		t.Run("P3 commits first and remains exactly replayable", func(t *testing.T) {
			setup(t).qualifyOrder(true)
		})
		t.Run("transfer commits first and fences old custody", func(t *testing.T) {
			setup(t).qualifyOrder(false)
		})
	})
	t.Run("replacement epoch denies fresh transfer", func(t *testing.T) {
		f := setup(t)
		f.stageEligibility()
		f.attest()
		var epoch int64
		if err := f.controlDB.QueryRowContext(ctx, `SELECT v2_voice.advance_callback_browser_link_epoch($1)`,
			f.station.tenant).Scan(&epoch); err != nil || epoch != f.app.callbackBrowserLink.epoch+1 ||
			!stationServiceFixtureClock(t, ctx, owner).Before(f.p8Expires) {
			t.Fatal("the real replacement epoch was not isolated from expiry:", err)
		}
		f.privatePost(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer, http.StatusForbidden)
		f.assertTransferCounts(1, 0)
	})
	t.Run("expiry denies fresh transfer", func(t *testing.T) {
		f := setup(t)
		f.stageEligibility()
		f.attest()
		f.waitForEligibilityExpiry()
		f.privatePost(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer, http.StatusForbidden)
		f.assertTransferCounts(1, 0)
	})
	t.Run("exact owner Stop and Logout each deny live custody", func(t *testing.T) {
		t.Run("stop", func(t *testing.T) { setup(t).qualifyOwnerEnd(false) })
		t.Run("logout", func(t *testing.T) { setup(t).qualifyOwnerEnd(true) })
	})
	t.Run("physical report cannot be consumed by the registered synthetic transfer service", func(t *testing.T) {
		newCustodyTransferFixture(t, ctx, owner, config, true).qualifyPhysicalSourceSeparation()
	})
}

func (f *custodyTransferFixture) qualifyPhysicalSourceSeparation() {
	t, ctx, owner := f.t, f.ctx, f.owner
	t.Helper()
	physical := sha256.Sum256(f.witnessLeaf.Certificate[0])
	registeredTransfer := sha256.Sum256(f.transferLeaf.Certificate[0])
	var exactGrant bool
	err := owner.QueryRowContext(ctx, `SELECT proof_source='physical-v1' AND witness_leaf_fingerprint=$3
		AND transfer_leaf_fingerprint=$4 AND witness_role_oid=pg_catalog.to_regrole($5)::oid
		AND transfer_role_oid=pg_catalog.to_regrole($6)::oid AND enabled
		FROM v2_voice.callback_custody_preparations WHERE tenant_id=$1 AND attempt_id=$2`,
		f.station.tenant, f.station.attempt, physical[:], registeredTransfer[:], callbackPhysicalCustodyWitnessRole, custodyTransferQA).Scan(&exactGrant)
	if err != nil || !exactGrant {
		t.Fatal("physical split fixture did not register both exact leafs and real purpose-specific roles:", err)
	}
	f.stageEligibility()
	canonical, err := json.Marshal(f.attestation)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(canonical)
	var unauthorized string
	err = f.witnessDB.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.record_callback_custody_attestation($1,$2,$3)`,
		physical[:], canonical, digest[:]).Scan(&unauthorized)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("synthetic SQL LOGIN accepted the physical witness fingerprint and exact live report: %v", err)
	}
	f.attest()
	if denied := f.privatePost(f.syntheticWitnessLeaf, voicewire.CallbackCustodyAttestationPath, f.attestation, http.StatusForbidden); len(denied) != 0 {
		t.Fatal("synthetic mTLS witness obtained metadata for the committed exact physical attestation")
	}
	var transferWouldBeTimely bool
	err = owner.QueryRowContext(ctx, `SELECT clock_timestamp()<a.expires_at AND clock_timestamp()<e.expires_at
		FROM v2_voice.callback_custody_attestations a JOIN v2_voice.callback_recipient_eligibilities e USING (tenant_id,attempt_id)
		WHERE a.tenant_id=$1 AND a.attempt_id=$2`, f.station.tenant, f.station.attempt).Scan(&transferWouldBeTimely)
	if err != nil || !transferWouldBeTimely {
		t.Fatal("transfer source denial was not isolated from the original eligibility and proof cutoffs:", err)
	}
	if denied := f.privatePost(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer, http.StatusForbidden); len(denied) != 0 {
		t.Fatal("registered synthetic transfer caller obtained metadata for the exact current physical report")
	}
	f.assertTransferCounts(1, 0)
}

func (f *custodyTransferFixture) qualifyOrder(pairFirst bool) {
	t, ctx, owner := f.t, f.ctx, f.owner
	t.Helper()
	owner.SetMaxOpenConns(3)
	const key int64 = 9482023199
	table := custodyTransferRows
	if pairFirst {
		table = "callback_station_service_evidence"
	}
	stationServiceFixtureExec(t, ctx, owner, `CREATE FUNCTION public.p9b_custody_qa_order() RETURNS trigger LANGUAGE plpgsql
		AS $$ BEGIN PERFORM pg_advisory_xact_lock(9482023199); RETURN NEW; END $$`)
	stationServiceFixtureExec(t, ctx, owner, "CREATE TRIGGER p9b_custody_qa_order BEFORE INSERT ON v2_voice."+table+
		" FOR EACH ROW EXECUTE FUNCTION public.p9b_custody_qa_order()")
	t.Cleanup(func() {
		stationServiceFixtureExec(t, ctx, owner, "DROP TRIGGER IF EXISTS p9b_custody_qa_order ON v2_voice."+table)
		stationServiceFixtureExec(t, ctx, owner, "DROP FUNCTION IF EXISTS public.p9b_custody_qa_order()")
	})
	barrier, err := owner.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer barrier.Rollback()
	var ownerPID int
	if err := barrier.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&ownerPID); err != nil {
		t.Fatal(err)
	}
	if _, err := barrier.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, key); err != nil {
		t.Fatal(err)
	}
	f.stageEligibility()
	receipt := f.attest()
	pair := func() <-chan custodyConcurrentReply {
		return f.request(f.pairLeaf, voicewire.CallbackStationPairPath, f.pair)
	}
	transfer := func() <-chan custodyConcurrentReply {
		return f.request(f.transferLeaf, voicewire.CallbackCustodyTransferPath, f.transfer)
	}
	first, second := transfer, pair
	if pairFirst {
		first, second = pair, transfer
	}
	winner := first()
	winnerPID := f.awaitBlocked(ownerPID)
	loser := second()
	f.awaitBlocked(winnerPID)
	if err := barrier.Commit(); err != nil {
		t.Fatal(err)
	}
	stored := f.response(winner, http.StatusOK)
	if denied := f.response(loser, http.StatusForbidden); len(denied) != 0 {
		t.Fatal("the losing custody protocol returned more than an empty denial")
	}
	if pairFirst {
		var initial, replay voicewire.CallbackStationPairAck
		want, err := json.Marshal(f.pair)
		digest := sha256.Sum256(want)
		if err != nil || json.Unmarshal(stored, &initial) != nil || initial.Outcome != "stored" ||
			initial.Digest != hex.EncodeToString(digest[:]) || initial.RecordedAt.IsZero() {
			t.Fatal("winning independent P3 receipt did not preserve the exact witnessed pair")
		}
		raw := f.privatePost(f.pairLeaf, voicewire.CallbackStationPairPath, f.pair, http.StatusOK)
		if json.Unmarshal(raw, &replay) != nil || replay.Outcome != "replayed" || replay.Digest != initial.Digest ||
			!replay.RecordedAt.Equal(initial.RecordedAt) {
			t.Fatal("P3 historical exact replay changed after transfer lost")
		}
		f.countRows("callback_station_service_evidence", 2)
		f.assertTransferCounts(1, 0)
		return
	}
	f.assertExactTransfer(stored, receipt)
	f.countRows("callback_station_service_evidence", 0)
	f.assertLegacyCustodyDenied()
}

func (f *custodyTransferFixture) awaitBlocked(blocker int) int {
	f.t.Helper()
	ctx, stop := context.WithTimeout(f.ctx, 180*time.Millisecond)
	defer stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		var pid int
		err := f.owner.QueryRowContext(ctx, `SELECT l.pid FROM pg_catalog.pg_locks l
			WHERE NOT l.granted AND l.pid<>pg_backend_pid() AND $1::int=ANY(pg_blocking_pids(l.pid)) LIMIT 1`, blocker).Scan(&pid)
		if err == nil {
			return pid
		}
		if !errors.Is(err, sql.ErrNoRows) && ctx.Err() == nil {
			f.t.Fatal("observe actual competing PostgreSQL lock:", err)
		}
		select {
		case <-ctx.Done():
			f.t.Fatal("could not prove the two custody paths were simultaneously blocked in the expected PostgreSQL lock order")
			return 0
		case <-tick.C:
		}
	}
}
