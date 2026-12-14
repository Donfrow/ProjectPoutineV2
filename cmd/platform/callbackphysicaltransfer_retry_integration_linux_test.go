//go:build callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/voicewire"
)

type transferRetryQuery struct{}

type transferRetryTrace struct {
	calls, timeouts atomic.Int32
}

func (trace *transferRetryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	if strings.Contains(data.SQL, "v2_voice.transfer_callback_custody_physical(") {
		trace.calls.Add(1)
		return context.WithValue(ctx, transferRetryQuery{}, true)
	}
	return ctx
}

func (trace *transferRetryTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	var postgres *pgconn.PgError
	if ctx.Value(transferRetryQuery{}) == true && errors.As(data.Err, &postgres) && postgres.Code == "55P03" {
		trace.timeouts.Add(1)
	}
}

func TestInstalledPhysicalTransferAdvisoryRetryPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_EXACT_PHYSICAL_TRANSFER_RETRY_QA") != "1" {
		t.Skip("requires the isolated exact installed callback schema and private transfer route")
	}
	baseline := os.Getenv("V2_CALLBACK_EXACT_PHYSICAL_TRANSFER_BASELINE_QA") == "1"
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	owner, config := deliveryProjectionFixtureDB(t, ctx)
	for _, role := range []string{callbackParkCheckpointRole, callbackRecipientEligibilityRole, callbackBrowserLinkControlRole,
		callbackBrowserLinkRuntimeRole, callbackStationServiceExecutor, callbackStationServiceWitness} {
		stationServiceFixtureExec(t, ctx, owner, "ALTER ROLE "+role+" LOGIN")
	}
	for _, mode := range []string{"short lock", "sustained lock", "non-advisory row lock", "wrong proof", "elapsed cutoff"} {
		t.Run(mode, func(t *testing.T) {
			qualifyInstalledPhysicalTransfer(t, ctx, owner, config, mode, baseline)
		})
	}
}

func qualifyInstalledPhysicalTransfer(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig, mode string, baseline bool) {
	t.Helper()
	f := newRecipientEligibilityFixture(t, ctx, owner, config, callbackParkCheckpointRole, callbackRecipientEligibilityRole,
		voicewire.CallbackStationParkWitnessName, voicewire.CallbackRecipientEligibilityName)
	trace := &transferRetryTrace{}
	dbConfig := config.Copy()
	dbConfig.Tracer = trace
	transferDB := deliveryProjectionFixtureLogin(t, ctx, owner, dbConfig, callbackPhysicalTransferRole)
	witnessDB := deliveryProjectionFixtureLogin(t, ctx, owner, config, callbackPhysicalCustodyWitnessRole)
	privateRoot := newBrowserLinkFixturePKI(t)
	witnessLeaf := privateRoot.issue(voicewire.CallbackPhysicalCustodyWitnessName, x509.ExtKeyUsageClientAuth)
	transferLeaf := privateRoot.issue(voicewire.CallbackPhysicalCustodyTransferName, x509.ExtKeyUsageClientAuth)
	activation := &callbackRecipientActivation{clientCA: privateRoot.issuer,
		scope: callbackPhysicalEndScope{tenant: f.station.tenant, runtime: f.station.runtime}}
	activation.pins[2], activation.pins[3] = sha256.Sum256(witnessLeaf.Certificate[0]), sha256.Sum256(transferLeaf.Certificate[0])
	activation.dbs[2], activation.dbs[3] = witnessDB, transferDB
	private := startBrowserLinkFixturePrivate(t, privateRoot, activation.privateHandler(http.NotFoundHandler()), nil, nil)
	witnessClient, transferClient := privateRoot.client(t, witnessLeaf), privateRoot.client(t, transferLeaf)
	checkpoint, recipient := f.prepareRecipient()
	readyProof := sha256.Sum256([]byte("one exact disposable custody readiness " + recipient.Request))
	planDigest, readyDigest := sha256.Sum256([]byte("isolated custody plan "+recipient.Request)), sha256.Sum256(readyProof[:])
	nonce := stationServiceFixtureUUID(t)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_custody_preparations
		(tenant_id,attempt_id,runtime_id,request_id,recipient_id,plan_digest,challenge,witness_leaf_fingerprint,
		 transfer_leaf_fingerprint,witness_role_oid,transfer_role_oid,proof_source,enabled,not_before,not_after,readiness_nonce,readiness_digest)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::regrole::oid,$11::regrole::oid,'physical-admission-v1',
		 true,clock_timestamp()-interval '1 second',$12,$13,$14)`,
		recipient.Tenant, recipient.Attempt, recipient.Runtime, recipient.Request, recipient.Recipient, planDigest[:], checkpoint.Challenge,
		activation.pins[2][:], activation.pins[3][:], callbackPhysicalCustodyWitnessRole, callbackPhysicalTransferRole, f.station.deadline,
		nonce, readyDigest[:])
	checkpoint.ObservedAt = stationServiceFixtureClock(t, ctx, owner)
	recipient.ParkDigest = f.parkRecord(checkpoint).Digest
	var eligibility voicewire.CallbackRecipientEligibilityResponse
	eligibilityRaw := f.privatePost(f.eligibleLeaf, voicewire.CallbackRecipientEligibilityPath, recipient, http.StatusOK)
	if err := json.Unmarshal(eligibilityRaw, &eligibility); err != nil || eligibility.Outcome != "stored" || eligibility.ExpiresAt == nil {
		t.Fatal("expected exact committed original recipient eligibility")
	}
	boundAt := stationServiceFixtureClock(t, ctx, owner)
	attestation := voicewire.CallbackCustodyAttestation{
		Tenant: checkpoint.Tenant, Attempt: checkpoint.Attempt, Runtime: checkpoint.Runtime, SwitchCore: checkpoint.SwitchCore,
		AdapterBoot: checkpoint.AdapterBoot, ObservationID: checkpoint.ObservationID, Station: checkpoint.Leg, Recipient: recipient.Recipient,
		ParkSequence: checkpoint.Sequence, ParkRawAt: checkpoint.RawAt, ParkCommitAt: checkpoint.CommitAt, ParkDigest: recipient.ParkDigest,
		EligibilityID: eligibility.EligibilityID, PlanDigest: hex.EncodeToString(planDigest[:]), Challenge: checkpoint.Challenge, BoundAt: boundAt,
	}
	path := voicewire.CallbackCustodyAttestationPath
	reply, err := browserLinkFixturePost(ctx, witnessClient, private, voicewire.ServerName, path, nil, attestation, false)
	var receipt voicewire.CallbackCustodyAttestationResponse
	if err := json.Unmarshal(requireBrowserLinkFixtureReply(t, reply, err, http.StatusOK), &receipt); err != nil || receipt.Outcome != "stored" {
		t.Fatal("the scoped private physical witness did not commit its original attestation")
	}
	var cutoff time.Time
	if err := owner.QueryRowContext(ctx, `SELECT least(a.expires_at,e.expires_at,p.observed_at+interval '2 seconds',b.ready_until)
		FROM v2_voice.callback_custody_attestations a JOIN v2_voice.callback_recipient_eligibilities e USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_station_park_checkpoints p USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_browser_station_links b USING (tenant_id,attempt_id)
		WHERE (a.tenant_id,a.attempt_id)=($1,$2)`, recipient.Tenant, recipient.Attempt).Scan(&cutoff); err != nil ||
		!cutoff.After(time.Now()) || cutoff.After(boundAt.Add(time.Second)) {
		t.Fatal("real physical transfer did not retain its original authority cutoff:", err)
	}
	request := voicewire.CallbackPhysicalTransferRequest{Tenant: recipient.Tenant, Attempt: recipient.Attempt, Runtime: recipient.Runtime,
		Request: recipient.Request, EligibilityID: eligibility.EligibilityID, CustodyDigest: receipt.Digest,
		ReadinessNonce: nonce, ReadinessProof: hex.EncodeToString(readyProof[:])}
	send := func(ctx context.Context) (browserLinkFixtureResponse, error) {
		return browserLinkFixturePost(ctx, transferClient, private, voicewire.ServerName, voicewire.CallbackPhysicalCustodyTransferPath, nil, request, false)
	}

	switch mode {
	case "wrong proof":
		request.ReadinessProof = strings.Repeat("e", 64)
		reply, err := send(ctx)
		requireBrowserLinkFixtureReply(t, reply, err, http.StatusForbidden)
	case "elapsed cutoff":
		select {
		case <-time.After(time.Until(cutoff.Add(15 * time.Millisecond))):
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		reply, err := send(ctx)
		requireBrowserLinkFixtureReply(t, reply, err, http.StatusForbidden)
	default:
		reply := underPhysicalTransferRetryLock(t, ctx, owner, config, recipient.Tenant, recipient.Attempt, mode, baseline, send)
		if mode == "short lock" && !baseline {
			var granted voicewire.CallbackPhysicalTransferResponse
			if err := json.Unmarshal(requireBrowserLinkFixtureReply(t, reply, nil, http.StatusOK), &granted); err != nil ||
				granted.Outcome != "stored" || !granted.Matches(request) || !granted.OriginalDeadline.Equal(f.station.deadline) ||
				!granted.ExecuteUntil.Equal(cutoff) {
				t.Fatal("retry did not return the first exact native capability under the original cutoff")
			}
			if trace.calls.Load() != 2 || trace.timeouts.Load() != 1 {
				t.Fatalf("fresh retry used %d calls and %d lock timeouts", trace.calls.Load(), trace.timeouts.Load())
			}
			f.countRows("callback_custody_execution_grants", 1)
			f.countRows("callback_joined_attempts", 1)
			result, err := send(ctx)
			if got := requireBrowserLinkFixtureReply(t, result, err, http.StatusOK); string(got) != custodyReplayOnly {
				t.Fatal("replay disclosed the native grant")
			}
			return
		}
		requireBrowserLinkFixtureReply(t, reply, nil, http.StatusServiceUnavailable)
	}
	f.countRows("callback_custody_execution_grants", 0)
	f.countRows("callback_joined_attempts", 0)
	wantCalls, wantTimeouts := int32(1), int32(0)
	if mode == "short lock" || mode == "sustained lock" || mode == "non-advisory row lock" {
		wantTimeouts = 1
	}
	if mode == "sustained lock" && !baseline {
		wantCalls, wantTimeouts = 2, 2
	}
	if trace.calls.Load() != wantCalls || trace.timeouts.Load() != wantTimeouts {
		t.Fatalf("wrong number of bounded reads: %d calls and %d lock timeouts", trace.calls.Load(), trace.timeouts.Load())
	}
}

func underPhysicalTransferRetryLock(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig, tenant, attempt, mode string,
	baseline bool, send func(context.Context) (browserLinkFixtureResponse, error),
) browserLinkFixtureResponse {
	t.Helper()
	locker, err := pgx.ConnectConfig(ctx, config.Copy())
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close(context.Background())
	tx, err := locker.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	advisory := mode != "non-advisory row lock"
	takeLock := "SELECT pg_advisory_xact_lock(hashtextextended($1,963634))"
	args := []any{tenant}
	if !advisory {
		takeLock = `SELECT FROM v2_voice.callback_custody_preparations WHERE (tenant_id,attempt_id)=($1,$2) FOR UPDATE`
		args = append(args, attempt)
	}
	if _, err := tx.Exec(ctx, takeLock, args...); err != nil {
		t.Fatal(err)
	}
	type result struct {
		reply browserLinkFixtureResponse
		err   error
	}
	complete := make(chan result, 1)
	go func() {
		reply, err := send(ctx)
		complete <- result{reply, err}
	}()
	waited := make(map[time.Time]bool)
	release := mode == "short lock" && !baseline
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		var when time.Time
		err := owner.QueryRowContext(ctx, `SELECT query_start FROM pg_stat_activity WHERE datname=current_database() AND usename=$1
			AND wait_event_type='Lock' AND (wait_event='advisory')=$3 AND query LIKE '%v2_voice.transfer_callback_custody_physical(%'
			AND $2=ANY(pg_blocking_pids(pid))`, callbackPhysicalTransferRole, int32(locker.PgConn().PID()), advisory).Scan(&when)
		if err == nil {
			waited[when] = true
		} else if err != sql.ErrNoRows {
			t.Fatal("observe exact physical transfer advisory wait:", err)
		}
		if release && len(waited) == 2 {
			if err := tx.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			release = false
		}
		select {
		case got := <-complete:
			if got.err != nil || len(waited) == 0 {
				t.Fatalf("expected actual PostgreSQL contention with an authenticated response: %v", got.err)
			}
			return got.reply
		case <-tick.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
