//go:build callbackstationqa

package routing

import (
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
	"projectpoutinev2/internal/identity"
)

const (
	wrapRecoveryLogin = "v2_callback_recover_runtime_qa"
	wrapIdentityLogin = "v2_callback_recover_identity_qa"
	wrapRecoveryQuery = `SELECT revision,completed_at,outcome FROM v2_voice.pilot_recover_callback_wrap_up(
		$1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::bigint,$6::bytea,$7::uuid,$8::text)`
	wrapRecoveryPassword = "disposable-identity-wrap-recovery"
	wrapRecoveryAllowed  = "callback-recovered"
	wrapRecoveryExcluded = "callback-other-group"
)

type wrapRecoverySession struct {
	token, request string
	hash           [32]byte
}

type wrapRecoveryRequest struct {
	tenant, agent, attempt, interaction, request string
	revision                                     int64
	successor                                    [32]byte
	disposition                                  string
}

type wrapRecoveryResult struct {
	revision    int64
	completedAt time.Time
	outcome     string
}

type wrapRecoveryFixture struct {
	callbackSettlementFixture
	identity    *identity.Store
	slug, email string
	original    wrapRecoverySession
}

func TestCallbackWrapRecoveryPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_WRAP_RECOVERY_DATABASE_URL") == "" {
		t.Skip("requires the disposable callback Wrap-up recovery pilot")
	}
	ctx, owner, router := openCallbackStationPostgres(t)
	runtime, idDB := openWrapRecoveryLogins(t, ctx)
	identities := identity.New(idDB)
	pickup := openCallbackPickupRuntime(t, ctx)
	settlement := openCallbackSettlementRuntime(t, ctx, false)
	ingress := openCallbackReceiptRuntime(t, ctx, callbackReceiptRuntimeConfig(t, ctx))
	ca := newCallbackReceiptTestCA(t)
	server := ca.leaf(t, callbackreceipt.ReceiverName, x509.ExtKeyUsageServerAuth)
	witness := ca.leaf(t, callbackreceipt.WitnessName, x509.ExtKeyUsageClientAuth)
	srv := newCallbackReceiptTestServer(t, server, ca.roots(), callbackreceipt.NewHandler(ingress, callbackreceipt.ReceiverName))
	client := newCallbackReceiptTestClient(t, srv, witness, ca.roots())
	fingerprint := sha256.Sum256(witness.Leaf.Raw)
	newFixture := func(t *testing.T, authenticatedPair bool) wrapRecoveryFixture {
		t.Helper()
		station, slug, email, original := newWrapRecoveryStation(t, ctx, owner, router, identities)
		f := startCallbackJoinFixture(t, station)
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
		trial := callbackSettlementFixture{callbackPickupFixture{f,
			callbackReceiptFixtureFact(t, f, scope, "bridge", 20, scope.Station, scope.Recipient),
			callbackReceiptFixtureFact(t, f, scope, "station_terminal", 30, scope.Station, ""),
			callbackReceiptFixtureFact(t, f, scope, "recipient_terminal", 40, scope.Recipient, ""),
		}}
		trial.grantPickup(t, true)
		assertCallbackReceiptSent(t, ctx, client, trial.bridge, "stored")
		trial.assertPickup(t, pickup, "stored")
		assertCallbackReceiptSent(t, ctx, client, trial.station, "stored")
		if authenticatedPair {
			assertCallbackReceiptSent(t, ctx, client, trial.recipient, "stored")
			trial.grantSettlement(t)
			trial.assertSettlement(t, settlement, "stored")
		} else {
			// Establish an otherwise valid standard Wrap-up, leaving the
			// authenticated inbox proof incomplete for this separate pilot.
			trial.terminal(t, f.scope.StationLeg, settlementFact(trial.station))
			trial.terminal(t, f.scope.RecipientLeg, settlementFact(trial.recipient))
			trial.finalize(t, true, "bridged")
		}
		wrap := f.status(t, original.hash)
		if wrap.Work.State != "callback_wrap_up" || wrap.Work.Revision != f.revision+3 {
			t.Fatal("real original owner did not receive exact callback Wrap-up")
		}
		return wrapRecoveryFixture{trial, identities, slug, email, original}
	}

	t.Run("live old owner and wrong actor denied before exact grouped successor completion", func(t *testing.T) {
		f := newFixture(t, true)
		f.configureGroup(t, router)
		successor := f.freshSuccessor(t)
		input := f.input(successor)
		assertWrapRecoverySQLPermissions(t, f, input, runtime, idDB, router.db, ingress, pickup, settlement)
		f.deny(t, runtime, input)
		f.grant(t, successor)
		f.deny(t, runtime, input)
		f.assertHeld(t)
		f.logout(t, f.original)
		f.exec(t, `UPDATE v2_voice.callback_wrap_recovery_pilot_registry SET enabled=false WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, f.reservation.AttemptID)
		f.deny(t, runtime, input)
		f.grant(t, successor)
		f.denyStatus(t, successor.hash)
		f.denyCompletion(t, successor.hash, input.revision, input.request, input.disposition)
		other := f.freshSuccessor(t)
		f.deny(t, runtime, f.input(other))
		outside, err := identities.CreateAgent(ctx, f.tenant, identity.AccountInput{Email: "other-wrap@example.invalid", DisplayName: "Other Agent", Password: wrapRecoveryPassword})
		if err != nil {
			t.Fatal(err)
		}
		outsider := loginWrapRecoveryAgent(t, f.callbackOfferFixture, identities, f.slug, outside.Email, outside.ID)
		f.deny(t, runtime, f.input(outsider))
		changed := f.input(successor)
		changed.agent = outside.ID
		f.deny(t, runtime, changed)
		changed = input
		changed.disposition = wrapRecoveryExcluded
		f.deny(t, runtime, changed)
		f.denyChanged(t, runtime, input)
		first := f.apply(t, runtime, input, "stored")
		f.checkReplay(t, runtime, input, first)
		changed = input
		changed.request = other.request
		f.deny(t, runtime, changed)
		changed = input
		changed.disposition = ""
		f.deny(t, runtime, changed)
		f.assertRecovered(t, input, first, true)
	})

	t.Run("expired old row and deferred completion rollback", func(t *testing.T) {
		f := newFixture(t, true)
		f.configureGroup(t, router)
		successor := f.freshSuccessor(t)
		input := f.input(successor)
		f.exec(t, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second' WHERE tenant_id=$1 AND token_hash=$2`,
			f.tenant, f.original.hash[:])
		if _, err := identities.Session(ctx, f.original.token); !errors.Is(err, identity.ErrSession) {
			t.Fatal("the genuine original session did not expire")
		}
		f.grant(t, successor)
		removeFault := installWrapRecoveryCommitFault(t, f)
		tx, err := runtime.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		f.apply(t, tx, input, "stored")
		var pgErr *pgconn.PgError
		if err := tx.Commit(); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
			t.Fatalf("deferred recovery fault did not reject commit: %v", err)
		}
		f.assertHeld(t)
		removeFault()
		if _, err := runtime.ExecContext(ctx, wrapRecoveryQuery, input.args()...); err != nil {
			t.Fatal(err)
		}
		// The first positive result was deliberately discarded. Replay through
		// the real login must recover the original durable completion.
		replay := f.apply(t, runtime, input, "replayed")
		f.assertRecovered(t, input, replay, true)
	})

	t.Run("ordinary Wrap-up without exact authenticated pair retains capacity", func(t *testing.T) {
		f := newFixture(t, false)
		f.configureGroup(t, router)
		f.logout(t, f.original)
		successor := f.freshSuccessor(t)
		f.grant(t, successor)
		f.deny(t, runtime, f.input(successor))
		assertCallbackReceiptInboxCount(t, f.callbackJoinFixture, 2)
		f.assertHeld(t)
	})

	t.Run("two concurrent real successors cannot write a second audit or completion", func(t *testing.T) {
		f := newFixture(t, true)
		f.configureGroup(t, router)
		f.logout(t, f.original)
		first, second := f.freshSuccessor(t), f.freshSuccessor(t)
		f.grant(t, first)
		f.grant(t, second)
		type result struct {
			input wrapRecoveryRequest
			value wrapRecoveryResult
			err   error
		}
		start := make(chan struct{})
		results := make(chan result, 2)
		for _, input := range []wrapRecoveryRequest{f.input(first), f.input(second)} {
			go func() {
				<-start
				value, err := recoverCallbackWrap(ctx, runtime, input)
				results <- result{input, value, err}
			}()
		}
		close(start)
		winner, loser := <-results, <-results
		if winner.err != nil {
			winner, loser = loser, winner
		}
		f.checkResult(t, winner.value, winner.err, "stored")
		if !errors.Is(loser.err, sql.ErrNoRows) {
			t.Fatalf("a competing successor obtained a second durable completion: %v", loser.err)
		}
		f.checkReplay(t, runtime, winner.input, winner.value)
		loser.input.request = winner.input.request
		f.deny(t, runtime, loser.input)
		f.assertRecovered(t, winner.input, winner.value, true)
	})

	t.Run("real successor Logout and completion serialize on the identity row", func(t *testing.T) {
		f := newFixture(t, true)
		f.configureGroup(t, router)
		f.logout(t, f.original)
		loggedOut := f.freshSuccessor(t)
		f.grant(t, loggedOut)
		f.logout(t, loggedOut)
		f.deny(t, runtime, f.input(loggedOut))
		expired := f.freshSuccessor(t)
		f.grant(t, expired)
		f.exec(t, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second' WHERE tenant_id=$1 AND token_hash=$2`,
			f.tenant, expired.hash[:])
		f.deny(t, runtime, f.input(expired))
		f.assertHeld(t)
		successor := f.freshSuccessor(t)
		f.grant(t, successor)
		input := f.input(successor)
		var idPID, recoveryPID int
		if err := idDB.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&idPID); err != nil {
			t.Fatal(err)
		}
		tx, err := runtime.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err := tx.QueryRowContext(ctx, `SELECT pg_backend_pid()`).Scan(&recoveryPID); err != nil {
			t.Fatal(err)
		}
		saved := f.apply(t, tx, input, "stored")
		logoutCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		logout := make(chan error, 1)
		go func() { logout <- identities.Logout(logoutCtx, successor.token) }()
		assertWrapLogoutBlocked(t, logoutCtx, owner, idPID, recoveryPID, logout)
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		if err := <-logout; err != nil {
			t.Fatal(err)
		}
		f.deny(t, runtime, input)
		f.assertRecovered(t, input, saved, true)
	})
}

func newWrapRecoveryStation(t *testing.T, ctx context.Context, owner *sql.DB, router *Store, identities *identity.Store) (callbackStationFixture, string, string, wrapRecoverySession) {
	t.Helper()
	f := newCallbackOfferFixture(t, ctx, owner, true, true, false)
	enableCallbackReservations(t, f)
	f.addOrdinary(t)
	slug := "wrap-" + f.tenant[:23]
	f.exec(t, `UPDATE v2_identity.tenants SET slug=$2 WHERE id=$1`, f.tenant, slug)
	user, err := identities.CreateAgent(ctx, f.tenant, identity.AccountInput{Email: "wrap-owner@example.invalid", DisplayName: "Original Agent", Password: wrapRecoveryPassword})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `UPDATE v2_routing.queue_members SET agent_id=$4 WHERE tenant_id=$1 AND queue_id=$2 AND agent_id=$3`, f.tenant, f.queue, f.agent, user.ID)
	f.exec(t, `INSERT INTO v2_routing.agent_state (tenant_id,agent_id,available) VALUES ($1,$2,true)`, f.tenant, user.ID)
	f.agent = user.ID
	original := loginWrapRecoveryAgent(t, f, identities, slug, user.Email, user.ID)
	var scope CallbackStationScope
	f.scan(t, `SELECT gen_random_uuid(),gen_random_uuid(),core_uuid,observation FROM v2_voice.calls WHERE tenant_id=$1 AND id=$2`,
		[]any{f.tenant, f.call}, &scope.RuntimeID, &scope.AdapterBoot, &scope.SwitchCore, &scope.ObservationID)
	f.exec(t, `INSERT INTO v2_voice.callback_station_runtimes (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, f.tenant, scope.RuntimeID, f.binding, f.queue, scope.AdapterBoot, scope.SwitchCore, scope.ObservationID)
	offer := f.requireOffer(t, f.next(t, router))
	reservation, err := router.ReserveCallback(ctx, f.tenant, f.agent, f.callback, original.request, offer.Revision, original.hash)
	if err != nil || reservation.AttemptID == "" || reservation.State != "reserved" || !reservation.Deadline.Equal(*offer.OfferExpiresAt) {
		t.Fatalf("could not reserve with the genuine original Agent login: %+v, %v", reservation, err)
	}
	return callbackStationFixture{callbackOfferFixture: f, store: router, owner: callbackReservationSession{original.request, original.hash},
		reservation: reservation, revision: offer.Revision, scope: scope,
		digest: sha256.Sum256([]byte("disposable recovery station token: " + reservation.AttemptID))}, slug, user.Email, original
}

func loginWrapRecoveryAgent(t *testing.T, f callbackOfferFixture, identities *identity.Store, slug, email, actor string) wrapRecoverySession {
	t.Helper()
	session, token, err := identities.Login(f.ctx, slug, email, wrapRecoveryPassword)
	if err != nil || token == "" || session.UserID != actor || session.TenantID != f.tenant || session.Role != "agent" {
		t.Fatalf("real recovery fixture Agent login was refused: %v", err)
	}
	result := wrapRecoverySession{token: token, hash: sha256.Sum256([]byte(token))}
	f.scan(t, `SELECT gen_random_uuid()`, nil, &result.request)
	return result
}

func (f wrapRecoveryFixture) freshSuccessor(t *testing.T) wrapRecoverySession {
	t.Helper()
	got := loginWrapRecoveryAgent(t, f.callbackOfferFixture, f.identity, f.slug, f.email, f.agent)
	if got.hash == f.original.hash {
		t.Fatal("replacement login reused the original credential")
	}
	return got
}

func (f wrapRecoveryFixture) logout(t *testing.T, session wrapRecoverySession) {
	t.Helper()
	if err := f.identity.Logout(f.ctx, session.token); err != nil {
		t.Fatal(err)
	}
	if _, err := f.identity.Session(f.ctx, session.token); !errors.Is(err, identity.ErrSession) {
		t.Fatal("actual identity Logout left the original token authorized")
	}
}

func (f wrapRecoveryFixture) configureGroup(t *testing.T, router *Store) {
	t.Helper()
	for id, label := range map[string]string{wrapRecoveryAllowed: "Recovered callback", wrapRecoveryExcluded: "Other workflow"} {
		if _, err := router.CreateDisposition(f.ctx, f.tenant, id, label); err != nil {
			t.Fatal(err)
		}
	}
	group, err := router.CreateDispositionGroup(f.ctx, f.tenant, "Recovery options", []string{wrapRecoveryAllowed})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := router.SetQueueDispositionGroups(f.ctx, f.tenant, f.queue, []string{}, []string{group.ID}); err != nil {
		t.Fatal(err)
	}
	old := f.status(t, f.original.hash)
	if len(old.Dispositions) != 1 || old.Dispositions[0].ID != wrapRecoveryAllowed {
		t.Fatal("standard callback Wrap-up did not apply the exact queue disposition group")
	}
}

func openWrapRecoveryLogins(t *testing.T, ctx context.Context) (*sql.DB, *sql.DB) {
	t.Helper()
	admin, adminErr := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	runtime, runtimeErr := pgx.ParseConfig(os.Getenv("V2_CALLBACK_WRAP_RECOVERY_DATABASE_URL"))
	identities, identityErr := pgx.ParseConfig(os.Getenv("V2_CALLBACK_WRAP_RECOVERY_IDENTITY_DATABASE_URL"))
	if adminErr != nil || runtimeErr != nil || identityErr != nil || admin.User != "station_qa" || runtime.User != wrapRecoveryLogin ||
		identities.User != wrapIdentityLogin || runtime.Password == "" || identities.Password == "" ||
		runtime.Password == identities.Password || runtime.Password == admin.Password || identities.Password == admin.Password {
		t.Fatal("recovered Wrap-up requires separate disposable administrator, identity and runtime logins")
	}
	for _, config := range []*pgx.ConnConfig{runtime, identities} {
		if config.Database != admin.Database || config.Host != admin.Host || config.Port != admin.Port {
			t.Fatal("recovered Wrap-up credentials are outside the disposable test database")
		}
		delete(config.RuntimeParams, "role")
		assertCallbackSettlementAuthDenied(t, ctx, admin, admin.User, config.Password)
	}
	assertCallbackSettlementAuthDenied(t, ctx, admin, runtime.User, identities.Password)
	assertCallbackSettlementAuthDenied(t, ctx, admin, identities.User, runtime.Password)
	open := func(config *pgx.ConnConfig, maximum int) *sql.DB {
		db := stdlib.OpenDB(*config)
		db.SetMaxOpenConns(maximum)
		t.Cleanup(func() { _ = db.Close() })
		var login, effective, database string
		if err := db.QueryRowContext(ctx, `SELECT session_user,current_user,current_database()`).Scan(&login, &effective, &database); err != nil || login != config.User || effective != login || database != admin.Database {
			t.Fatalf("could not authenticate as exact disposable role %s", config.User)
		}
		return db
	}
	return open(runtime, 2), open(identities, 1)
}

func (f wrapRecoveryFixture) input(successor wrapRecoverySession) wrapRecoveryRequest {
	return wrapRecoveryRequest{f.tenant, f.agent, f.reservation.AttemptID, f.callback, successor.request, f.revision + 3, successor.hash, wrapRecoveryAllowed}
}

func (input wrapRecoveryRequest) args() []any {
	var disposition any
	if input.disposition != "" {
		disposition = input.disposition
	}
	return []any{input.tenant, input.agent, input.attempt, input.interaction, input.revision, input.successor[:], input.request, disposition}
}

func recoverCallbackWrap(ctx context.Context, db callbackPickupQueryer, input wrapRecoveryRequest) (wrapRecoveryResult, error) {
	var result wrapRecoveryResult
	err := db.QueryRowContext(ctx, wrapRecoveryQuery, input.args()...).Scan(&result.revision, &result.completedAt, &result.outcome)
	return result, err
}

func (f wrapRecoveryFixture) grant(t *testing.T, successor wrapRecoverySession) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_voice.callback_wrap_recovery_pilot_registry
		(role_oid,tenant_id,attempt_id,agent_id,successor_hash,enabled,not_before,not_after)
		SELECT oid,$1,$2,$3,$4,true,clock_timestamp()-interval '1 second',clock_timestamp()+interval '1 minute'
		FROM pg_catalog.pg_roles WHERE rolname=$5 ON CONFLICT (role_oid,tenant_id,attempt_id,agent_id,successor_hash) DO UPDATE
		SET enabled=EXCLUDED.enabled,not_before=EXCLUDED.not_before,not_after=EXCLUDED.not_after`,
		f.tenant, f.reservation.AttemptID, f.agent, successor.hash[:], wrapRecoveryLogin)
}

func (f wrapRecoveryFixture) deny(t *testing.T, db callbackPickupQueryer, input wrapRecoveryRequest) {
	t.Helper()
	if _, err := recoverCallbackWrap(f.ctx, db, input); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("denied recovered Wrap-up unexpectedly returned %v", err)
	}
}

func (f wrapRecoveryFixture) denyChanged(t *testing.T, db callbackPickupQueryer, input wrapRecoveryRequest) {
	t.Helper()
	foreign, attempt, work, stale, old := input, input, input, input, input
	foreign.tenant, attempt.attempt, work.interaction = f.request, f.request, f.ordinary
	stale.revision--
	old.successor = f.original.hash
	for _, other := range []wrapRecoveryRequest{foreign, attempt, work, stale, old} {
		f.deny(t, db, other)
	}
}

func (f wrapRecoveryFixture) checkResult(t *testing.T, got wrapRecoveryResult, err error, outcome string) {
	t.Helper()
	if err != nil || got.outcome != outcome || got.revision != f.revision+4 || got.completedAt.IsZero() {
		t.Fatalf("recovery did not return the exact committed %s result: %+v, %v", outcome, got, err)
	}
}

func (f wrapRecoveryFixture) apply(t *testing.T, db callbackPickupQueryer, input wrapRecoveryRequest, outcome string) wrapRecoveryResult {
	t.Helper()
	got, err := recoverCallbackWrap(f.ctx, db, input)
	f.checkResult(t, got, err, outcome)
	return got
}

func (f wrapRecoveryFixture) checkReplay(t *testing.T, db callbackPickupQueryer, input wrapRecoveryRequest, first wrapRecoveryResult) {
	t.Helper()
	if got := f.apply(t, db, input, "replayed"); got.revision != first.revision || !got.completedAt.Equal(first.completedAt) {
		t.Fatal("exact recovery replay changed the original completion receipt")
	}
}

func (f wrapRecoveryFixture) assertHeld(t *testing.T) {
	t.Helper()
	f.assertWorkState(t, "callback_wrap_up")
	f.assertOutbox(t, 1, 1, 0)
	var held bool
	f.scan(t, `SELECT r.session_hash=$3 AND r.state='connected'
		AND NOT EXISTS (SELECT FROM v2_voice.callback_wrap_recovery_pilot_audit a WHERE a.tenant_id=r.tenant_id AND a.attempt_id=r.attempt_id)
		AND NOT EXISTS (SELECT FROM v2_routing.completion_receipts c WHERE c.tenant_id=r.tenant_id AND c.interaction_id=r.interaction_id)
		FROM v2_voice.callback_reservations r WHERE r.tenant_id=$1 AND r.attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID, f.original.hash[:]}, &held)
	if !held {
		t.Fatal("denied or rolled-back recovery changed session ownership or released Wrap-up capacity")
	}
}

func (f wrapRecoveryFixture) assertRecovered(t *testing.T, input wrapRecoveryRequest, result wrapRecoveryResult, verifySlot bool) {
	t.Helper()
	f.assertOutbox(t, 1, 1, 1)
	var exact bool
	f.scan(t, `SELECT r.session_hash=$4 AND r.state='completed' AND i.state='callback_completed' AND i.revision=$5
		AND c.request_id=$6 AND c.from_revision=$5-1 AND c.disposition_id=$7 AND c.disposition_label='Recovered callback'
		AND e.revision=$5 AND e.occurred_at=$8 AND e.agent_id=r.agent_id
		AND a.original_hash=$4 AND a.successor_hash=$9 AND a.request_id=$6 AND a.disposition_id=$7 AND a.disposition_label=c.disposition_label
		AND a.owner_status=CASE WHEN EXISTS (SELECT FROM v2_identity.sessions s WHERE s.tenant_id=r.tenant_id AND s.token_hash=$4)
			THEN 'expired' ELSE 'absent' END
		AND a.bridge_seq=j.bridge_seq AND a.station_terminal_seq=j.station_terminal_seq AND a.recipient_terminal_seq=j.recipient_terminal_seq
		AND a.switch_core=$10 AND a.wrap_event_id=w.id AND a.completion_event_id=e.id AND a.wrap_revision=$5-1
		AND a.completed_revision=$5 AND a.completed_at=$8 AND a.queue_id=r.queue_id AND a.agent_id=r.agent_id AND a.interaction_id=i.id
		FROM v2_voice.callback_reservations r JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		JOIN v2_voice.callback_joined_attempts j ON j.tenant_id=r.tenant_id AND j.attempt_id=r.attempt_id
		JOIN v2_voice.callback_wrap_recovery_pilot_audit a ON a.tenant_id=r.tenant_id AND a.attempt_id=r.attempt_id
		JOIN v2_routing.completion_receipts c ON c.tenant_id=i.tenant_id AND c.interaction_id=i.id AND c.agent_id=r.agent_id
		JOIN v2_routing.outbox e ON e.tenant_id=i.tenant_id AND e.interaction_id=i.id AND e.event_kind='interaction.callback_completed'
		JOIN v2_routing.outbox w ON w.tenant_id=i.tenant_id AND w.interaction_id=i.id AND w.event_kind='interaction.callback_wrap_up'
		WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND i.id=$3`,
		[]any{f.tenant, f.reservation.AttemptID, f.callback, f.original.hash[:], result.revision, input.request, input.disposition,
			result.completedAt, input.successor[:], f.scope.Station.SwitchCore}, &exact)
	if !exact {
		t.Fatal("successor recovery did not keep exact original ownership, grouped disposition, one audit, and one standard completion")
	}
	if verifySlot {
		if next := f.next(t, f.store); next.Work == nil || next.Work.ID != f.ordinary {
			t.Fatal("recovered Wrap-up did not release capacity to the competing ordinary task")
		}
	}
}

func assertWrapRecoverySQLPermissions(t *testing.T, f wrapRecoveryFixture, input wrapRecoveryRequest, runtime *sql.DB, denied ...*sql.DB) {
	t.Helper()
	for _, role := range []string{"station_qa", "v2_identity", "v2_routing", wrapIdentityLogin, callbackSettlementLogin} {
		_, err := runtime.ExecContext(f.ctx, `SET ROLE `+role)
		assertCallbackReceiptSQLDenied(t, "recovery role elevation", err)
	}
	for _, query := range []string{
		`SELECT * FROM v2_identity.sessions`,
		`UPDATE v2_voice.callback_wrap_recovery_pilot_registry SET enabled=true`,
		`SELECT * FROM v2_voice.callback_wrap_recovery_pilot_audit`,
		`UPDATE v2_voice.callback_reservations SET state='completed'`,
		`UPDATE v2_routing.interactions SET state='callback_completed'`,
		`DELETE FROM v2_routing.completion_receipts`,
		`DELETE FROM v2_routing.outbox`,
	} {
		_, err := runtime.ExecContext(f.ctx, query)
		assertCallbackReceiptSQLDenied(t, "recovery direct table access", err)
	}
	for _, other := range denied {
		_, err := recoverCallbackWrap(f.ctx, other, input)
		assertCallbackReceiptSQLDenied(t, "foreign recovery invocation", err)
	}
}

func assertWrapLogoutBlocked(t *testing.T, ctx context.Context, admin *sql.DB, logoutPID, recoveryPID int, done <-chan error) {
	t.Helper()
	for {
		var blocked bool
		if err := admin.QueryRowContext(ctx, `SELECT $2::int=ANY(pg_blocking_pids($1::int))`, logoutPID, recoveryPID).Scan(&blocked); err != nil {
			t.Fatal("real successor Logout did not wait for the protected identity row")
		}
		if blocked {
			return
		}
		select {
		case err := <-done:
			t.Fatalf("successor Logout raced past the recovery transaction: %v", err)
		case <-ctx.Done():
			t.Fatal("successor Logout never waited for the protected identity row")
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func installWrapRecoveryCommitFault(t *testing.T, f wrapRecoveryFixture) func() {
	t.Helper()
	f.exec(t, `CREATE FUNCTION v2_routing.qa_fail_wrap_recovery() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'disposable wrap recovery commit fault' USING ERRCODE='23514'; END $$`)
	f.exec(t, `CREATE CONSTRAINT TRIGGER qa_fail_wrap_recovery AFTER INSERT ON v2_routing.outbox
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.event_kind='interaction.callback_completed')
		EXECUTE FUNCTION v2_routing.qa_fail_wrap_recovery()`)
	removed := false
	remove := func() {
		if !removed {
			f.exec(t, `DROP TRIGGER qa_fail_wrap_recovery ON v2_routing.outbox`)
			f.exec(t, `DROP FUNCTION v2_routing.qa_fail_wrap_recovery()`)
			removed = true
		}
	}
	t.Cleanup(remove)
	return remove
}
