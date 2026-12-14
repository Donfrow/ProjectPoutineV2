//go:build callbackstationqa

package routing

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/callbackreceipt"
	"projectpoutinev2/internal/wirejson"
)

const callbackTimerReceiptLogin = "v2_callback_timer_receipt_runtime_qa"

type callbackTimerIngressFixture struct {
	callbackJoinFixture
	noAnswer, genericRecipient, station, bridge callbackreceipt.Receipt
}

type callbackTimerIngressClients struct {
	ordinary, timer *http.Client
	ordinaryLeaf    tls.Certificate
	timerLeaf       tls.Certificate
}

func TestCallbackTimerReceiptIngressPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_TIMER_RECEIPT_INGRESS") != "1" {
		t.Skip("requires the disposable typed callback timer receipt ingress")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	ordinaryRuntime := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	timerRuntime := openCallbackTimerReceiptRuntime(t, ctx)
	ca := newCallbackReceiptTestCA(t)
	server := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	ordinaryReceiver := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(ordinaryRuntime, callbackreceipt.ReceiverName))
	timerHandler := callbackreceipt.NewHandler(timerRuntime, callbackreceipt.ReceiverName)
	var withhold, withheld atomic.Bool
	timerReceiver := newCallbackReceiptTestServer(t, server, ca.roots(), http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !withhold.CompareAndSwap(true, false) {
			timerHandler.ServeHTTP(w, req)
			return
		}
		recorded := httptest.NewRecorder()
		timerHandler.ServeHTTP(recorded, req)
		if recorded.Code == http.StatusOK && recorded.Body.Len() > 0 {
			if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
				withheld.Store(true)
				_ = conn.Close()
				return
			}
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	clients := func(t *testing.T, f callbackTimerIngressFixture) callbackTimerIngressClients {
		t.Helper()
		ordinary := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
		timer := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
		f.grant(t, ordinary, callbackReceiptRuntimeLogin)
		f.grant(t, timer, callbackTimerReceiptLogin)
		return callbackTimerIngressClients{
			ordinary: newCallbackReceiptTestClient(t, ordinaryReceiver, ordinary, ca.roots()),
			timer:    newCallbackReceiptTestClient(t, timerReceiver, timer, ca.roots()), ordinaryLeaf: ordinary, timerLeaf: timer,
		}
	}
	fixture := func(t *testing.T, core string, authorize bool) callbackTimerIngressFixture {
		t.Helper()
		f := startCallbackJoinFixture(t, newCallbackStationFixtureOnCore(t, ctx, owner, router, 0, core))
		if core != "" {
			f.park.Sequence++
		}
		f.begin(t)
		if authorize {
			f.authorize(t)
		}
		scope := callbackreceipt.Scope{
			Tenant: f.tenant, Binding: f.binding, Observation: f.scope.Station.ObservationID,
			Runtime: f.scope.Station.RuntimeID, AdapterBoot: f.scope.Station.AdapterBoot, SwitchCore: f.scope.Station.SwitchCore,
			Attempt: f.reservation.AttemptID, Station: f.scope.StationLeg, Recipient: f.scope.RecipientLeg,
			TokenDigest: hex.EncodeToString(f.scope.TokenDigest[:]), Deadline: f.reservation.Deadline,
			ParkAt: f.park.At, ParkSequence: uint64(f.park.Sequence),
		}
		bridge := callbackReceiptFixtureFact(t, f, scope, "bridge", 20, scope.Station, scope.Recipient)
		noAnswer := callbackReceiptFixtureFact(t, f, scope, "recipient_no_answer", 40, scope.Recipient, "")
		noAnswer.TimerUTCMicros = f.fact(t, 41).At.UnixMicro()
		return callbackTimerIngressFixture{f, noAnswer,
			callbackReceiptFixtureFact(t, f, scope, "recipient_terminal", 50, scope.Recipient, ""),
			callbackReceiptFixtureFact(t, f, scope, "station_terminal", 60, scope.Station, ""), bridge,
		}
	}

	t.Run("typed capability and exact timer windows", func(t *testing.T) {
		f := fixture(t, "", false)
		pair := clients(t, f)
		body := callbackReceiptFixtureBody(t, f.noAnswer)
		fingerprint := sha256.Sum256(pair.timerLeaf.Leaf.Raw)
		assertCallbackReceiptSQLPermissions(t, ctx, timerRuntime, router, fingerprint, body)
		assertCallbackReceiptHTTPStatus(t, ctx, pair.ordinary, body, http.StatusForbidden, nil)
		ordinaryAsTimer := newCallbackReceiptTestClient(t, timerReceiver, pair.ordinaryLeaf, ca.roots())
		assertCallbackReceiptHTTPStatus(t, ctx, ordinaryAsTimer, body, http.StatusForbidden,
			http.Header{"X-Forwarded-Client-Cert": {hex.EncodeToString(fingerprint[:])}})
		wrong := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
		assertCallbackReceiptHTTPStatus(t, ctx, newCallbackReceiptTestClient(t, timerReceiver, wrong, ca.roots()), body, http.StatusForbidden, nil)
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, f.genericRecipient), http.StatusForbidden, nil)
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, f.bridge), http.StatusForbidden, nil)

		for _, value := range []int64{0, -1, f.noAnswer.Scope.ParkAt.UnixMicro() - 1, f.noAnswer.Scope.Deadline.UnixMicro()} {
			changed := f.noAnswer
			changed.TimerUTCMicros = value
			assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, changed), http.StatusBadRequest, nil)
		}
		future := f.noAnswer
		future.TimerUTCMicros = f.noAnswer.Scope.Deadline.Add(-time.Microsecond).UnixMicro()
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, future), http.StatusForbidden, nil)
		future = f.noAnswer
		future.At = f.noAnswer.Scope.Deadline.Add(time.Minute)
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, future), http.StatusForbidden, nil)
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, append(bytes.Clone(body), ' '), http.StatusBadRequest, nil)
		f.assertUnchanged(t, 0)

		assertCallbackReceiptSent(t, ctx, pair.timer, f.noAnswer, "stored")
		assertCallbackReceiptSent(t, ctx, pair.timer, f.noAnswer, "replayed")
		changed := f.noAnswer
		changed.TimerUTCMicros--
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, changed), http.StatusConflict, nil)
		changed = f.noAnswer
		changed.Sequence++
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, changed), http.StatusConflict, nil)
		changed = f.noAnswer
		changed.At = changed.At.Add(time.Microsecond)
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, changed), http.StatusConflict, nil)
		f.assertStored(t, f.noAnswer)
		f.assertUnchanged(t, 1)
		f.exec(t, `UPDATE v2_voice.callback_receipt_pilot_registry SET enabled=false
			WHERE leaf_fingerprint=$1 AND tenant_id=$2 AND attempt_id=$3`, fingerprint[:], f.tenant, f.reservation.AttemptID)
		var reused atomic.Bool
		traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused.Store(info.Reused) }})
		assertCallbackReceiptHTTPStatus(t, traced, pair.timer, body, http.StatusForbidden, nil)
		if !reused.Load() {
			t.Fatal("revocation did not exercise a previously authenticated typed TLS connection")
		}
		f.assertUnchanged(t, 1)
	})

	t.Run("deferred commit failure, lost positive reply and fresh receiver replay", func(t *testing.T) {
		f := fixture(t, "", false)
		pair := clients(t, f)
		body := callbackReceiptFixtureBody(t, f.noAnswer)
		removeFault := installCallbackReceiptCommitFailure(t, f.callbackJoinFixture)
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, body, http.StatusServiceUnavailable, nil)
		f.assertUnchanged(t, 0)
		removeFault()
		withhold.Store(true)
		if result, err := callbackreceipt.Send(ctx, pair.timer, f.noAnswer); err == nil || result != (callbackreceipt.Ack{}) || !withheld.Load() {
			t.Fatalf("lost typed receipt response returned a usable acknowledgment: %+v, %v", result, err)
		}
		f.assertUnchanged(t, 1)
		fresh := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(openCallbackTimerReceiptRuntime(t, ctx), callbackreceipt.ReceiverName))
		assertCallbackReceiptSent(t, ctx, newCallbackReceiptTestClient(t, fresh, pair.timerLeaf, ca.roots()), f.noAnswer, "replayed")
		assertCallbackReceiptSent(t, ctx, pair.ordinary, f.station, "stored")
		f.assertStored(t, f.noAnswer)
		f.assertUnchanged(t, 2)
	})

	t.Run("station-first and typed recipient complete the inbox pair only", func(t *testing.T) {
		f := fixture(t, "", false)
		pair := clients(t, f)
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, f.station), http.StatusForbidden, nil)
		assertCallbackReceiptSent(t, ctx, pair.ordinary, f.station, "stored")
		f.assertUnchanged(t, 1)
		assertCallbackReceiptSent(t, ctx, pair.timer, f.noAnswer, "stored")
		assertCallbackReceiptSent(t, ctx, pair.ordinary, f.station, "replayed")
		f.assertStored(t, f.noAnswer)
		f.assertUnchanged(t, 2)
	})

	t.Run("an already projected bridge denies typed no-answer without an inbox bridge", func(t *testing.T) {
		f := fixture(t, "", true)
		pair := clients(t, f)
		f.recordBridge(t, settlementFact(f.bridge))
		assertCallbackReceiptHTTPStatus(t, ctx, pair.timer, callbackReceiptFixtureBody(t, f.noAnswer), http.StatusForbidden, nil)
		projected := callbackPickupFixture{f.callbackJoinFixture, f.bridge, f.station, f.genericRecipient}
		projected.assertProjected(t, 0, true)
	})

	for _, scenario := range []struct {
		name               string
		bridge, timerFirst bool
	}{
		{"timer then distinct-sequence generic recipient", false, true},
		{"generic recipient then distinct-sequence timer", false, false},
		{"timer then distinct-sequence bridge", true, true},
		{"bridge then distinct-sequence timer", true, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := fixture(t, "", scenario.bridge)
			pair := clients(t, f)
			other := f.genericRecipient
			if scenario.bridge {
				other = f.bridge
			}
			first, second := f.noAnswer, other
			firstClient, secondClient := pair.timer, pair.ordinary
			if !scenario.timerFirst {
				first, second, firstClient, secondClient = second, first, secondClient, firstClient
			}
			assertCallbackReceiptSent(t, ctx, firstClient, first, "stored")
			assertCallbackReceiptHTTPStatus(t, ctx, secondClient, callbackReceiptFixtureBody(t, second), http.StatusConflict, nil)
			assertCallbackReceiptSent(t, ctx, firstClient, first, "replayed")
			f.assertStored(t, first)
			f.assertUnchanged(t, 1)
		})
	}

	for _, timerFirst := range []bool{true, false} {
		name := "repeatable-read timer writer cannot bypass a newer bridge"
		if timerFirst {
			name = "repeatable-read bridge writer cannot bypass a newer timer"
		}
		t.Run(name, func(t *testing.T) {
			f := fixture(t, "", true)
			pair := clients(t, f)
			winner, loser := f.bridge, f.noAnswer
			winnerClient, losingRuntime, losingLeaf := pair.ordinary, timerRuntime, pair.timerLeaf
			if timerFirst {
				winner, loser = f.noAnswer, f.bridge
				winnerClient, losingRuntime, losingLeaf = pair.timer, ordinaryRuntime, pair.ordinaryLeaf
			}
			fingerprint := sha256.Sum256(losingLeaf.Leaf.Raw)
			body := callbackReceiptFixtureBody(t, loser)
			stale, err := losingRuntime.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
			if err != nil {
				t.Fatal(err)
			}
			defer stale.Rollback()
			var snapshot string
			if err := stale.QueryRowContext(ctx, `SELECT pg_current_snapshot()::text`).Scan(&snapshot); err != nil || snapshot == "" {
				t.Fatalf("could not establish a real stale receipt snapshot: %v", err)
			}
			assertCallbackReceiptSent(t, ctx, winnerClient, winner, "stored")
			var count int
			if err := stale.QueryRowContext(ctx, `SELECT count(*) FROM v2_voice.pilot_store_callback_receipt($1::bytea,$2::bytea)`,
				fingerprint[:], body).Scan(&count); err != nil || count != 0 {
				t.Fatalf("stale execute-only writer did not receive a clean denial: returned %d rows, %v", count, err)
			}
			if err := stale.Rollback(); err != nil {
				t.Fatal(err)
			}
			current, err := losingRuntime.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
			if err != nil {
				t.Fatal(err)
			}
			defer current.Rollback()
			var boot, outcome string
			var sequence int64
			var digest []byte
			if err := current.QueryRowContext(ctx, `SELECT boot,sequence,digest,outcome FROM v2_voice.pilot_store_callback_receipt($1::bytea,$2::bytea)`,
				fingerprint[:], body).Scan(&boot, &sequence, &digest, &outcome); err != nil || outcome != "conflict" ||
				boot != loser.Scope.SwitchCore || sequence != int64(loser.Sequence) || digest != nil {
				t.Fatalf("read-committed writer did not see the exact conflicting key: %q, %v", outcome, err)
			}
			if err := current.Commit(); err != nil {
				t.Fatal(err)
			}
			f.assertStored(t, winner)
			f.assertUnchanged(t, 1)
		})
	}

	t.Run("parallel typed-vs-generic wire race", func(t *testing.T) {
		f := fixture(t, "", false)
		pair := clients(t, f)
		generic, typed := f.genericRecipient, f.noAnswer
		winner := raceCallbackTimerIngress(t, ctx,
			[2]*http.Client{pair.ordinary, pair.timer}, [2]callbackreceipt.Receipt{generic, typed})
		f.assertStored(t, winner)
		f.assertUnchanged(t, 1)
	})

	t.Run("same native switch boot and sequence across separate tenant scopes", func(t *testing.T) {
		first := fixture(t, "", false)
		firstPair := clients(t, first)
		assertConcurrentExactCallbackReceipt(t, ctx, firstPair.timer, first.noAnswer)
		first.exec(t, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
			WHERE tenant_id=$1 AND generation=$2`, first.tenant, first.binding)
		second := fixture(t, first.scope.Station.SwitchCore, false)
		secondPair := clients(t, second)
		if first.tenant == second.tenant || first.noAnswer.Sequence != second.noAnswer.Sequence {
			t.Fatal("native global identity control did not reuse the sequence in a distinct tenant")
		}
		assertCallbackReceiptHTTPStatus(t, ctx, firstPair.timer, callbackReceiptFixtureBody(t, second.noAnswer), http.StatusForbidden, nil)
		assertCallbackReceiptHTTPStatus(t, ctx, secondPair.timer, callbackReceiptFixtureBody(t, second.noAnswer), http.StatusConflict, nil)
		second.noAnswer.Sequence++
		assertCallbackReceiptSent(t, ctx, secondPair.timer, second.noAnswer, "stored")
		assertCallbackReceiptSent(t, ctx, firstPair.timer, first.noAnswer, "replayed")
		first.assertUnchanged(t, 1)
		second.assertUnchanged(t, 1)
	})
}

func openCallbackTimerReceiptRuntime(t *testing.T, ctx context.Context) *sql.DB {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	password := os.Getenv("V2_CALLBACK_TIMER_RECEIPT_INGRESS_PASSWORD")
	if err != nil || config.User != "station_qa" || password == "" || password == config.Password ||
		password == os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD") || password == os.Getenv("V2_CALLBACK_STATION_AUTHORITY_PASSWORD") {
		t.Fatal("typed timer ingress requires a distinct scratch runtime credential")
	}
	delete(config.RuntimeParams, "role")
	assertCallbackSettlementAuthDenied(t, ctx, config, config.User, password)
	assertCallbackSettlementAuthDenied(t, ctx, config, callbackReceiptRuntimeLogin, password)
	assertCallbackSettlementAuthDenied(t, ctx, config, callbackTimerReceiptLogin, os.Getenv("V2_CALLBACK_RECEIPT_INGRESS_PASSWORD"))
	config.User, config.Password = callbackTimerReceiptLogin, password
	if config.RuntimeParams == nil {
		config.RuntimeParams = make(map[string]string)
	}
	config.RuntimeParams["synchronous_commit"] = "off"
	db := stdlib.OpenDB(*config)
	db.SetMaxOpenConns(2)
	t.Cleanup(func() { _ = db.Close() })
	var user, effective, database string
	if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&user, &effective, &database); err != nil ||
		user != callbackTimerReceiptLogin || effective != user || database != config.Database {
		t.Fatal("typed timer ingress did not authenticate as the exact scratch runtime")
	}
	return db
}

func (f callbackTimerIngressFixture) grant(t *testing.T, certificate tls.Certificate, login string) {
	t.Helper()
	fingerprint := sha256.Sum256(certificate.Leaf.Raw)
	f.exec(t, `INSERT INTO v2_voice.callback_receipt_pilot_registry
		(role_oid,leaf_fingerprint,tenant_id,attempt_id,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,true,$4,$5 FROM pg_catalog.pg_roles WHERE rolname=$6`, fingerprint[:], f.tenant,
		f.reservation.AttemptID, certificate.Leaf.NotBefore, certificate.Leaf.NotAfter, login)
}

func (f callbackTimerIngressFixture) assertStored(t *testing.T, receipt callbackreceipt.Receipt) {
	t.Helper()
	body := callbackReceiptFixtureBody(t, receipt)
	digest := sha256.Sum256(body)
	var exact bool
	f.scan(t, `SELECT switch_core=$3 AND sequence=$4 AND kind=$5 AND digest=$6 AND canonical_body=$7
		FROM v2_voice.callback_receipt_pilot_inbox WHERE tenant_id=$1 AND attempt_id=$2 AND kind=$5`,
		[]any{f.tenant, f.reservation.AttemptID, receipt.Scope.SwitchCore, receipt.Sequence, receipt.Kind, digest[:], body}, &exact)
	if !exact {
		t.Fatal("durable inbox did not preserve the exact authenticated receipt bytes")
	}
}

func (f callbackTimerIngressFixture) assertUnchanged(t *testing.T, count int) {
	t.Helper()
	assertCallbackReceiptInboxCount(t, f.callbackJoinFixture, count)
	f.assertCapacityHeld(t)
	f.assertOutbox(t, 0, 0, 0)
	var held bool
	f.scan(t, `SELECT j.bridge_seq IS NULL AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL
		AND j.finalized_at IS NULL AND c.settled_at IS NULL AND r.state='reserved'
		FROM v2_voice.callback_joined_attempts j JOIN v2_voice.callback_station_claims c USING (tenant_id,attempt_id)
		JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id) WHERE j.tenant_id=$1 AND j.attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID}, &held)
	if !held {
		t.Fatal("typed intake projected lifecycle or changed reserved callback capacity")
	}
}

func raceCallbackTimerIngress(t *testing.T, ctx context.Context, clients [2]*http.Client, receipts [2]callbackreceipt.Receipt) callbackreceipt.Receipt {
	t.Helper()
	type outcome struct {
		index, code int
		body        []byte
		err         error
	}
	var bodies [2][]byte
	for index, receipt := range receipts {
		bodies[index] = callbackReceiptFixtureBody(t, receipt)
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	for index, client := range clients {
		go func() {
			<-start
			code, body, err := requestCallbackReceipt(ctx, client, bodies[index], nil)
			results <- outcome{index, code, body, err}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.code != http.StatusOK {
		first, second = second, first
	}
	var ack callbackreceipt.Ack
	if first.err != nil || first.code != http.StatusOK || !wirejson.Decode(first.body, &ack) || ack.Outcome != "stored" ||
		!ack.Matches(receipts[first.index]) || second.err != nil || second.code != http.StatusConflict || len(second.body) != 0 {
		t.Fatalf("concurrent typed/generic recipient intake did not leave one exact winner: %d/%d, %v/%v", first.code, second.code, first.err, second.err)
	}
	return receipts[first.index]
}
