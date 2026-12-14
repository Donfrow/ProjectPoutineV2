package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

func requireStationServicePairCount(t *testing.T, ctx context.Context, db *sql.DB, f stationServiceAttemptFixture, want int) {
	t.Helper()
	var count int
	err := db.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.callback_station_service_evidence
		WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.attempt).Scan(&count)
	if err != nil || count != want {
		t.Fatalf("station pair durable row count %d, want %d: %v", count, want, err)
	}
}

func assertStationServicePairRows(t *testing.T, ctx context.Context, db *sql.DB, pair callbackStationServicePair, ack stationServiceFixtureReply) {
	t.Helper()
	b, err := json.Marshal(pair)
	if err != nil || ack.RecordedAt == nil {
		t.Fatal("station pair did not return an exact recorded time")
	}
	expected := sha256.Sum256(b)
	if ack.Digest != hex.EncodeToString(expected[:]) {
		t.Fatal("station pair acknowledgement did not bind the exact canonical pair")
	}
	rows, err := db.QueryContext(ctx, `SELECT kind,sequence,raw_at,canonical_body,digest,recorded_at,
		  evidence_version,commit_at,adapter_boot,switch_core,observation_id,leg
		FROM v2_voice.callback_station_service_evidence WHERE tenant_id=$1 AND attempt_id=$2 AND runtime_id=$3
		ORDER BY sequence`, pair.Tenant, pair.Attempt, pair.Runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for _, fact := range []struct {
		kind string
		callbackStationServicePairFact
	}{{"station_park", pair.Park}, {"station_terminal", pair.Terminal}} {
		var kind, boot, core, observation, leg string
		var sequence int64
		var version int
		var raw, recorded, committed time.Time
		var body, digest []byte
		if !rows.Next() {
			t.Fatalf("station pair missing %s: %v", fact.kind, rows.Err())
		}
		err := rows.Scan(&kind, &sequence, &raw, &body, &digest, &recorded, &version, &committed, &boot, &core, &observation, &leg)
		if err != nil || kind != fact.kind || sequence != fact.Sequence || !raw.Equal(fact.RawAt) ||
			!bytes.Equal(body, b) || !bytes.Equal(digest, expected[:]) || !recorded.Equal(*ack.RecordedAt) ||
			version != 2 || !committed.Equal(pair.CommitAt) || boot != pair.AdapterBoot || core != pair.SwitchCore ||
			observation != pair.ObservationID || leg != pair.Leg {
			t.Fatalf("station pair did not store the exact %s and shared raw proof: %v", fact.kind, err)
		}
	}
	if rows.Next() || rows.Err() != nil {
		t.Fatalf("station pair did not retain exactly two rows: %v", rows.Err())
	}
}

func TestCallbackStationPairHTTPPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_STATION_SERVICE_TEST") != "1" {
		t.Skip("requires disposable callback station service qualification")
	}
	ctx, stop := context.WithTimeout(context.Background(), 40*time.Second)
	defer stop()
	owner, config := stationServiceFixtureDB(t, ctx)
	executorDB := stationServiceFixtureLogin(t, ctx, owner, config, callbackStationServiceExecutor)
	witnessDB := stationServiceFixtureLogin(t, ctx, owner, config, callbackStationServiceWitness)
	service, err := newCallbackStationService(ctx, executorDB, witnessDB)
	if err != nil {
		t.Fatal(err)
	}
	pki := newStationServiceFixtureTLS(t)
	executor, witness := pki.client(t, pki.executor), pki.client(t, pki.witness)
	switcher := pki.client(t, pki.switcher)
	fallback := voiceRoleHandler(http.NotFoundHandler())
	off := pki.start(t, fallback, false)
	private := service.privateHandler(fallback)
	sent := make(chan stationServiceFixtureReply, 1)
	live := pki.start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != callbackStationServicePairPath || r.Header.Get("X-Station-QA-Drop-Reply") != "1" {
			private.ServeHTTP(w, r)
			return
		}
		buffer := httptest.NewRecorder()
		private.ServeHTTP(buffer, r)
		var ack stationServiceFixtureReply
		if buffer.Code == http.StatusOK {
			_ = json.Unmarshal(buffer.Body.Bytes(), &ack)
		}
		sent <- ack
		connection, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_ = connection.Close()
		}
	}), true)
	pairAttempt, legacyAttempt, alternate := seedStationServiceFixtureVersions(t, ctx, owner, 2, 1)
	post := func(client *http.Client, server *httptest.Server, path string, body any, want int) stationServiceFixtureReply {
		t.Helper()
		status, raw, err := stationServiceFixturePost(ctx, client, server, path, body, false)
		return requireStationServiceFixtureReply(t, status, raw, err, want)
	}
	evidence := func(body callbackStationServicePair, want int) stationServiceFixtureReply {
		t.Helper()
		return post(witness, live, callbackStationServicePairPath, body, want)
	}

	// Existing callers still use the normal role wrapper when station access
	// is disabled. A new witness cannot reach the route or complete TLS.
	post(switcher, off, callbackStationServicePairPath, struct{}{}, http.StatusNotFound)
	if status, _, err := stationServiceFixturePost(ctx, witness, off, callbackStationServicePairPath, struct{}{}, false); err == nil || status != 0 {
		t.Fatal("gate off accepted the station pair witness certificate")
	}
	for _, attempt := range []stationServiceAttemptFixture{pairAttempt, legacyAttempt} {
		grantStationServiceFixture(t, ctx, owner, attempt, callbackStationServiceExecutor, "claim", pki.executor)
		grantStationServiceFixture(t, ctx, owner, attempt, callbackStationServiceWitness, "witness", pki.witness)
		claim := post(executor, live, callbackStationServiceClaimPath, attempt.claim(), http.StatusOK)
		if claim.Outcome != "stored" || claim.Deadline == nil || !claim.Deadline.Equal(attempt.deadline) {
			t.Fatal("station pair fixture did not commit the original guarded claim")
		}
	}
	for _, flip := range []struct {
		attempt stationServiceAttemptFixture
		version int
	}{{pairAttempt, 1}, {legacyAttempt, 2}} {
		_, err := owner.ExecContext(ctx, `UPDATE v2_voice.callback_station_service_intents SET evidence_version=$3
			WHERE tenant_id=$1 AND attempt_id=$2`, flip.attempt.tenant, flip.attempt.attempt, flip.version)
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != "23514" {
			t.Fatalf("provisioned evidence version was mutable after claim: %v", err)
		}
	}

	pair := callbackStationServicePair{
		Tenant: pairAttempt.tenant, Attempt: pairAttempt.attempt, Runtime: pairAttempt.runtime,
		Leg: stationServiceFixtureUUID(t),
	}
	var issued time.Time
	if err := owner.QueryRowContext(ctx, `SELECT switch_core,adapter_boot,observation_id,issued_at
		FROM v2_voice.callback_station_claims WHERE tenant_id=$1 AND attempt_id=$2`, pair.Tenant, pair.Attempt).
		Scan(&pair.SwitchCore, &pair.AdapterBoot, &pair.ObservationID, &issued); err != nil {
		t.Fatal(err)
	}
	issued = issued.UTC()
	pair.CommitAt = issued.Add(4 * time.Microsecond)
	pair.Park = callbackStationServicePairFact{Sequence: 970, RawAt: issued.Add(3 * time.Microsecond)}
	pair.Terminal = callbackStationServicePairFact{Sequence: 971, RawAt: issued.Add(2 * time.Microsecond)}
	legacyPark := callbackStationServiceEvidence{
		Tenant: legacyAttempt.tenant, Attempt: legacyAttempt.attempt, Runtime: legacyAttempt.runtime, Kind: "station_park",
		Leg: stationServiceFixtureUUID(t), Sequence: 971, RawAt: stationServiceFixtureClock(t, ctx, owner),
	}
	legacyStored := post(witness, live, callbackStationServiceEvidencePath, legacyPark, http.StatusOK)
	if legacyStored.Outcome != "stored" || legacyStored.RecordedAt == nil {
		t.Fatal("the original single-event witness route did not persist compatible evidence")
	}
	assertStationServiceFixtureEvidence(t, ctx, owner, legacyPark, legacyStored)
	pairVersionOne := pair
	pairVersionOne.Attempt = legacyAttempt.attempt
	pairVersionOne.CommitAt = legacyPark.RawAt
	pairVersionOne.Park = callbackStationServicePairFact{Sequence: 979, RawAt: legacyPark.RawAt}
	pairVersionOne.Terminal = callbackStationServicePairFact{Sequence: 980, RawAt: legacyPark.RawAt}
	evidence(pairVersionOne, http.StatusForbidden)
	downgrade := callbackStationServiceEvidence{Tenant: pair.Tenant, Attempt: pair.Attempt, Runtime: pair.Runtime,
		Kind: "station_park", Leg: pair.Leg, Sequence: pair.Park.Sequence, RawAt: pair.Park.RawAt}
	post(witness, live, callbackStationServiceEvidencePath, downgrade, http.StatusForbidden)

	// A collision in the second row must roll back the otherwise eligible
	// Park row. Separate sequence keys isolate the global Park-leg check.
	evidence(pair, http.StatusConflict)
	requireStationServicePairCount(t, ctx, owner, pairAttempt, 0)
	pair.Park.Sequence = 973
	pair.Terminal.Sequence = 974
	wrong := pair
	wrong.Leg = legacyPark.Leg
	evidence(wrong, http.StatusConflict)
	requireStationServicePairCount(t, ctx, owner, pairAttempt, 0)
	requireStationServicePairCount(t, ctx, owner, legacyAttempt, 1)

	post(executor, live, callbackStationServicePairPath, pair, http.StatusForbidden)
	post(switcher, live, callbackStationServicePairPath, pair, http.StatusForbidden)
	for _, mutate := range []func(*callbackStationServicePair){
		func(p *callbackStationServicePair) { p.Runtime = alternate },
		func(p *callbackStationServicePair) { p.SwitchCore = alternate },
		func(p *callbackStationServicePair) { p.AdapterBoot = alternate },
		func(p *callbackStationServicePair) { p.ObservationID = alternate },
		func(p *callbackStationServicePair) { p.CommitAt = pairAttempt.deadline.UTC() },
		func(p *callbackStationServicePair) { p.Park.RawAt = pairAttempt.deadline.UTC() },
	} {
		wrong = pair
		mutate(&wrong)
		evidence(wrong, http.StatusForbidden)
	}
	wrong = pair
	wrong.Terminal.Sequence = wrong.Park.Sequence
	evidence(wrong, http.StatusBadRequest)
	var reordered map[string]json.RawMessage
	body, err := json.Marshal(pair)
	if err != nil || json.Unmarshal(body, &reordered) != nil {
		t.Fatal("could not construct a noncanonical station pair payload")
	}
	post(witness, live, callbackStationServicePairPath, reordered, http.StatusBadRequest)

	// A valid TLS witness whose exact fingerprint has been replaced in the
	// provisioned grant has no usable database authorization.
	witnessHash := sha256.Sum256(pki.witness.Certificate[0])
	otherHash := sha256.Sum256(pki.other.Certificate[0])
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_station_service_grants SET leaf_fingerprint=$3
		WHERE tenant_id=$1 AND attempt_id=$2 AND purpose='witness'`, pair.Tenant, pair.Attempt, otherHash[:])
	evidence(pair, http.StatusForbidden)
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_station_service_grants SET leaf_fingerprint=$3
		WHERE tenant_id=$1 AND attempt_id=$2 AND purpose='witness'`, pair.Tenant, pair.Attempt, witnessHash[:])
	requireStationServicePairCount(t, ctx, owner, pairAttempt, 0)

	status, raw, err := stationServiceFixturePost(ctx, witness, live, callbackStationServicePairPath, pair, true)
	if err == nil || status != 0 || len(raw) != 0 {
		t.Fatal("lost station pair TLS acknowledgement reached the client")
	}
	var first stationServiceFixtureReply
	select {
	case first = <-sent:
		if first.Outcome != "stored" {
			t.Fatal("lost station pair acknowledgement did not follow a committed pair")
		}
	case <-ctx.Done():
		t.Fatal("live witness did not reach the committed pair acknowledgement")
	}
	assertStationServicePairRows(t, ctx, owner, pair, first)
	post(witness, live, callbackStationServiceEvidencePath, downgrade, http.StatusForbidden)
	wrong = pair
	wrong.Terminal.RawAt = wrong.Terminal.RawAt.Add(time.Microsecond)
	evidence(wrong, http.StatusConflict)
	assertStationServicePairRows(t, ctx, owner, pair, first)

	stationServiceFixtureExec(t, ctx, owner, `SELECT pg_sleep(greatest(0,extract(epoch FROM $1::timestamptz-clock_timestamp()))+0.01)`, pairAttempt.deadline)
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_station_runtimes SET retired_at=clock_timestamp()
		WHERE tenant_id=$1 AND runtime_id=$2`, pair.Tenant, pair.Runtime)
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_station_service_grants
		SET not_before=clock_timestamp()-interval '2 minutes',not_after=clock_timestamp()-interval '1 minute'
		WHERE tenant_id=$1 AND attempt_id=$2 AND purpose='witness'`, pair.Tenant, pair.Attempt)
	evidence(pair, http.StatusForbidden)
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_station_service_grants
		SET not_before=clock_timestamp()-interval '1 second',not_after=clock_timestamp()+interval '1 minute'
		WHERE tenant_id=$1 AND attempt_id=$2 AND purpose='witness'`, pair.Tenant, pair.Attempt)
	replacement := pki.client(t, pki.witness)
	replay := post(replacement, live, callbackStationServicePairPath, pair, http.StatusOK)
	if replay.Outcome != "replayed" || replay.Digest != first.Digest || replay.RecordedAt == nil ||
		!replay.RecordedAt.Equal(*first.RecordedAt) {
		t.Fatal("historical committed station pair lost its exact receipt after TLS reply loss")
	}
	legacyReplay := post(replacement, live, callbackStationServiceEvidencePath, legacyPark, http.StatusOK)
	if legacyReplay.Outcome != "replayed" || legacyReplay.Digest != legacyStored.Digest || legacyReplay.RecordedAt == nil ||
		!legacyReplay.RecordedAt.Equal(*legacyStored.RecordedAt) {
		t.Fatal("historical legacy receipt changed when the pair ledger was used")
	}
	assertStationServicePairRows(t, ctx, owner, pair, first)
	requireStationServicePairCount(t, ctx, owner, legacyAttempt, 1)
	assertStationServiceFixtureCapacity(t, ctx, owner, pairAttempt, true)
	assertStationServiceFixtureCapacity(t, ctx, owner, legacyAttempt, true)
	t.Log("station service mTLS stored one exact atomic pair with inverted raw clocks, preserved v1 receipts and recovered the historical acknowledgement")
}
