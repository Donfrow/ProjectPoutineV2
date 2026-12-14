//go:build callbackstationqa

package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/callbackreceipt"
)

const (
	callbackEndOwnerLogin  = "v2_callback_end_owner_qa"
	callbackEndWorkerLogin = "v2_callback_end_worker_qa"
	callbackEndOwnerEnv    = "V2_CALLBACK_DURABLE_END_OWNER_PASSWORD"
	callbackEndWorkerEnv   = "V2_CALLBACK_DURABLE_END_WORKER_PASSWORD"
	callbackEndRequestSQL  = `SELECT request_id,requested_at,stop_deadline,outcome FROM
		v2_voice.pilot_request_callback_end($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::bigint,$6::uuid,$7::bytea)`
	callbackEndClaimSQL = `SELECT request_id,binding_id,station_channel,recipient_channel,bridge_seq,stop_deadline,claimed_at,token_digest FROM
		v2_voice.pilot_claim_callback_end($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7::uuid)`
)

type callbackEndIntent struct {
	request, outcome  string
	created, deadline time.Time
}

type callbackEndCommand struct {
	request, binding, station, recipient string
	bridgeSequence                       int64
	deadline, claimed                    time.Time
	digest                               []byte
}

type callbackEndOwnerInput struct {
	tenant, agent, attempt, interaction, request string
	revision                                     int64
	session                                      [32]byte
}

type callbackEndWorkerInput struct {
	tenant, attempt, request string
	scope                    CallbackStationScope
}

type callbackEndFixture struct {
	callbackPickupFixture
	intent callbackEndOwnerInput
	claim  callbackEndWorkerInput
}

func TestCallbackDurableEndPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_DURABLE_END") != "1" {
		t.Skip("requires the disposable durable callback End pilot")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	settings := callbackEndDatabaseSettings(t, ctx)
	agent := openCallbackEndLogin(t, ctx, settings, callbackEndOwnerLogin, callbackEndOwnerEnv)
	worker := openCallbackEndLogin(t, ctx, settings, callbackEndWorkerLogin, callbackEndWorkerEnv)
	ingress := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	ca := newCallbackReceiptTestCA(t)
	server := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	witness := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	srv := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(ingress, callbackreceipt.ReceiverName))
	client := newCallbackReceiptTestClient(t, srv, witness, ca.roots())
	fingerprint := sha256.Sum256(witness.Leaf.Raw)
	makeFixture := func(t *testing.T, ttl time.Duration, active bool) callbackEndFixture {
		t.Helper()
		f := startCallbackJoinFixture(t, newCallbackStationFixture(t, ctx, owner, router, ttl))
		f.begin(t)
		f.authorize(t)
		scope := callbackreceipt.Scope{
			Tenant: f.tenant, Binding: f.binding, Observation: f.scope.Station.ObservationID,
			Runtime: f.scope.Station.RuntimeID, AdapterBoot: f.scope.Station.AdapterBoot, SwitchCore: f.scope.Station.SwitchCore,
			Attempt: f.reservation.AttemptID, Station: f.scope.StationLeg, Recipient: f.scope.RecipientLeg,
			TokenDigest: hex.EncodeToString(f.scope.TokenDigest[:]), Deadline: f.reservation.Deadline,
			ParkAt: f.park.At, ParkSequence: uint64(f.park.Sequence),
		}
		f.exec(t, `INSERT INTO v2_voice.callback_receipt_pilot_registry
			(role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after)
			SELECT oid,$1,$2,$3,true,$4,$5 FROM pg_catalog.pg_roles WHERE rolname=$6`,
			fingerprint[:], f.tenant, scope.Attempt, witness.Leaf.NotBefore, witness.Leaf.NotAfter, callbackReceiptRuntimeLogin)
		var request string
		f.scan(t, `SELECT gen_random_uuid()`, nil, &request)
		trial := callbackEndFixture{callbackPickupFixture: callbackPickupFixture{f,
			callbackReceiptFixtureFact(t, f, scope, "bridge", 20, scope.Station, scope.Recipient),
			callbackReceiptFixtureFact(t, f, scope, "station_terminal", 30, scope.Station, ""),
			callbackReceiptFixtureFact(t, f, scope, "recipient_terminal", 40, scope.Recipient, ""),
		}, intent: callbackEndOwnerInput{f.tenant, f.agent, scope.Attempt, f.callback, request, f.revision + 2, f.owner.fingerprint},
			claim: callbackEndWorkerInput{f.tenant, scope.Attempt, request, f.scope.Station}}
		assertCallbackReceiptSent(t, ctx, client, trial.bridge, "stored")
		if active {
			trial.recordBridge(t, trial.bridgeFact())
		}
		return trial
	}

	t.Run("exact owner and same-runtime recovery after the original deadlines", func(t *testing.T) {
		f := makeFixture(t, 2*time.Second, true)
		assertCallbackEndPermissions(t, f, agent, worker, router.db, ingress)
		f.denyIntent(t, agent, f.intent)
		f.grantEnd(t)
		f.denyCommand(t, worker, f.claim)
		f.denyChangedOwner(t, agent)
		f.assertEndIntents(t, 0, 0)
		waitCallbackEndDeadline(t, ctx, owner, f.reservation.Deadline)
		intent := f.requestEnd(t, agent, "stored")
		if !intent.created.After(f.reservation.Deadline) {
			t.Fatal("End reused the expired original setup deadline")
		}
		f.checkIntentReplay(t, agent, intent)
		changed := f.intent
		changed.request = f.sibling.request
		f.denyIntent(t, agent, changed)
		f.denyChangedWorker(t, worker)
		f.exec(t, `UPDATE v2_voice.callback_end_worker_pilot_registry SET enabled=false WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.denyCommand(t, worker, f.claim)
		f.grantEnd(t)
		f.exec(t, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second'
			WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, f.owner.fingerprint[:])
		f.denyIntent(t, agent, f.intent)
		restarted := openCallbackEndLogin(t, ctx, settings, callbackEndWorkerLogin, callbackEndWorkerEnv)
		command, err := fetchCallbackEndCommand(ctx, restarted, f.claim)
		f.checkCommand(t, command, err, intent)
		f.denyCommand(t, worker, f.claim)
		f.assertEndIntents(t, 1, 1)
		f.assertStopOnly(t, false)
	})

	t.Run("parallel exact request and claim after an explicit rollback", func(t *testing.T) {
		f := makeFixture(t, 0, true)
		f.grantEnd(t)
		first, second := runCallbackEndRace(func() (callbackEndIntent, error) { return requestCallbackEnd(ctx, agent, f.intent) })
		if first.err != nil || second.err != nil || first.value.outcome == second.value.outcome {
			t.Fatalf("parallel intent did not store and replay once: %+v, %+v", first, second)
		}
		intent, replay := first.value, second.value
		if intent.outcome != "stored" {
			intent, replay = replay, intent
		}
		f.checkIntent(t, intent, nil, "stored")
		f.checkIntent(t, replay, nil, "replayed")
		if !intent.created.Equal(replay.created) || !intent.deadline.Equal(replay.deadline) {
			t.Fatal("parallel exact intent changed the immutable receipt")
		}
		tx, err := worker.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		command, err := fetchCallbackEndCommand(ctx, tx, f.claim)
		f.checkCommand(t, command, err, intent)
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
		f.assertEndIntents(t, 1, 0)
		firstClaim, secondClaim := runCallbackEndRace(func() (callbackEndCommand, error) { return fetchCallbackEndCommand(ctx, worker, f.claim) })
		if firstClaim.err != nil {
			firstClaim, secondClaim = secondClaim, firstClaim
		}
		f.checkCommand(t, firstClaim.value, firstClaim.err, intent)
		if !errors.Is(secondClaim.err, sql.ErrNoRows) {
			t.Fatalf("parallel claim returned more than one command: %v", secondClaim.err)
		}
		f.assertEndIntents(t, 1, 1)
		f.assertStopOnly(t, true)
	})

	t.Run("discarding a committed claim never redispatches", func(t *testing.T) {
		f := makeFixture(t, 0, true)
		f.grantEnd(t)
		// Drop the returned request and command rows. Both statements commit.
		if _, err := agent.ExecContext(ctx, callbackEndRequestSQL, f.intent.args()...); err != nil {
			t.Fatal(err)
		}
		intent := f.requestEnd(t, agent, "replayed")
		if _, err := worker.ExecContext(ctx, callbackEndClaimSQL, f.claim.args()...); err != nil {
			t.Fatal(err)
		}
		f.assertEndIntents(t, 1, 1)
		f.denyCommand(t, openCallbackEndLogin(t, ctx, settings, callbackEndWorkerLogin, callbackEndWorkerEnv), f.claim)
		f.checkIntentReplay(t, agent, intent)
		f.assertStopOnly(t, true)
	})

	t.Run("inbox terminal before intent fences native dispatch", func(t *testing.T) {
		f := makeFixture(t, 0, true)
		f.grantEnd(t)
		assertCallbackReceiptSent(t, ctx, client, f.station, "stored")
		f.denyIntent(t, agent, f.intent)
		f.assertEndIntents(t, 0, 0)
		f.assertProjected(t, 2, true)
	})

	t.Run("joined terminal before intent fences native dispatch", func(t *testing.T) {
		f := makeFixture(t, 0, true)
		f.grantEnd(t)
		f.terminal(t, f.scope.StationLeg, settlementFact(f.station))
		f.denyIntent(t, agent, f.intent)
		f.assertEndIntents(t, 0, 0)
		f.assertWorkState(t, "callback_active")
	})

	t.Run("terminal before claim and exact replay through completion", func(t *testing.T) {
		f := makeFixture(t, 0, true)
		f.grantEnd(t)
		intent := f.requestEnd(t, agent, "stored")
		assertCallbackReceiptSent(t, ctx, client, f.recipient, "stored")
		f.denyCommand(t, worker, f.claim)
		f.assertEndIntents(t, 1, 0)
		f.assertProjected(t, 2, true)
		f.terminal(t, f.scope.RecipientLeg, settlementFact(f.recipient))
		f.terminal(t, f.scope.StationLeg, settlementFact(f.station))
		f.finalize(t, true, "bridged")
		f.checkIntentReplay(t, agent, intent)
		f.denyChangedOwner(t, agent)
		f.assertWorkState(t, "callback_wrap_up")
		const disposition = "durable-end-contact"
		if _, err := router.CreateDisposition(ctx, f.tenant, disposition, "Contact reached"); err != nil {
			t.Fatal(err)
		}
		wrap := f.status(t, f.owner.fingerprint)
		f.complete(t, wrap.Work.Revision, f.owner.request, disposition)
		f.checkIntentReplay(t, agent, intent)
		f.denyCommand(t, worker, f.claim)
		f.assertEndIntents(t, 1, 0)
		f.assertOutbox(t, 1, 1, 1)
	})

	t.Run("missing pickup and retired runtime keep capacity", func(t *testing.T) {
		f := makeFixture(t, 0, false)
		f.grantEnd(t)
		f.denyIntent(t, agent, f.intent)
		f.assertUnprojected(t)
		f.recordBridge(t, f.bridgeFact())
		intent := f.requestEnd(t, agent, "stored")
		f.exec(t, `UPDATE v2_voice.callback_station_runtimes SET retired_at=clock_timestamp() WHERE tenant_id=$1 AND runtime_id=$2`, f.tenant, f.scope.Station.RuntimeID)
		f.denyCommand(t, worker, f.claim)
		f.assertEndIntents(t, 1, 0)
		f.checkIntentReplay(t, agent, intent)
		f.assertStopOnly(t, true)
	})

	t.Run("retired observation fences a still-registered worker", func(t *testing.T) {
		f := makeFixture(t, 0, true)
		f.grantEnd(t)
		intent := f.requestEnd(t, agent, "stored")
		f.exec(t, `UPDATE v2_voice.observations SET retired_at=clock_timestamp() WHERE tenant_id=$1 AND binding=$2 AND id=$3`,
			f.tenant, f.binding, f.scope.Station.ObservationID)
		f.denyCommand(t, worker, f.claim)
		f.checkIntentReplay(t, agent, intent)
		f.assertEndIntents(t, 1, 0)
		f.assertStopOnly(t, true)
	})

	t.Run("expired command cannot be reissued or release capacity", func(t *testing.T) {
		f := makeFixture(t, 0, true)
		f.grantEnd(t)
		intent := f.requestEnd(t, agent, "stored")
		waitCallbackEndDeadline(t, ctx, owner, intent.deadline)
		f.denyCommand(t, worker, f.claim)
		f.checkIntentReplay(t, agent, intent)
		f.assertEndIntents(t, 1, 0)
		f.assertStopOnly(t, true)
	})
}

type callbackEndRaceResult[T any] struct {
	value T
	err   error
}

func runCallbackEndRace[T any](call func() (T, error)) (callbackEndRaceResult[T], callbackEndRaceResult[T]) {
	start := make(chan struct{})
	results := make(chan callbackEndRaceResult[T], 2)
	for range 2 {
		go func() {
			<-start
			value, err := call()
			results <- callbackEndRaceResult[T]{value, err}
		}()
	}
	close(start)
	return <-results, <-results
}

func callbackEndDatabaseSettings(t *testing.T, ctx context.Context) *pgx.ConnConfig {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil || config.User != "station_qa" {
		t.Fatal("invalid disposable callback End database configuration")
	}
	delete(config.RuntimeParams, "role")
	owner, worker := os.Getenv(callbackEndOwnerEnv), os.Getenv(callbackEndWorkerEnv)
	if owner == "" || worker == "" || owner == worker || owner == config.Password || worker == config.Password {
		t.Fatal("callback End requires independent owner, worker and administrator credentials")
	}
	for _, password := range []string{owner, worker} {
		assertCallbackSettlementAuthDenied(t, ctx, config, config.User, password)
		for login, variable := range map[string]string{
			callbackReceiptRuntimeLogin: "V2_CALLBACK_RECEIPT_INGRESS_PASSWORD", callbackPickupRuntimeLogin: "V2_CALLBACK_PICKUP_PROJECTION_PASSWORD",
			callbackSettlementLogin: "V2_CALLBACK_TERMINAL_SETTLEMENT_PASSWORD", "v2_callback_station_runtime_qa": "V2_CALLBACK_STATION_AUTHORITY_PASSWORD",
		} {
			if existing := os.Getenv(variable); existing != "" {
				if existing == password {
					t.Fatalf("an End credential matched the active pilot login %s", login)
				}
				assertCallbackSettlementAuthDenied(t, ctx, config, login, password)
			}
		}
	}
	assertCallbackSettlementAuthDenied(t, ctx, config, callbackEndOwnerLogin, worker)
	assertCallbackSettlementAuthDenied(t, ctx, config, callbackEndWorkerLogin, owner)
	assertCallbackSettlementAuthDenied(t, ctx, config, callbackEndOwnerLogin, config.Password)
	assertCallbackSettlementAuthDenied(t, ctx, config, callbackEndWorkerLogin, config.Password)
	return config
}

func openCallbackEndLogin(t *testing.T, ctx context.Context, config *pgx.ConnConfig, login, passwordVariable string) *sql.DB {
	t.Helper()
	settings := config.Copy()
	settings.User, settings.Password = login, os.Getenv(passwordVariable)
	db := stdlib.OpenDB(*settings)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	var authenticated, effective, database string
	if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&authenticated, &effective, &database); err != nil || authenticated != login || effective != login || database != settings.Database {
		t.Fatalf("could not authenticate as the exact disposable callback End login %s", login)
	}
	return db
}

func (input callbackEndOwnerInput) args() []any {
	return []any{input.tenant, input.agent, input.attempt, input.interaction, input.revision, input.request, input.session[:]}
}

func (input callbackEndWorkerInput) args() []any {
	return []any{input.tenant, input.attempt, input.request, input.scope.RuntimeID, input.scope.AdapterBoot, input.scope.SwitchCore, input.scope.ObservationID}
}

func requestCallbackEnd(ctx context.Context, db callbackPickupQueryer, input callbackEndOwnerInput) (callbackEndIntent, error) {
	var got callbackEndIntent
	err := db.QueryRowContext(ctx, callbackEndRequestSQL, input.args()...).Scan(&got.request, &got.created, &got.deadline, &got.outcome)
	return got, err
}

func fetchCallbackEndCommand(ctx context.Context, db callbackPickupQueryer, input callbackEndWorkerInput) (callbackEndCommand, error) {
	var got callbackEndCommand
	err := db.QueryRowContext(ctx, callbackEndClaimSQL, input.args()...).Scan(&got.request, &got.binding, &got.station, &got.recipient,
		&got.bridgeSequence, &got.deadline, &got.claimed, &got.digest)
	return got, err
}

func (f callbackEndFixture) grantEnd(t *testing.T) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_end_owner_pilot_registry (role_oid,tenant_id,agent_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,true,clock_timestamp()-interval '1 minute',clock_timestamp()+interval '1 minute'
		FROM pg_catalog.pg_roles WHERE rolname=$4 ON CONFLICT (role_oid,tenant_id,agent_id,attempt_id) DO UPDATE
		SET enabled=EXCLUDED.enabled,not_before=EXCLUDED.not_before,not_after=EXCLUDED.not_after`,
		f.tenant, f.agent, f.reservation.AttemptID, callbackEndOwnerLogin)
	f.exec(t, `INSERT INTO v2_voice.callback_end_worker_pilot_registry
		(role_oid,tenant_id,attempt_id,runtime_id,adapter_boot,switch_core,observation_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,$4,$5,$6,true,clock_timestamp()-interval '1 minute',clock_timestamp()+interval '1 minute'
		FROM pg_catalog.pg_roles WHERE rolname=$7 ON CONFLICT (role_oid,tenant_id,attempt_id,runtime_id,adapter_boot,switch_core,observation_id) DO UPDATE
		SET enabled=EXCLUDED.enabled,not_before=EXCLUDED.not_before,not_after=EXCLUDED.not_after`,
		f.tenant, f.reservation.AttemptID, f.claim.scope.RuntimeID, f.claim.scope.AdapterBoot, f.claim.scope.SwitchCore, f.claim.scope.ObservationID, callbackEndWorkerLogin)
}

func (f callbackEndFixture) requestEnd(t *testing.T, db callbackPickupQueryer, outcome string) callbackEndIntent {
	t.Helper()
	got, err := requestCallbackEnd(f.ctx, db, f.intent)
	f.checkIntent(t, got, err, outcome)
	return got
}

func (f callbackEndFixture) checkIntent(t *testing.T, got callbackEndIntent, err error, outcome string) {
	t.Helper()
	if err != nil || got.request != f.intent.request || got.outcome != outcome || got.created.IsZero() || got.deadline.Sub(got.created) != 15*time.Second {
		t.Fatalf("callback End did not return the exact %s intent: %+v, %v", outcome, got, err)
	}
}

func (f callbackEndFixture) checkIntentReplay(t *testing.T, db callbackPickupQueryer, prior callbackEndIntent) {
	t.Helper()
	got := f.requestEnd(t, db, "replayed")
	if !got.created.Equal(prior.created) || !got.deadline.Equal(prior.deadline) {
		t.Fatal("callback End replay changed the original timing")
	}
}

func (f callbackEndFixture) denyIntent(t *testing.T, db callbackPickupQueryer, input callbackEndOwnerInput) {
	t.Helper()
	if _, err := requestCallbackEnd(f.ctx, db, input); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("denied callback End request returned %v", err)
	}
}

func (f callbackEndFixture) denyChangedOwner(t *testing.T, db callbackPickupQueryer) {
	t.Helper()
	wrong := f.sibling.request
	foreign, wrongAgent, otherAttempt, otherWork, stale, sibling := f.intent, f.intent, f.intent, f.intent, f.intent, f.intent
	foreign.tenant, wrongAgent.agent, otherAttempt.attempt, otherWork.interaction = wrong, wrong, wrong, f.ordinary
	stale.revision--
	sibling.session = f.sibling.fingerprint
	for _, input := range []callbackEndOwnerInput{foreign, wrongAgent, otherAttempt, otherWork, stale, sibling} {
		f.denyIntent(t, db, input)
	}
}

func (f callbackEndFixture) checkCommand(t *testing.T, got callbackEndCommand, err error, intent callbackEndIntent) {
	t.Helper()
	if err != nil || got.request != intent.request || got.binding != f.binding || got.station != f.scope.StationLeg || got.recipient != f.scope.RecipientLeg ||
		got.bridgeSequence != int64(f.bridge.Sequence) || !got.deadline.Equal(intent.deadline) || got.claimed.Before(intent.created) ||
		!got.claimed.Before(intent.deadline) || !bytes.Equal(got.digest, f.scope.TokenDigest[:]) {
		t.Fatalf("callback End did not return the exact one-use native command: %v", err)
	}
}

func (f callbackEndFixture) denyCommand(t *testing.T, db callbackPickupQueryer, input callbackEndWorkerInput) {
	t.Helper()
	if _, err := fetchCallbackEndCommand(f.ctx, db, input); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("denied callback End claim returned %v", err)
	}
}

func (f callbackEndFixture) denyChangedWorker(t *testing.T, db callbackPickupQueryer) {
	t.Helper()
	wrong := f.sibling.request
	foreign, attempt, request, runtime, adapter, boot, observation := f.claim, f.claim, f.claim, f.claim, f.claim, f.claim, f.claim
	foreign.tenant, attempt.attempt, request.request = wrong, wrong, wrong
	runtime.scope.RuntimeID, adapter.scope.AdapterBoot, boot.scope.SwitchCore, observation.scope.ObservationID = wrong, wrong, wrong, wrong
	for _, input := range []callbackEndWorkerInput{foreign, attempt, request, runtime, adapter, boot, observation} {
		f.denyCommand(t, db, input)
	}
}

func (f callbackEndFixture) assertEndIntents(t *testing.T, expected, claimed int) {
	t.Helper()
	var all, used int
	f.scan(t, `SELECT count(*),count(claimed_at) FROM v2_voice.callback_end_pilot_intents WHERE tenant_id=$1 AND attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID}, &all, &used)
	if all != expected || used != claimed {
		t.Fatalf("callback End persisted %d receipts and %d claims; expected %d and %d", all, used, expected, claimed)
	}
}

func (f callbackEndFixture) assertStopOnly(t *testing.T, signedIn bool) {
	t.Helper()
	f.assertProjected(t, 1, signedIn)
	var original bool
	f.scan(t, `SELECT c.deadline=$3 AND c.stop_reason IS NULL AND r.deadline=$3
		FROM v2_voice.callback_station_claims c JOIN v2_voice.callback_reservations r USING(tenant_id,attempt_id)
		WHERE c.tenant_id=$1 AND c.attempt_id=$2`, []any{f.tenant, f.reservation.AttemptID, f.reservation.Deadline}, &original)
	if !original {
		t.Fatal("End changed original setup authorization")
	}
}

func waitCallbackEndDeadline(t *testing.T, ctx context.Context, owner *sql.DB, deadline time.Time) {
	t.Helper()
	if _, err := owner.ExecContext(ctx, `SELECT pg_sleep(GREATEST(0,EXTRACT(epoch FROM ($1::timestamptz-clock_timestamp())))+.005)`, deadline); err != nil {
		t.Fatal(err)
	}
}

func assertCallbackEndPermissions(t *testing.T, f callbackEndFixture, agent, worker, router, ingress *sql.DB) {
	t.Helper()
	for db, other := range map[*sql.DB]string{agent: callbackEndWorkerLogin, worker: callbackEndOwnerLogin} {
		for _, role := range []string{other, "station_qa", "v2_routing", "v2_callback_end_owner_executor", "v2_callback_end_worker_executor"} {
			_, err := db.ExecContext(f.ctx, `SET ROLE `+role)
			assertCallbackReceiptSQLDenied(t, "callback End role elevation", err)
		}
		for _, query := range []string{
			`SELECT * FROM v2_voice.callback_end_pilot_intents`,
			`UPDATE v2_voice.callback_end_pilot_intents SET claimed_at=clock_timestamp()`,
			`UPDATE v2_voice.callback_end_owner_pilot_registry SET enabled=true`,
			`UPDATE v2_voice.callback_end_worker_pilot_registry SET enabled=true`,
			`UPDATE v2_voice.callback_joined_attempts SET finalized_at=clock_timestamp()`,
			`UPDATE v2_voice.callback_station_claims SET settled_at=clock_timestamp()`,
			`UPDATE v2_voice.callback_reservations SET state='completed'`,
			`UPDATE v2_routing.interactions SET state='callback_wrap_up'`,
			`DELETE FROM v2_routing.outbox`,
		} {
			_, err := db.ExecContext(f.ctx, query)
			assertCallbackReceiptSQLDenied(t, "callback End direct table access", err)
		}
	}
	for _, db := range []*sql.DB{worker, router, ingress} {
		_, err := requestCallbackEnd(f.ctx, db, f.intent)
		assertCallbackReceiptSQLDenied(t, "foreign runtime End request", err)
	}
	for _, db := range []*sql.DB{agent, router, ingress} {
		_, err := fetchCallbackEndCommand(f.ctx, db, f.claim)
		assertCallbackReceiptSQLDenied(t, "foreign runtime End claim", err)
	}
	args := append(f.claim.args(), f.scope.StationLeg, f.scope.RecipientLeg)
	_, err := worker.ExecContext(f.ctx, `SELECT * FROM v2_voice.pilot_claim_callback_end(
		$1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7::uuid,$8::uuid,$9::uuid)`, args...)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42883" {
		t.Fatalf("callback End worker has a client-selected native pair: %v", err)
	}
}
