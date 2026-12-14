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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/identity"
)

type stationClaimV2FixtureResponse struct {
	Outcome       string    `json:"outcome"`
	Tenant        string    `json:"tenant"`
	Attempt       string    `json:"attempt"`
	Runtime       string    `json:"runtime"`
	Request       string    `json:"request"`
	Binding       string    `json:"binding"`
	Queue         string    `json:"queue"`
	SwitchCore    string    `json:"switchCore"`
	AdapterBoot   string    `json:"adapterBoot"`
	ObservationID string    `json:"observationId"`
	TokenDigest   string    `json:"tokenDigest"`
	IssuedAt      time.Time `json:"issuedAt"`
	Deadline      time.Time `json:"deadline"`
}

const stationClaimV2TestSQL = `SELECT outcome FROM v2_voice.claim_callback_station_service_v2($1,$2,$3,$4,$5)`

func exactStationClaimV2Fixture(t *testing.T, ctx context.Context, db *sql.DB, f stationServiceAttemptFixture, raw []byte) {
	t.Helper()
	expected := stationClaimV2FixtureResponse{
		Outcome: "stored", Tenant: f.tenant, Attempt: f.attempt, Runtime: f.runtime, Request: f.request,
	}
	var digest []byte
	var same bool
	err := db.QueryRowContext(ctx, `SELECT c.binding,c.queue_id,c.switch_core,c.adapter_boot,c.observation_id,c.token_digest,c.issued_at,c.deadline,
			c.issued_at=i.claimed_at AND c.token_digest=i.token_digest AND c.deadline=r.deadline
			AND c.binding=r.binding AND c.queue_id=r.queue_id AND i.request_id=$4
		FROM v2_voice.callback_station_claims c
		JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
		WHERE c.tenant_id=$1 AND c.attempt_id=$2 AND c.runtime_id=$3`, f.tenant, f.attempt, f.runtime, f.request).
		Scan(&expected.Binding, &expected.Queue, &expected.SwitchCore, &expected.AdapterBoot,
			&expected.ObservationID, &digest, &expected.IssuedAt, &expected.Deadline, &same)
	if err != nil || !same || len(digest) != sha256.Size || !expected.IssuedAt.Before(expected.Deadline) || !expected.Deadline.Equal(f.deadline) {
		t.Fatalf("claim v2 did not preserve the exact persisted original authority: %v", err)
	}
	expected.TokenDigest = hex.EncodeToString(digest)
	expected.IssuedAt, expected.Deadline = expected.IssuedAt.UTC(), expected.Deadline.UTC()
	canonical, err := json.Marshal(expected)
	if err != nil || !bytes.Equal(append(canonical, '\n'), raw) {
		t.Fatal("first claim v2 response differed from exact canonical durable authority")
	}
}

func requireStationClaimV2Replay(t *testing.T, status int, body []byte, err error) {
	t.Helper()
	requireStationServiceFixtureReply(t, status, body, err, http.StatusOK)
	if string(body) != "{\"outcome\":\"replayed\"}\n" {
		t.Fatal("historical claim replay contained executable or extra data")
	}
}

func stationClaimV2FixtureFault(t *testing.T, ctx context.Context, db *sql.DB, trigger, action string) func() {
	t.Helper()
	const fault = "station_claim_v2_qa_fault"
	stationServiceFixtureExec(t, ctx, db, `CREATE FUNCTION public.`+fault+`() RETURNS trigger
		LANGUAGE plpgsql AS $$ BEGIN `+action+`; RETURN NEW; END $$`)
	stationServiceFixtureExec(t, ctx, db, `CREATE `+trigger+` EXECUTE FUNCTION public.`+fault+`()`)
	active := true
	clear := func() {
		if !active {
			return
		}
		active = false
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		for _, statement := range []string{
			`DROP TRIGGER ` + fault + ` ON v2_voice.callback_station_claims`,
			`DROP FUNCTION public.` + fault + `()`,
		} {
			if _, err := db.ExecContext(cleanup, statement); err != nil {
				t.Error("remove disposable claim v2 fault:", err)
			}
		}
	}
	t.Cleanup(clear)
	return clear
}

func TestCallbackStationClaimV2HTTPPostgres(t *testing.T) {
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
	other, switcher := pki.client(t, pki.other), pki.client(t, pki.switcher)
	fallback := voiceRoleHandler(http.NotFoundHandler())
	off := pki.start(t, fallback, false)
	private := service.privateHandler(fallback)
	lost := make(chan []byte, 1)
	live := pki.start(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != callbackStationServiceClaimV2Path || r.Header.Get("X-Station-QA-Drop-Reply") != "1" {
			private.ServeHTTP(w, r)
			return
		}
		response := httptest.NewRecorder()
		private.ServeHTTP(response, r)
		var result []byte
		if response.Code == http.StatusOK {
			result = bytes.Clone(response.Body.Bytes())
		}
		lost <- result
		connection, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = connection.Close()
		}
	}), true)
	post := func(t *testing.T, client *http.Client, path string, input callbackStationServiceClaim, want int) []byte {
		t.Helper()
		status, body, err := stationServiceFixturePost(ctx, client, live, path, input, false)
		requireStationServiceFixtureReply(t, status, body, err, want)
		return body
	}
	replayBoth := func(t *testing.T, client *http.Client, f stationServiceAttemptFixture) {
		t.Helper()
		for _, path := range []string{callbackStationServiceClaimPath, callbackStationServiceClaimV2Path} {
			status, body, err := stationServiceFixturePost(ctx, client, live, path, f.claim(), false)
			requireStationClaimV2Replay(t, status, body, err)
		}
	}
	grant := func(t *testing.T, f stationServiceAttemptFixture) {
		t.Helper()
		grantStationServiceFixture(t, ctx, owner, f, callbackStationServiceExecutor, "claim", pki.executor)
	}

	t.Run("original first authority and exact cross-version replay", func(t *testing.T) {
		v2, v1, alternate := seedStationServiceFixtureVersions(t, ctx, owner, 2, 1)
		status, raw, err := stationServiceFixturePost(ctx, switcher, off, callbackStationServiceClaimV2Path, v2.claim(), false)
		requireStationServiceFixtureReply(t, status, raw, err, http.StatusNotFound)
		if status, _, err := stationServiceFixturePost(ctx, executor, off, callbackStationServiceClaimV2Path, v2.claim(), false); err == nil || status != 0 {
			t.Fatal("the disabled station service admitted the new executor certificate")
		}
		post(t, executor, callbackStationServiceClaimV2Path, v2.claim(), http.StatusForbidden)
		grant(t, v2)
		grant(t, v1)
		for _, denied := range []*http.Client{witness, other, switcher} {
			post(t, denied, callbackStationServiceClaimV2Path, v2.claim(), http.StatusForbidden)
		}
		wrong := v2.claim()
		wrong.Runtime = alternate
		post(t, executor, callbackStationServiceClaimV2Path, wrong, http.StatusForbidden)
		wrong = v2.claim()
		wrong.Attempt = v1.attempt
		post(t, executor, callbackStationServiceClaimV2Path, wrong, http.StatusForbidden)

		fingerprint := sha256.Sum256(pki.executor.Certificate[0])
		args := []any{fingerprint[:], v2.tenant, v2.attempt, v2.runtime, v2.request}
		var outcome string
		err = witnessDB.QueryRowContext(ctx, stationClaimV2TestSQL, args...).Scan(&outcome)
		var denied *pgconn.PgError
		if !errors.As(err, &denied) || denied.Code != "42501" {
			t.Fatalf("witness login did not return exact SQL EXECUTE denial: %v", err)
		}
		if err := owner.QueryRowContext(ctx, stationClaimV2TestSQL, args...).Scan(&outcome); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("outer SQL administrator bypassed the required runtime login: %v", err)
		}
		tx, err := executorDB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		const callerGUC = "untrusted-outer-tenant-state"
		if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, callerGUC); err != nil {
			t.Fatal(err)
		}
		if err := tx.QueryRowContext(ctx, stationClaimV2TestSQL,
			fingerprint[:], stationServiceFixtureUUID(t), v2.attempt, v2.runtime, v2.request).Scan(&outcome); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("caller tenant state escaped the exact parameter grant: %v", err)
		}
		if err := tx.QueryRowContext(ctx, stationClaimV2TestSQL, args...).Scan(&outcome); err != nil || outcome != "stored" {
			t.Fatalf("exact caller-local claim could not isolate a hostile outer tenant GUC: %v", err)
		}
		var restored string
		if err := tx.QueryRowContext(ctx, `SELECT current_setting('app.current_tenant',true)`).Scan(&restored); err != nil || restored != callerGUC {
			t.Fatal("private claim v2 overwrote the caller's outer tenant GUC")
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		assertStationServiceFixtureCapacity(t, ctx, owner, v2, false)

		status, raw, err = stationServiceFixturePost(ctx, executor, live, callbackStationServiceClaimV2Path, v2.claim(), true)
		if err == nil || status != 0 || len(raw) != 0 {
			t.Fatal("dropped actual TLS reply disclosed the first v2 executable authority")
		}
		select {
		case first := <-lost:
			exactStationClaimV2Fixture(t, ctx, owner, v2, first)
		case <-ctx.Done():
			t.Fatal("live private v2 handler did not reach its committed response")
		}
		replacement := pki.client(t, pki.executor)
		replayBoth(t, replacement, v2)

		raw = post(t, executor, callbackStationServiceClaimPath, v1.claim(), http.StatusOK)
		var old stationServiceFixtureReply
		if err := json.Unmarshal(raw, &old); err != nil || old.Outcome != "stored" || old.Deadline == nil || !old.Deadline.Equal(v1.deadline) {
			t.Fatal("existing v1 client did not first receive the unchanged original deadline")
		}
		replayBoth(t, replacement, v1)
		stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_voice.callback_station_service_grants SET enabled=false
			WHERE tenant_id=$1 AND attempt_id=$2 AND purpose='claim'`, v2.tenant, v2.attempt)
		post(t, replacement, callbackStationServiceClaimV2Path, v2.claim(), http.StatusForbidden)
		post(t, replacement, callbackStationServiceClaimPath, v2.claim(), http.StatusForbidden)
		for _, f := range []stationServiceAttemptFixture{v2, v1} {
			assertStationServiceFixtureCapacity(t, ctx, owner, f, true)
		}
	})

	t.Run("different API versions compete and logged out owner loses fresh authority", func(t *testing.T) {
		current, loggedOut, _ := seedStationServiceFixtureVersions(t, ctx, owner, 2, 2)
		grant(t, current)
		grant(t, loggedOut)
		identityDB := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "SET ROLE v2_identity")
			return err
		}))
		t.Cleanup(func() { _ = identityDB.Close() })
		if err := identity.New(identityDB).Logout(ctx, loggedOut.token); err != nil {
			t.Fatal("logout did not remove the original same-Agent session:", err)
		}
		post(t, executor, callbackStationServiceClaimV2Path, loggedOut.claim(), http.StatusForbidden)
		post(t, executor, callbackStationServiceClaimPath, loggedOut.claim(), http.StatusForbidden)
		assertStationServiceFixtureCapacity(t, ctx, owner, loggedOut, false)

		type reply struct {
			path string
			code int
			raw  []byte
			err  error
		}
		start := make(chan struct{})
		results := make(chan reply, 2)
		for _, path := range []string{callbackStationServiceClaimPath, callbackStationServiceClaimV2Path} {
			go func() {
				<-start
				code, raw, err := stationServiceFixturePost(ctx, executor, live, path, current.claim(), false)
				results <- reply{path, code, raw, err}
			}()
		}
		close(start)
		stored, replayed := 0, 0
		for range 2 {
			got := <-results
			passed := requireStationServiceFixtureReply(t, got.code, got.raw, got.err, http.StatusOK)
			switch passed.Outcome {
			case "stored":
				stored++
				if got.path == callbackStationServiceClaimV2Path {
					exactStationClaimV2Fixture(t, ctx, owner, current, got.raw)
				} else if passed.Deadline == nil || !passed.Deadline.Equal(current.deadline) {
					t.Fatal("concurrent v1 winner had an unexpected deadline")
				}
			case "replayed":
				replayed++
				requireStationClaimV2Replay(t, got.code, got.raw, got.err)
			}
		}
		if stored != 1 || replayed != 1 {
			t.Fatalf("concurrent cross-version claims: stored=%d replayed=%d", stored, replayed)
		}
		assertStationServiceFixtureCapacity(t, ctx, owner, current, true)
	})

	t.Run("readback mismatch commit failure and postcommit cutoff", func(t *testing.T) {
		f, _, _ := seedStationServiceFixtureVersions(t, ctx, owner, 2, 1)
		grant(t, f)
		const deferred = `CONSTRAINT TRIGGER station_claim_v2_qa_fault
			AFTER INSERT ON v2_voice.callback_station_claims DEFERRABLE INITIALLY DEFERRED FOR EACH ROW`
		clear := stationClaimV2FixtureFault(t, ctx, owner, deferred, `RAISE EXCEPTION 'disposable deferred commit failure'`)
		post(t, executor, callbackStationServiceClaimV2Path, f.claim(), http.StatusServiceUnavailable)
		assertStationServiceFixtureCapacity(t, ctx, owner, f, false)
		clear()
		clear = stationClaimV2FixtureFault(t, ctx, owner, `TRIGGER station_claim_v2_qa_fault
			BEFORE INSERT ON v2_voice.callback_station_claims FOR EACH ROW`, `NEW.issued_at := NEW.issued_at-interval '1 millisecond'`)
		fingerprint := sha256.Sum256(pki.executor.Certificate[0])
		var outcome string
		err := executorDB.QueryRowContext(ctx, stationClaimV2TestSQL, fingerprint[:], f.tenant, f.attempt, f.runtime, f.request).Scan(&outcome)
		var mismatch *pgconn.PgError
		if !errors.As(err, &mismatch) || mismatch.Code != "P1006" {
			t.Fatalf("the injected readback mismatch did not abort the nested SQL claim: %v", err)
		}
		post(t, executor, callbackStationServiceClaimV2Path, f.claim(), http.StatusServiceUnavailable)
		assertStationServiceFixtureCapacity(t, ctx, owner, f, false)
		clear()

		clear = stationClaimV2FixtureFault(t, ctx, owner, deferred,
			`PERFORM pg_sleep(greatest(0,extract(epoch FROM NEW.deadline-clock_timestamp()))+0.05)`)
		if err := owner.QueryRowContext(ctx, `UPDATE v2_voice.callback_reservations SET deadline=clock_timestamp()+interval '1200 milliseconds'
			WHERE tenant_id=$1 AND attempt_id=$2 RETURNING deadline`, f.tenant, f.attempt).Scan(&f.deadline); err != nil {
			t.Fatal("establish the exact short disposable cutoff:", err)
		}
		post(t, executor, callbackStationServiceClaimV2Path, f.claim(), http.StatusServiceUnavailable)
		if !stationServiceFixtureClock(t, ctx, owner).After(f.deadline) {
			t.Fatal("postcommit safe failure ran before the real original cutoff")
		}
		assertStationServiceFixtureCapacity(t, ctx, owner, f, true)
		clear()
		replayBoth(t, pki.client(t, pki.executor), f)
	})
	t.Log("claim v2 mTLS verified exact first authority, cross-version replay and rollback, and withheld bytes after committed cutoff")
}
