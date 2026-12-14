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
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalRecipientParkProof   = "/station-park-proof"
	physicalRecipientEligibility = "/station-recipient-eligibility"
)

type physicalRecipientParkScope struct {
	stationPairWitnessScope
	Challenge string `json:"challenge"`
}

type physicalRecipientControllerScope struct {
	Tenant    string `json:"tenant"`
	Attempt   string `json:"attempt"`
	Runtime   string `json:"runtime"`
	Request   string `json:"request"`
	Recipient string `json:"recipient"`
}

type physicalRecipientHTTP struct {
	path              string
	status            int
	fingerprint       [sha256.Size]byte
	purpose           string
	request, response []byte
	receivedAt        time.Time
	completedAt       time.Time
}

type physicalRecipientFixture struct {
	mode            string
	parkLeaf        tls.Certificate
	eligibilityLeaf tls.Certificate
	parkScope       physicalRecipientParkScope
	controllerScope physicalRecipientControllerScope
	events          chan physicalRecipientHTTP
}

func newPhysicalRecipientFixture(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	app *application, trust browserLinkFixturePKI, mode string) *physicalRecipientFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	parkDB := deliveryProjectionFixtureLogin(t, ctx, owner, config, callbackParkCheckpointRole)
	eligibilityDB := deliveryProjectionFixtureLogin(t, ctx, owner, config, callbackRecipientEligibilityRole)
	for _, db := range []*sql.DB{parkDB, eligibilityDB} {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	}
	service, err := newCallbackRecipientEligibilityService(ctx, parkDB, eligibilityDB)
	if err != nil {
		t.Fatal("initialize physical Park witness and recipient eligibility authority:", err)
	}
	app.callbackRecipientEligibility = service
	return &physicalRecipientFixture{
		mode: mode, parkLeaf: trust.issue(voicewire.CallbackStationParkWitnessName, x509.ExtKeyUsageClientAuth),
		eligibilityLeaf: trust.issue(voicewire.CallbackRecipientEligibilityName, x509.ExtKeyUsageClientAuth),
		events:          make(chan physicalRecipientHTTP, 8),
	}
}

func (f *physicalRecipientFixture) trace(t *testing.T, base http.Handler, custody *physicalCustodyFixture) http.Handler {
	if f == nil {
		return base
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || (r.URL.Path != voicewire.CallbackStationParkCheckpointPath && r.URL.Path != voicewire.CallbackRecipientEligibilityPath) {
			base.ServeHTTP(w, r)
			return
		}
		event, reply := recordPhysicalRecipientHTTP(w, r, base)
		if reply == nil {
			return
		}
		if err := custody.handoff(t, f, event); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		select {
		case f.events <- event:
		default:
			t.Error("unexpected additional physical recipient decisions")
		}
		_ = relayStationPairResponse(w, reply)
	})
}

func recordPhysicalRecipientHTTP(w http.ResponseWriter, r *http.Request, base http.Handler) (physicalRecipientHTTP, *httptest.ResponseRecorder) {
	receivedAt := time.Now().UTC()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return physicalRecipientHTTP{}, nil
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	reply := httptest.NewRecorder()
	base.ServeHTTP(reply, r)
	event := physicalRecipientHTTP{path: r.URL.Path, status: reply.Code, receivedAt: receivedAt,
		completedAt: time.Now().UTC(), request: body, response: bytes.Clone(reply.Body.Bytes())}
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 && len(r.TLS.VerifiedChains) > 0 {
		leaf := r.TLS.PeerCertificates[0]
		event.fingerprint = sha256.Sum256(leaf.Raw)
		if len(leaf.DNSNames) == 1 {
			event.purpose = leaf.DNSNames[0]
		}
	}
	return event, reply
}

func (event physicalRecipientHTTP) exactPeer(certificate tls.Certificate, purpose string) bool {
	return event.fingerprint == sha256.Sum256(certificate.Certificate[0]) && event.purpose == purpose
}

func (f *physicalRecipientFixture) prepare(t *testing.T, ctx context.Context, owner *sql.DB, pki stationServiceFixtureTLS,
	station stationPairWitnessScope, browserRequest string, revision, epoch int64) {
	t.Helper()
	if f == nil {
		return
	}
	f.parkScope = physicalRecipientParkScope{stationPairWitnessScope: station, Challenge: stationServiceFixtureUUID(t)}
	f.controllerScope = physicalRecipientControllerScope{Tenant: station.Tenant, Attempt: station.Attempt, Runtime: station.Runtime,
		Request: stationServiceFixtureUUID(t), Recipient: stationServiceFixtureUUID(t)}
	parkHash, eligHash := sha256.Sum256(f.parkLeaf.Certificate[0]), sha256.Sum256(f.eligibilityLeaf.Certificate[0])
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_recipient_eligibility_preparations
		(tenant_id,attempt_id,runtime_id,switch_core,adapter_boot,observation_id,browser_request_id,browser_revision,bound_epoch,
			challenge,recipient_id,request_id,witness_leaf_fingerprint,control_leaf_fingerprint,enabled,not_before,not_after)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,true,clock_timestamp(),clock_timestamp()+interval '1 minute')`,
		station.Tenant, station.Attempt, station.Runtime, station.SwitchCore, station.AdapterBoot, station.ObservationID, browserRequest,
		revision, epoch, f.parkScope.Challenge, f.controllerScope.Recipient, f.controllerScope.Request, parkHash[:], eligHash[:])
	writeStationPairPKI(t, physicalRecipientParkProof, pki, f.parkLeaf)
	writeStationPairPKI(t, physicalRecipientEligibility, pki, f.eligibilityLeaf)
	writeStationPairJSON(t, physicalRecipientParkProof, "scope.json", f.parkScope, 0o440)
	writeStationPairJSON(t, physicalRecipientEligibility, "scope.json", f.controllerScope, 0o440)
	writeStationPairJSON(t, stationPairControl, "recipient-stage.json", struct {
		Attempt   string `json:"attempt"`
		Challenge string `json:"challenge"`
	}{station.Attempt, f.parkScope.Challenge}, 0o640)
}

func (f *physicalRecipientFixture) next(t *testing.T, ctx context.Context, path string, status int) physicalRecipientHTTP {
	t.Helper()
	certificate, purpose := f.eligibilityLeaf, voicewire.CallbackRecipientEligibilityName
	if path == voicewire.CallbackStationParkCheckpointPath {
		certificate, purpose = f.parkLeaf, voicewire.CallbackStationParkWitnessName
	}
	select {
	case event := <-f.events:
		if event.path != path || event.status != status {
			t.Fatalf("physical recipient %s returned HTTP %d, wanted %s HTTP %d", event.path, event.status, path, status)
		}
		if !event.exactPeer(certificate, purpose) {
			t.Fatalf("physical recipient %s did not present the exact prepared and verified purpose leaf", path)
		}
		return event
	case <-ctx.Done():
		t.Fatalf("physical recipient did not complete %s", path)
		return physicalRecipientHTTP{}
	}
}

func (f *physicalRecipientFixture) confirm(t *testing.T, ctx context.Context, owner *sql.DB, pair callbackStationServicePair,
	readyUntil, originalDeadline time.Time) {
	t.Helper()
	if f == nil {
		return
	}
	parkEvent := f.next(t, ctx, voicewire.CallbackStationParkCheckpointPath, http.StatusOK)
	var park voicewire.CallbackStationParkCheckpoint
	var receipt voicewire.CallbackStationParkCheckpointResponse
	parkDigest := sha256.Sum256(parkEvent.request)
	if !wirejson.Decode(parkEvent.request, &park) || !wirejson.Decode(parkEvent.response, &receipt) ||
		receipt.Outcome != "stored" || receipt.Digest != hex.EncodeToString(parkDigest[:]) || receipt.RecordedAt == nil ||
		park.Tenant != f.parkScope.Tenant || park.Attempt != f.parkScope.Attempt || park.Runtime != f.parkScope.Runtime ||
		park.SwitchCore != f.parkScope.SwitchCore || park.AdapterBoot != f.parkScope.AdapterBoot ||
		park.ObservationID != f.parkScope.ObservationID || park.Challenge != f.parkScope.Challenge ||
		park.Leg != pair.Leg || park.Sequence != pair.Park.Sequence || !park.RawAt.Equal(pair.Park.RawAt) || !park.CommitAt.Equal(pair.CommitAt) ||
		park.ObservedAt.Before(park.RawAt) || park.ObservedAt.Before(park.CommitAt) || receipt.RecordedAt.Before(park.ObservedAt) {
		t.Fatal("live physical Park receipt did not match the exact scoped native Park and signed commitment")
	}
	var exact bool
	err := owner.QueryRowContext(ctx, `SELECT switch_core=$3 AND station_leg=$4 AND sequence=$5 AND raw_at=$6 AND commit_at=$7
		AND observed_at=$8 AND canonical_body=$9 AND digest=$10 AND recorded_at=$11
		FROM v2_voice.callback_station_park_checkpoints WHERE tenant_id=$1 AND attempt_id=$2`,
		park.Tenant, park.Attempt, park.SwitchCore, park.Leg, park.Sequence, park.RawAt, park.CommitAt, park.ObservedAt,
		parkEvent.request, parkDigest[:], *receipt.RecordedAt).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("physical Park database checkpoint did not match the independently witnessed pair:", err)
	}
	cutoff := originalDeadline
	for _, at := range []time.Time{readyUntil, park.ObservedAt.Add(2 * time.Second)} {
		if at.Before(cutoff) {
			cutoff = at
		}
	}
	if !receipt.RecordedAt.Before(cutoff) {
		t.Fatal("physical Park was not committed before the earliest original cutoff")
	}
	want := voicewire.CallbackRecipientEligibilityRequest{Tenant: f.controllerScope.Tenant, Attempt: f.controllerScope.Attempt,
		Runtime: f.controllerScope.Runtime, Request: f.controllerScope.Request, Recipient: f.controllerScope.Recipient,
		ParkDigest: receipt.Digest}
	request, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if f.mode == "stale" {
		denied := f.next(t, ctx, voicewire.CallbackRecipientEligibilityPath, http.StatusForbidden)
		if !bytes.Equal(denied.request, request) || len(denied.response) != 0 ||
			denied.receivedAt.Before(cutoff) || !denied.completedAt.Before(originalDeadline) {
			t.Fatal("stale physical eligibility did not send the exact denied request after its proof cutoff while the original offer was open")
		}
	} else {
		issued := f.next(t, ctx, voicewire.CallbackRecipientEligibilityPath, http.StatusOK)
		var decision voicewire.CallbackRecipientEligibilityResponse
		if !bytes.Equal(issued.request, request) || !wirejson.Decode(issued.response, &decision) || decision.Outcome != "stored" ||
			!voicewire.IsUUID(decision.EligibilityID) || decision.ExpiresAt == nil || !decision.ExpiresAt.Equal(cutoff) ||
			!issued.completedAt.Before(cutoff) {
			t.Fatal("physical recipient controller did not receive the exact first bounded eligibility")
		}
		err = owner.QueryRowContext(ctx, `SELECT eligibility_id=$3 AND recipient_id=$4 AND request_id=$5 AND park_digest=$6
			AND expires_at=$7 AND issued_at>=$8 AND issued_at<expires_at FROM v2_voice.callback_recipient_eligibilities
			WHERE tenant_id=$1 AND attempt_id=$2`, want.Tenant, want.Attempt, decision.EligibilityID, want.Recipient,
			want.Request, parkDigest[:], *decision.ExpiresAt, *receipt.RecordedAt).Scan(&exact)
		if err != nil || !exact {
			t.Fatal("physical recipient ledger did not retain the one original eligible B and exact Park proof:", err)
		}
		replay := f.next(t, ctx, voicewire.CallbackRecipientEligibilityPath, http.StatusOK)
		if !bytes.Equal(replay.request, request) || string(replay.response) != "{\"outcome\":\"replayed\"}\n" {
			t.Fatal("fresh physical eligibility process did not receive only the redacted outcome")
		}
	}
	f.assertFinalCounts(t, ctx, owner)
}

func (f *physicalRecipientFixture) assertFinalCounts(t *testing.T, ctx context.Context, owner *sql.DB) {
	t.Helper()
	if f == nil {
		return
	}
	eligible := 1
	if f.mode == "stale" {
		eligible = 0
	}
	var checkpoints, decisions int
	err := owner.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM v2_voice.callback_station_park_checkpoints
		WHERE tenant_id=$1 AND attempt_id=$2),(SELECT count(*) FROM v2_voice.callback_recipient_eligibilities
		WHERE tenant_id=$1 AND attempt_id=$2)`, f.parkScope.Tenant, f.parkScope.Attempt).Scan(&checkpoints, &decisions)
	if err != nil || checkpoints != 1 || decisions != eligible {
		t.Fatalf("physical recipient persisted %d Park and %d eligibility rows, expected one Park and %d eligibility: %v",
			checkpoints, decisions, eligible, err)
	}
	select {
	case <-f.events:
		t.Fatal("unexpected additional physical Park or recipient eligibility request")
	default:
	}
}
