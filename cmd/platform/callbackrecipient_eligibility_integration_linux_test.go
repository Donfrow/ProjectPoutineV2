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
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

type recipientEligibilityFixture struct {
	t             *testing.T
	ctx           context.Context
	owner         *sql.DB
	app           *application
	private       *httptest.Server
	public        *httptest.Server
	session       *http.Cookie
	pki           browserLinkFixturePKI
	lost          chan browserLinkFixtureResponse
	parkLeaf      tls.Certificate
	eligibleLeaf  tls.Certificate
	executorLeaf  tls.Certificate
	pairLeaf      tls.Certificate
	adapterLeaf   tls.Certificate
	controlDB     *sql.DB
	parkDB        *sql.DB
	eligibilityDB *sql.DB
	pair          voicewire.CallbackStationPair
	station       stationServiceAttemptFixture
	browser       browserIntentFixturePending
	browserReady  time.Time
	issued        time.Time
}

func (f *recipientEligibilityFixture) privatePost(cert tls.Certificate, path string, input any, want int) []byte {
	f.t.Helper()
	got, err := browserLinkFixturePost(f.ctx, f.pki.client(f.t, cert), f.private, voicewire.ServerName, path, nil, input, false)
	if err != nil || got.code != want {
		f.t.Fatalf("recipient eligibility %s returned HTTP %d, want %d: %v", path, got.code, want, err)
	}
	return got.body
}

func (f *recipientEligibilityFixture) privateDrop(cert tls.Certificate, path string, input any) []byte {
	f.t.Helper()
	got, err := browserLinkFixturePost(f.ctx, f.pki.client(f.t, cert), f.private, voicewire.ServerName, path, nil, input, true)
	if err == nil || got.code != 0 || len(got.body) != 0 {
		f.t.Fatal("dropped recipient qualification TLS response exposed a receipt")
	}
	select {
	case reply := <-f.lost:
		if reply.code != http.StatusOK {
			f.t.Fatalf("lost recipient qualification response did not follow commit: HTTP %d", reply.code)
		}
		return reply.body
	case <-f.ctx.Done():
		f.t.Fatal("lost recipient qualification response never reached a committed reply")
		return nil
	}
}

func newRecipientEligibilityFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	parkRole, eligibilityRole, parkDNS, eligibilityDNS string) *recipientEligibilityFixture {
	t.Helper()
	f := &recipientEligibilityFixture{t: t, ctx: ctx, owner: owner, lost: make(chan browserLinkFixtureResponse, 1)}
	state := seedBrowserIntentDatabase(t, ctx, owner)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := owner.ExecContext(cleanup, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
			WHERE tenant_id=$1 AND generation=$2 AND enabled`, state.Tenant, state.Binding); err != nil {
			t.Error("disable the disposable recipient eligibility binding:", err)
		}
	})
	f.parkDB = stationServiceFixtureLogin(t, ctx, owner, config, parkRole)
	f.eligibilityDB = stationServiceFixtureLogin(t, ctx, owner, config, eligibilityRole)
	control := stationServiceFixtureLogin(t, ctx, owner, config, callbackBrowserLinkControlRole)
	f.controlDB = control
	runtime := stationServiceFixtureLogin(t, ctx, owner, config, callbackBrowserLinkRuntimeRole)
	claims := stationServiceFixtureLogin(t, ctx, owner, config, callbackStationServiceExecutor)
	witnesses := stationServiceFixtureLogin(t, ctx, owner, config, callbackStationServiceWitness)
	for _, db := range []*sql.DB{owner, f.parkDB, f.eligibilityDB, control, runtime, claims, witnesses} {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	}
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_browser_link_epochs (tenant_id,epoch,control_role_oid)
		SELECT $1,0,oid FROM pg_catalog.pg_roles WHERE rolname='v2_callback_browser_link_control'`, state.Tenant)
	f.app, _ = browserLinkFixtureApplication(t, config)
	var err error
	f.app.callbackBrowserLink, err = newCallbackBrowserLinkService(ctx, control, runtime, state.Tenant)
	if err != nil {
		t.Fatal("open current disposable browser epoch:", err)
	}
	t.Cleanup(func() { _ = f.app.callbackBrowserLink.Close() })
	f.app.callbackBrowserLink.active = true
	f.app.callbackStation, err = newCallbackStationService(ctx, claims, witnesses)
	if err != nil {
		t.Fatal("open isolated station claim and evidence roles:", err)
	}
	if err := f.app.callbackStation.attachCallbackBrowserLink(ctx, f.app.callbackBrowserLink); err != nil {
		t.Fatal("attach exact browser readiness to station claims:", err)
	}
	f.app.callbackRecipientEligibility, err = newCallbackRecipientEligibilityService(ctx, f.parkDB, f.eligibilityDB)
	if err != nil {
		t.Fatal("open isolated Park and recipient eligibility authority:", err)
	}
	f.pki = newBrowserLinkFixturePKI(t)
	f.parkLeaf = f.pki.issue(parkDNS, x509.ExtKeyUsageClientAuth)
	f.eligibleLeaf = f.pki.issue(eligibilityDNS, x509.ExtKeyUsageClientAuth)
	f.executorLeaf = f.pki.issue(callbackStationServiceExecutorName, x509.ExtKeyUsageClientAuth)
	f.pairLeaf = f.pki.issue(callbackStationServiceWitnessName, x509.ExtKeyUsageClientAuth)
	f.adapterLeaf = f.pki.issue(voicewire.CallbackBrowserLinkAdapterName, x509.ExtKeyUsageClientAuth)
	f.private = startBrowserLinkFixturePrivate(t, f.pki, f.app.privateVoiceHandler(http.NotFoundHandler()), f.app.verifyPrivateVoiceTLS, f.lost)
	api := httptest.NewTLSServer(f.app.routes())
	t.Cleanup(api.Close)
	session := browserLinkFixtureSignIn(t, ctx, api, f.app.host, state.Tenant)
	f.public, f.session = api, session
	post := func(path string, cookie *http.Cookie, input any, want int) []byte {
		t.Helper()
		got, err := browserLinkFixturePost(ctx, api.Client(), api, f.app.host, path, cookie, input, false)
		if err != nil || got.code != want {
			t.Fatalf("signed-in browser fixture %s returned HTTP %d, want %d: %v", path, got.code, want, err)
		}
		return got.body
	}
	native := seedBrowserLinkFixtureRuntime(t, ctx, owner, state)
	f.browser = browserLinkFixtureReserve(t, post, session)
	browserScope, station := seedBrowserLinkFixtureAttempt(t, ctx, owner, state, native, f.browser, f.executorLeaf, f.adapterLeaf)
	f.station = station
	grantStationServiceFixture(t, ctx, owner, station, callbackStationServiceWitness, "witness", f.pairLeaf)
	offer, answer := browserLinkFixtureSDP()
	start := browserIntentFixtureStart{AttemptID: f.browser.AttemptID, InteractionID: f.browser.InteractionID,
		Revision: f.browser.Revision, RequestID: f.browser.RequestID, SDP: offer}
	post(browserIntentStartPath, session, start, http.StatusOK)
	var checkedOut voicewire.CallbackBrowserLinkOffer
	if err := json.Unmarshal(f.privatePost(f.adapterLeaf, voicewire.CallbackBrowserLinkCheckout, browserScope, http.StatusOK), &checkedOut); err != nil ||
		checkedOut.Offer != offer || len(checkedOut.Lease) != 64 || !checkedOut.Deadline.Equal(f.browser.Deadline) {
		t.Fatal("current browser adapter did not check out the exact original offer")
	}
	answerRequest := voicewire.CallbackBrowserLinkAnswerRequest{CallbackBrowserLinkScope: browserScope, Lease: checkedOut.Lease, Answer: answer}
	f.privatePost(f.adapterLeaf, voicewire.CallbackBrowserLinkAnswer, answerRequest, http.StatusNoContent)
	post("/api/agent/voice/callback/browser/poll", session, routing.CallbackBrowserRequest{
		AttemptID: f.browser.AttemptID, InteractionID: f.browser.InteractionID, Revision: f.browser.Revision, RequestID: f.browser.RequestID,
	}, http.StatusOK)
	ready := voicewire.CallbackBrowserLinkLeaseRequest{CallbackBrowserLinkScope: browserScope, Lease: checkedOut.Lease, Ready: true}
	var readiness voicewire.CallbackBrowserLinkReady
	if err := json.Unmarshal(f.privatePost(f.adapterLeaf, voicewire.CallbackBrowserLinkLease, ready, http.StatusOK), &readiness); err != nil ||
		!readiness.Deadline.Equal(f.browser.Deadline) || !readiness.ReadyUntil.Before(f.browser.Deadline) ||
		!readiness.ReadyUntil.After(time.Now()) {
		t.Fatal("recipient qualification fixture did not create the exact short browser readiness")
	}
	f.browserReady = readiness.ReadyUntil.UTC()
	raw := f.privatePost(f.executorLeaf, callbackStationServiceClaimV2Path, f.station.claim(), http.StatusOK)
	exactBrowserLinkedStationClaimFixture(t, ctx, owner, f.station, raw, f.browserReady)
	var first voicewire.CallbackStationClaimV2Response
	if err := json.Unmarshal(raw, &first); err != nil || first.IssuedAt == nil || first.BrowserReadyUntil == nil {
		t.Fatal("physical Park fixture could not read the original committed station scope")
	}
	f.issued = first.IssuedAt.UTC()
	f.pair = voicewire.CallbackStationPair{Tenant: first.Tenant, Attempt: first.Attempt, Runtime: first.Runtime,
		SwitchCore: first.SwitchCore, AdapterBoot: first.AdapterBoot, ObservationID: first.ObservationID, Leg: stationServiceFixtureUUID(t),
		CommitAt: f.issued.Add(3 * time.Microsecond),
		Park:     voicewire.CallbackStationPairFact{Sequence: 650, RawAt: f.issued.Add(2 * time.Microsecond)},
		Terminal: voicewire.CallbackStationPairFact{Sequence: 651, RawAt: f.issued.Add(4 * time.Microsecond)}}
	return f
}

func (f *recipientEligibilityFixture) prepareRecipient() (voicewire.CallbackStationParkCheckpoint, voicewire.CallbackRecipientEligibilityRequest) {
	f.t.Helper()
	park := voicewire.CallbackStationParkCheckpoint{Tenant: f.pair.Tenant, Attempt: f.pair.Attempt, Runtime: f.pair.Runtime,
		SwitchCore: f.pair.SwitchCore, AdapterBoot: f.pair.AdapterBoot, ObservationID: f.pair.ObservationID, Leg: f.pair.Leg,
		Sequence: f.pair.Park.Sequence, RawAt: f.pair.Park.RawAt, CommitAt: f.pair.CommitAt, Challenge: stationServiceFixtureUUID(f.t)}
	request := voicewire.CallbackRecipientEligibilityRequest{Tenant: park.Tenant, Attempt: park.Attempt, Runtime: park.Runtime,
		Request: stationServiceFixtureUUID(f.t), Recipient: stationServiceFixtureUUID(f.t)}
	witnessHash, controlHash := sha256.Sum256(f.parkLeaf.Certificate[0]), sha256.Sum256(f.eligibleLeaf.Certificate[0])
	stationServiceFixtureExec(f.t, f.ctx, f.owner, `INSERT INTO v2_voice.callback_recipient_eligibility_preparations
		(tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,observation_id,browser_request_id,browser_revision,bound_epoch,
			challenge,recipient_id,request_id,witness_leaf_fingerprint,control_leaf_fingerprint,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute')`,
		park.Tenant, park.Attempt, park.Runtime, park.SwitchCore, park.AdapterBoot, park.ObservationID, f.browser.RequestID, f.browser.Revision,
		f.app.callbackBrowserLink.epoch, park.Challenge, request.Recipient, request.Request, witnessHash[:], controlHash[:])
	return park, request
}

func (f *recipientEligibilityFixture) parkRecord(park voicewire.CallbackStationParkCheckpoint) voicewire.CallbackStationParkCheckpointResponse {
	f.t.Helper()
	var receipt voicewire.CallbackStationParkCheckpointResponse
	raw := f.privatePost(f.parkLeaf, voicewire.CallbackStationParkCheckpointPath, park, http.StatusOK)
	expected, err := json.Marshal(park)
	digest := sha256.Sum256(expected)
	if err != nil || json.Unmarshal(raw, &receipt) != nil || receipt.Outcome != "stored" ||
		receipt.Digest != hex.EncodeToString(digest[:]) || receipt.RecordedAt == nil || receipt.RecordedAt.Before(park.ObservedAt) {
		f.t.Fatal("Park checkpoint did not commit the exact canonical observed station fact")
	}
	var exact bool
	err = f.owner.QueryRowContext(f.ctx, `SELECT switch_core=$3 AND station_leg=$4 AND sequence=$5
		AND raw_at=$6 AND commit_at=$7 AND observed_at=$8 AND canonical_body=$9 AND digest=$10 AND recorded_at=$11
		FROM v2_voice.callback_station_park_checkpoints WHERE tenant_id=$1 AND attempt_id=$2`,
		park.Tenant, park.Attempt, park.SwitchCore, park.Leg, park.Sequence, park.RawAt, park.CommitAt, park.ObservedAt,
		expected, digest[:], *receipt.RecordedAt).Scan(&exact)
	if err != nil || !exact {
		f.t.Fatal("durable Park ledger did not preserve independent raw/commit clocks and exact observation:", err)
	}
	return receipt
}

func (f *recipientEligibilityFixture) countRows(table string, expected int) {
	f.t.Helper()
	var count int
	err := f.owner.QueryRowContext(f.ctx, `SELECT count(*) FROM v2_voice.`+table+` WHERE tenant_id=$1 AND attempt_id=$2`,
		f.station.tenant, f.station.attempt).Scan(&count)
	if err != nil || count != expected {
		f.t.Fatalf("recipient qualification %s row count %d, want %d: %v", table, count, expected, err)
	}
}

func (f *recipientEligibilityFixture) noNativeRecipient() {
	f.t.Helper()
	assertStationServiceFixtureCapacity(f.t, f.ctx, f.owner, f.station, true)
	assertStationPairNoJoin(f.t, f.ctx, f.owner, f.station)
}

func TestCallbackRecipientEligibilityPrivateHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_RECIPIENT_ELIGIBILITY_TEST") != "1" {
		t.Skip("requires the disposable recipient eligibility private fixture")
	}
	ctx, stop := context.WithTimeout(context.Background(), 55*time.Second)
	defer stop()
	owner, config := stationServiceFixtureDB(t, ctx)
	setup := func(t *testing.T) *recipientEligibilityFixture {
		t.Helper()
		return newRecipientEligibilityFixture(t, ctx, owner, config, "v2_callback_park_witness",
			"v2_callback_recipient_eligibility", voicewire.CallbackStationParkWitnessName, voicewire.CallbackRecipientEligibilityName)
	}
	const parkRows, eligibilityRows = "callback_station_park_checkpoints", "callback_recipient_eligibilities"

	t.Run("exact Park and lost recipient decision", func(t *testing.T) {
		f := setup(t)
		park, input := f.prepareRecipient()
		const bogusHash = "3333333333333333333333333333333333333333333333333333333333333333"
		input.ParkDigest = bogusHash
		f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, input, http.StatusForbidden)
		park.ObservedAt = stationServiceFixtureClock(t, ctx, owner)
		f.privatePost(f.eligibleLeaf, voicewire.CallbackStationParkCheckpointPath, park, http.StatusForbidden)
		wrongParkLeaf := f.pki.issue(voicewire.CallbackStationParkWitnessName, x509.ExtKeyUsageClientAuth)
		f.privatePost(wrongParkLeaf, voicewire.CallbackStationParkCheckpointPath, park, http.StatusForbidden)
		wrongPark := park
		wrongPark.Challenge = stationServiceFixtureUUID(t)
		f.privatePost(f.parkLeaf, voicewire.CallbackStationParkCheckpointPath, wrongPark, http.StatusForbidden)
		wrongPark = park
		wrongPark.RawAt = f.issued.Add(-time.Microsecond)
		f.privatePost(f.parkLeaf, voicewire.CallbackStationParkCheckpointPath, wrongPark, http.StatusForbidden)
		f.countRows(parkRows, 0)
		checkpoint := f.parkRecord(park)
		f.countRows(parkRows, 1)
		input.ParkDigest = checkpoint.Digest
		parkDigest, ok := input.CheckpointDigest()
		if !ok {
			t.Fatal("Park receipt digest is not the exact eligibility prerequisite format")
		}
		eligibilityLeafHash := sha256.Sum256(f.eligibleLeaf.Certificate[0])
		var deniedOutcome string
		err := f.parkDB.QueryRowContext(ctx, `SELECT outcome FROM v2_voice.issue_callback_recipient_eligibility($1,$2,$3,$4,$5,$6,$7)`,
			eligibilityLeafHash[:], input.Tenant, input.Attempt, input.Runtime, input.Request, input.Recipient, parkDigest[:]).Scan(&deniedOutcome)
		var deniedProc *pgconn.PgError
		if !errors.As(err, &deniedProc) || deniedProc.Code != "42501" {
			t.Fatalf("Park witness database login gained eligibility execution: %v", err)
		}
		f.privatePost(f.parkLeaf, voicewire.CallbackRecipientEligibilityPath, input, http.StatusForbidden)
		wrongEligibilityLeaf := f.pki.issue(voicewire.CallbackRecipientEligibilityName, x509.ExtKeyUsageClientAuth)
		f.privatePost(wrongEligibilityLeaf, voicewire.CallbackRecipientEligibilityPath, input, http.StatusForbidden)
		wrong := input
		wrong.Recipient = stationServiceFixtureUUID(t)
		f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, wrong, http.StatusForbidden)
		wrong = input
		wrong.ParkDigest = bogusHash
		f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, wrong, http.StatusForbidden)
		f.countRows(eligibilityRows, 0)
		for _, db := range []*sql.DB{f.parkDB, f.eligibilityDB} {
			var claimed int
			err := db.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_recipient_eligibilities`).Scan(&claimed)
			var denied *pgconn.PgError
			if !errors.As(err, &denied) || denied.Code != "42501" {
				t.Fatalf("recipient evidence or eligibility login gained direct ledger access: %v", err)
			}
		}

		stationServiceFixtureExec(t, ctx, owner, `CREATE FUNCTION public.p8b_eligibility_qa_rollback() RETURNS trigger
			LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'disposable eligibility commit failure'; END $$`)
		stationServiceFixtureExec(t, ctx, owner, `CREATE CONSTRAINT TRIGGER p8b_eligibility_qa_rollback
			AFTER INSERT ON v2_voice.callback_recipient_eligibilities DEFERRABLE INITIALLY DEFERRED
			FOR EACH ROW EXECUTE FUNCTION public.p8b_eligibility_qa_rollback()`)
		f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, input, http.StatusServiceUnavailable)
		f.countRows(eligibilityRows, 0)
		stationServiceFixtureExec(t, ctx, owner, `DROP TRIGGER p8b_eligibility_qa_rollback ON v2_voice.callback_recipient_eligibilities`)
		stationServiceFixtureExec(t, ctx, owner, `DROP FUNCTION public.p8b_eligibility_qa_rollback()`)

		var receipt voicewire.CallbackRecipientEligibilityResponse
		raw := f.privateDrop(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, input)
		exactCutoff := park.ObservedAt.Add(2 * time.Second)
		if f.browserReady.Before(exactCutoff) {
			exactCutoff = f.browserReady
		}
		if err := json.Unmarshal(raw, &receipt); err != nil || receipt.Outcome != "stored" || !voicewire.IsUUID(receipt.EligibilityID) ||
			receipt.ExpiresAt == nil || !receipt.ExpiresAt.Equal(exactCutoff) || !receipt.ExpiresAt.After(park.ObservedAt) {
			t.Fatal("eligible recipient did not receive an exact single fresh bounded receipt")
		}
		var exact bool
		err = owner.QueryRowContext(ctx, `SELECT eligibility_id=$3 AND recipient_id=$4 AND request_id=$5 AND park_digest=$6
			AND expires_at=$7 AND issued_at>=$8 AND issued_at<expires_at FROM v2_voice.callback_recipient_eligibilities
			WHERE tenant_id=$1 AND attempt_id=$2`, input.Tenant, input.Attempt, receipt.EligibilityID, input.Recipient,
			input.Request, parkDigest[:], *receipt.ExpiresAt, *checkpoint.RecordedAt).Scan(&exact)
		if err != nil || !exact {
			t.Fatal("durable eligibility did not match the original Park decision and exact proposed B:", err)
		}
		f.countRows(eligibilityRows, 1)
		raw = f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, input, http.StatusOK)
		if !bytes.Equal(raw, []byte("{\"outcome\":\"replayed\"}\n")) {
			t.Fatal("a replacement eligibility caller recovered actionable authority")
		}
		wrong = input
		wrong.Recipient = stationServiceFixtureUUID(t)
		f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, wrong, http.StatusConflict)
		var parkReplay voicewire.CallbackStationParkCheckpointResponse
		raw = f.privatePost(f.parkLeaf, voicewire.CallbackStationParkCheckpointPath, park, http.StatusOK)
		if err := json.Unmarshal(raw, &parkReplay); err != nil || parkReplay.Outcome != "replayed" || parkReplay.Digest != checkpoint.Digest ||
			parkReplay.RecordedAt == nil || !parkReplay.RecordedAt.Equal(*checkpoint.RecordedAt) {
			t.Fatal("exact Park evidence replay did not preserve its historical outcome")
		}
		wrongPark = park
		wrongPark.Sequence++
		f.privatePost(f.parkLeaf, voicewire.CallbackStationParkCheckpointPath, wrongPark, http.StatusConflict)
		f.countRows(parkRows, 1)
		f.countRows(eligibilityRows, 1)
		f.noNativeRecipient()
	})

	t.Run("native Terminal wins before fresh eligibility", func(t *testing.T) {
		f := setup(t)
		park, input := f.prepareRecipient()
		park.ObservedAt = stationServiceFixtureClock(t, ctx, owner)
		input.ParkDigest = f.parkRecord(park).Digest
		var terminal voicewire.CallbackStationPairAck
		if err := json.Unmarshal(f.privatePost(f.pairLeaf, voicewire.CallbackStationPairPath, f.pair, http.StatusOK), &terminal); err != nil ||
			terminal.Outcome != "stored" || terminal.RecordedAt.IsZero() {
			t.Fatal("ordinary independent Park/Terminal receiver did not commit the exact station terminal")
		}
		f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, input, http.StatusForbidden)
		f.countRows(eligibilityRows, 0)
		f.noNativeRecipient()
	})

	t.Run("concurrent private callers get one executable result", func(t *testing.T) {
		f := setup(t)
		park, input := f.prepareRecipient()
		park.ObservedAt = stationServiceFixtureClock(t, ctx, owner)
		input.ParkDigest = f.parkRecord(park).Digest
		type concurrentEligibilityResult struct {
			reply browserLinkFixtureResponse
			err   error
		}
		start := make(chan struct{})
		replies := make(chan concurrentEligibilityResult, 2)
		for range 2 {
			client := f.pki.client(t, f.eligibleLeaf)
			go func() {
				<-start
				reply, err := browserLinkFixturePost(ctx, client, f.private, voicewire.ServerName,
					voicewire.CallbackRecipientEligibilityPath, nil, input, false)
				replies <- concurrentEligibilityResult{reply, err}
			}()
		}
		close(start)
		stored, replayed := 0, 0
		for range 2 {
			reply := <-replies
			if reply.err != nil || reply.reply.code != http.StatusOK {
				t.Fatalf("concurrent exact eligibility returned HTTP %d: %v", reply.reply.code, reply.err)
			}
			var body voicewire.CallbackRecipientEligibilityResponse
			if err := json.Unmarshal(reply.reply.body, &body); err != nil {
				t.Fatal("concurrent exact eligibility did not return its recognized receipt")
			}
			switch body.Outcome {
			case "stored":
				if !voicewire.IsUUID(body.EligibilityID) || body.ExpiresAt == nil || body.ExpiresAt.After(f.browserReady) {
					t.Fatal("concurrent winning eligibility did not preserve the exact readiness limit")
				}
				stored++
			case "replayed":
				if !bytes.Equal(reply.reply.body, []byte("{\"outcome\":\"replayed\"}\n")) {
					t.Fatal("concurrent losing eligibility exposed actionable metadata")
				}
				replayed++
			default:
				t.Fatalf("concurrent eligibility returned unknown outcome %q", body.Outcome)
			}
		}
		if stored != 1 || replayed != 1 {
			t.Fatalf("concurrent eligibility outcomes: stored=%d replayed=%d", stored, replayed)
		}
		f.countRows(eligibilityRows, 1)
		f.noNativeRecipient()
	})

	t.Run("actual replacement epoch revokes prior Park for fresh eligibility", func(t *testing.T) {
		f := setup(t)
		park, input := f.prepareRecipient()
		park.ObservedAt = stationServiceFixtureClock(t, ctx, owner)
		checkpoint := f.parkRecord(park)
		input.ParkDigest = checkpoint.Digest
		var newEpoch int64
		if err := f.controlDB.QueryRowContext(ctx, `SELECT v2_voice.advance_callback_browser_link_epoch($1)`,
			f.station.tenant).Scan(&newEpoch); err != nil || newEpoch != f.app.callbackBrowserLink.epoch+1 {
			t.Fatal("actual isolated Platform runtime did not advance the original linked epoch:", err)
		}
		now := stationServiceFixtureClock(t, ctx, owner)
		if !now.Before(f.browserReady) || now.Sub(park.ObservedAt) >= 2*time.Second {
			t.Fatal("replacement epoch test crossed readiness or Park freshness before the decision")
		}
		f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, input, http.StatusForbidden)
		f.countRows(parkRows, 1)
		f.countRows(eligibilityRows, 0)
		f.noNativeRecipient()
	})

	t.Run("browser readiness expires while the original reservation remains open", func(t *testing.T) {
		f := setup(t)
		park, input := f.prepareRecipient()
		stationServiceFixtureExec(t, ctx, owner, `SELECT pg_sleep(greatest(0,extract(epoch FROM $1::timestamptz-clock_timestamp())-0.6))`, f.browserReady)
		park.ObservedAt = stationServiceFixtureClock(t, ctx, owner)
		input.ParkDigest = f.parkRecord(park).Digest
		stationServiceFixtureExec(t, ctx, owner, `SELECT pg_sleep(greatest(0,extract(epoch FROM $1::timestamptz-clock_timestamp()))+0.02)`, f.browserReady)
		now := stationServiceFixtureClock(t, ctx, owner)
		if !now.After(f.browserReady) || !now.Before(f.browser.Deadline) || now.Sub(park.ObservedAt) >= 2*time.Second {
			t.Fatal("failure did not isolate elapsed browser readiness from the live original cutoff and fresh Park sample")
		}
		f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, input, http.StatusForbidden)
		f.countRows(parkRows, 1)
		f.countRows(eligibilityRows, 0)
		f.noNativeRecipient()
	})
	t.Log("exact recipient eligibility confirmed by current private Park and browser readiness, with independent role and failure checks")
}
