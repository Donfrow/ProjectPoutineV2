package routing

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

func TestCallbackStationClaimsPostgres(t *testing.T) {
	ctx, owner, router := openCallbackStationPostgres(t)
	t.Run("exact issue and role fences", func(t *testing.T) {
		f := newCallbackStationFixture(t, ctx, owner, router, 0)
		privileged := New(owner)
		var exposed bool
		f.scan(t, `SELECT EXISTS (
			SELECT FROM unnest(ARRAY['v2_routing','v2_identity','v2_operator','v2_workflow','v2_chat']) AS roles(role_name)
			WHERE has_any_column_privilege(role_name::name,'v2_voice.callback_station_runtimes','SELECT,INSERT,UPDATE')
			OR has_any_column_privilege(role_name::name,'v2_voice.callback_station_claims','INSERT')
			OR has_column_privilege(role_name::name,'v2_voice.callback_station_claims','token_digest','SELECT')
			OR has_column_privilege(role_name::name,'v2_voice.callback_station_claims','settled_at','UPDATE')
		)`, nil, &exposed)
		if exposed {
			t.Fatal("a deployed database role inherited station claim or settlement authority")
		}
		for _, query := range []string{
			`SELECT runtime_id FROM v2_voice.callback_station_runtimes LIMIT 0`,
			`SELECT token_digest FROM v2_voice.callback_station_claims LIMIT 0`,
			`UPDATE v2_voice.callback_station_claims SET settled_at=clock_timestamp() WHERE false`,
			`INSERT INTO v2_voice.callback_station_claims (tenant_id,attempt_id) SELECT NULL,NULL WHERE false`,
		} {
			var denied *pgconn.PgError
			if _, err := router.db.ExecContext(ctx, query); !errors.As(err, &denied) || denied.Code != "42501" {
				t.Fatalf("runtime routing role was not denied by PostgreSQL: %s: %v", query, err)
			}
		}
		f.assertClaimDenied(t, router, f.owner.fingerprint, f.scope, f.digest)
		f.assertClaimDenied(t, privileged, f.sibling.fingerprint, f.scope, f.digest)
		wrongRuntime := f.scope
		wrongRuntime.AdapterBoot = f.sibling.request
		f.assertClaimDenied(t, privileged, f.owner.fingerprint, wrongRuntime, f.digest)
		claim := f.claim(t, privileged)
		f.assertClaimDenied(t, New(owner), f.owner.fingerprint, f.scope, f.digest)
		f.assertClaimDenied(t, privileged, f.owner.fingerprint, f.scope, sha256.Sum256([]byte("changed token")))
		var count int
		f.scan(t, `SELECT count(*) FROM v2_voice.callback_station_claims WHERE tenant_id=$1 AND attempt_id=$2`,
			[]any{f.tenant, f.reservation.AttemptID}, &count)
		if count != 1 {
			t.Fatalf("expected one durable station claim, got %d", count)
		}
		f.assertCapacityHeld(t)
		proof := f.terminalProof(t, claim)
		f.assertSettlementDenied(t, router, f.tenant, f.reservation.AttemptID, proof)
		f.assertSettlementDenied(t, privileged, f.sibling.request, f.reservation.AttemptID, proof)
		f.assertSettlementDenied(t, privileged, f.tenant, f.sibling.request, proof)
		wrongProof := proof
		wrongProof.Scope = wrongRuntime
		f.assertSettlementDenied(t, privileged, f.tenant, f.reservation.AttemptID, wrongProof)
		wrongProof = proof
		wrongProof.TokenDigest = sha256.Sum256([]byte("unrelated token"))
		f.assertSettlementDenied(t, privileged, f.tenant, f.reservation.AttemptID, wrongProof)
		wrongProof = proof
		wrongProof.At = claim.IssuedAt.Add(-time.Microsecond)
		f.assertSettlementDenied(t, privileged, f.tenant, f.reservation.AttemptID, wrongProof)
		f.assertCapacityHeld(t)
		f.settleAndReplay(t, privileged, proof, "cancelled")
		changedReplay := proof
		f.scan(t, `SELECT gen_random_uuid()`, nil, &changedReplay.StationLeg)
		f.assertSettlementDenied(t, privileged, f.tenant, f.reservation.AttemptID, changedReplay)
	})

	for _, scenario := range []struct{ name, stop, terminal string }{
		{"expiry", "expired", "expired"},
		{"binding withdrawal", "withdrawn", "withdrawn"},
		{"explicit cancellation", "cancelled", "cancelled"},
		{"logout", "session-ended", "withdrawn"},
	} {
		t.Run(scenario.name+" holds capacity until proof", func(t *testing.T) {
			var ttl time.Duration
			if scenario.name == "expiry" {
				ttl = 2 * time.Second
			}
			f := newCallbackStationFixture(t, ctx, owner, router, ttl)
			privileged := New(owner)
			claim := f.claim(t, privileged)
			switch scenario.name {
			case "expiry":
				for {
					var due bool
					f.scan(t, `SELECT clock_timestamp() >= $1`, []any{claim.Deadline}, &due)
					if due {
						break
					}
					select {
					case <-ctx.Done():
						t.Fatal(ctx.Err())
					case <-time.After(15 * time.Millisecond):
					}
				}
			case "binding withdrawal":
				f.withdrawOffer(t, scenario.name)
			case "explicit cancellation":
				got, err := router.CancelCallback(ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint)
				if err != nil {
					t.Fatal(err)
				}
				assertSameCallbackReservation(t, got, f.reservation)
			case "logout":
				f.exec(t, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, f.owner.fingerprint[:])
				if _, err := router.CancelCallback(ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint); !errors.Is(err, ErrNotFound) {
					t.Fatalf("logged-out owner could still cancel: %v", err)
				}
			}
			f.assertCapacityHeld(t)
			var stop string
			var settled sql.NullTime
			f.scan(t, `SELECT COALESCE(stop_reason,''),settled_at FROM v2_voice.callback_station_claims WHERE tenant_id=$1 AND attempt_id=$2`,
				[]any{f.tenant, f.reservation.AttemptID}, &stop, &settled)
			if stop != scenario.stop || settled.Valid {
				t.Fatalf("stop=%q settled=%t, want stop=%q with unresolved station", stop, settled.Valid, scenario.stop)
			}
			if got, err := router.CallbackReservation(ctx, f.tenant, f.agent, f.owner.fingerprint); got != nil ||
				(scenario.name == "logout" && !errors.Is(err, ErrNotFound)) || (scenario.name != "logout" && err != nil) {
				t.Fatalf("stopped reservation exposed a live owner action: %+v, %v", got, err)
			}
			if got, err := router.CancelCallback(ctx, f.tenant, f.agent, f.reservation.AttemptID, f.sibling.fingerprint); !errors.Is(err, ErrNotFound) || got.AttemptID != "" {
				t.Fatalf("sibling received or changed an unresolved station reservation: %+v, %v", got, err)
			}
			f.assertClaimDenied(t, privileged, f.owner.fingerprint, f.scope, f.digest)
			if scenario.name == "binding withdrawal" {
				f.settleFromDrain(t, privileged, scenario.terminal)
				return
			}
			f.settleAndReplay(t, privileged, f.terminalProof(t, claim), scenario.terminal)
		})
	}

	t.Run("exact terminal reconciles binding withdrawal before any poll", func(t *testing.T) {
		f := newCallbackStationFixture(t, ctx, owner, router, 0)
		privileged := New(owner)
		claim := f.claim(t, privileged)
		f.withdrawOffer(t, "binding withdrawal")
		var stop sql.NullString
		var available bool
		f.scan(t, `SELECT s.stop_reason,a.available FROM v2_voice.callback_station_claims s
			JOIN v2_routing.agent_state a ON a.tenant_id=s.tenant_id AND a.agent_id=$3
			WHERE s.tenant_id=$1 AND s.attempt_id=$2`, []any{f.tenant, f.reservation.AttemptID, f.agent}, &stop, &available)
		if stop.Valid || !available {
			t.Fatalf("fixture did not preserve an unpolled withdrawal: stop=%v available=%t", stop, available)
		}
		f.settleAndReplay(t, privileged, f.terminalProof(t, claim), "withdrawn")
		f.scan(t, `SELECT s.stop_reason,a.available FROM v2_voice.callback_station_claims s
			JOIN v2_routing.agent_state a ON a.tenant_id=s.tenant_id AND a.agent_id=$3
			WHERE s.tenant_id=$1 AND s.attempt_id=$2`, []any{f.tenant, f.reservation.AttemptID, f.agent}, &stop, &available)
		if stop.String != "withdrawn" || !available {
			t.Fatalf("settlement behaved like Agent cancellation: stop=%v available=%t", stop, available)
		}
	})

	t.Run("cancellation races exact terminal and old replay cannot release a later reservation", func(t *testing.T) {
		f := newCallbackStationFixture(t, ctx, owner, router, 0)
		f.raceTerminalThenReserve(t, New(owner))
	})

	t.Run("logout before the claim cannot acquire station capacity", func(t *testing.T) {
		f := newCallbackStationFixture(t, ctx, owner, router, 0)
		f.exec(t, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2`, f.tenant, f.owner.fingerprint[:])
		f.assertClaimDenied(t, New(owner), f.owner.fingerprint, f.scope, f.digest)
		var count int
		f.scan(t, `SELECT count(*) FROM v2_voice.callback_station_claims WHERE tenant_id=$1`, []any{f.tenant}, &count)
		if count != 0 {
			t.Fatalf("logged-out owner left %d station claims", count)
		}
	})

	t.Run("ninth runtime registration fails without disabling the current runtime", func(t *testing.T) {
		f := newCallbackStationFixture(t, ctx, owner, router, 0)
		const insertRetiredRuntime = `INSERT INTO v2_voice.callback_station_runtimes
			(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id,opened_at,retired_at)
			SELECT $1,gen_random_uuid(),$2,$3,gen_random_uuid(),gen_random_uuid(),$4,
			clock_timestamp()-interval '1 minute',clock_timestamp() FROM generate_series(1,$5::integer)`
		f.exec(t, insertRetiredRuntime, f.tenant, f.binding, f.queue, f.scope.ObservationID, 7)
		var denied *pgconn.PgError
		if _, err := owner.ExecContext(ctx, insertRetiredRuntime, f.tenant, f.binding, f.queue, f.scope.ObservationID, 1); !errors.As(err, &denied) || denied.Code != "23514" {
			t.Fatalf("ninth runtime registration did not fail with SQLSTATE 23514: %v", err)
		}
		var count int
		f.scan(t, `SELECT count(*) FROM v2_voice.callback_station_runtimes WHERE tenant_id=$1 AND binding=$2`,
			[]any{f.tenant, f.binding}, &count)
		if count != 8 {
			t.Fatalf("rejected registration left %d runtime generations, want 8", count)
		}
		privileged := New(owner)
		claim := f.claim(t, privileged)
		f.settleAndReplay(t, privileged, f.terminalProof(t, claim), "cancelled")
	})
}

func openCallbackStationPostgres(t *testing.T) (context.Context, *sql.DB, *Store) {
	t.Helper()
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("set V2_CALLBACK_OFFER_TEST_DSN to a migrated disposable V2 callback QA database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("could not parse the callback station QA DSN")
	}
	owner := stdlib.OpenDB(*config)
	t.Cleanup(func() { _ = owner.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	t.Cleanup(cancel)
	var database string
	if err := owner.QueryRowContext(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		t.Fatal("could not identify the disposable callback station QA database")
	}
	if !regexp.MustCompile(`^ppv2_offer_qa_[a-z0-9_]+$`).MatchString(database) {
		t.Fatal("callback station fixture requires a database named ppv2_offer_qa_...")
	}
	router := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SET ROLE v2_routing`)
		return err
	}))
	t.Cleanup(func() { _ = router.Close() })
	return ctx, owner, New(router)
}

type callbackStationFixture struct {
	callbackOfferFixture
	store       *Store
	owner       callbackReservationSession
	sibling     callbackReservationSession
	reservation CallbackReservation
	revision    int64
	scope       CallbackStationScope
	digest      [32]byte
}

func newCallbackStationFixture(t *testing.T, ctx context.Context, db *sql.DB, store *Store, ttl time.Duration) callbackStationFixture {
	t.Helper()
	return newCallbackStationFixtureOnCore(t, ctx, db, store, ttl, "")
}

func newCallbackStationFixtureOnCore(t *testing.T, ctx context.Context, db *sql.DB, store *Store, ttl time.Duration, core string) callbackStationFixture {
	t.Helper()
	f := newCallbackOfferFixture(t, ctx, db, true, true, false)
	enableCallbackReservations(t, f)
	f.addOrdinary(t)
	owner := newCallbackReservationSession(t, f)
	sibling := newCallbackReservationSession(t, f)
	var scope CallbackStationScope
	f.scan(t, `SELECT gen_random_uuid(),gen_random_uuid(),core_uuid,observation FROM v2_voice.calls WHERE tenant_id=$1 AND id=$2`,
		[]any{f.tenant, f.call}, &scope.RuntimeID, &scope.AdapterBoot, &scope.SwitchCore, &scope.ObservationID)
	if core != "" {
		scope.SwitchCore = core
	}
	f.exec(t, `INSERT INTO v2_voice.callback_station_runtimes (tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`, f.tenant, scope.RuntimeID, f.binding, f.queue, scope.AdapterBoot, scope.SwitchCore, scope.ObservationID)
	offer := f.requireOffer(t, f.next(t, store))
	if ttl > 0 {
		f.scan(t, `UPDATE v2_routing.interactions SET offer_expires_at=clock_timestamp()+($3::bigint*interval '1 millisecond')
			WHERE tenant_id=$1 AND id=$2 RETURNING offer_expires_at`, []any{f.tenant, f.callback, ttl.Milliseconds()}, offer.OfferExpiresAt)
	}
	reservation, err := store.ReserveCallback(ctx, f.tenant, f.agent, f.callback, owner.request, offer.Revision, owner.fingerprint)
	if err != nil || reservation.AttemptID == "" || reservation.State != "reserved" || !reservation.Deadline.Equal(*offer.OfferExpiresAt) {
		t.Fatalf("could not establish the exact callback reservation: %+v, %v", reservation, err)
	}
	return callbackStationFixture{callbackOfferFixture: f, store: store, owner: owner, sibling: sibling,
		reservation: reservation, revision: offer.Revision, scope: scope,
		digest: sha256.Sum256([]byte("disposable station token: " + reservation.AttemptID))}
}

func (f callbackStationFixture) assertCapacityHeld(t *testing.T) {
	t.Helper()
	snapshot := f.next(t, f.store)
	var state, agent, ordinary string
	var revision int64
	f.scan(t, `SELECT state,COALESCE(assigned_agent_id::text,''),revision FROM v2_routing.interactions
		WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.callback}, &state, &agent, &revision)
	f.scan(t, `SELECT state FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.ordinary}, &ordinary)
	if state != "callback_reserved" || agent != f.agent || revision != f.revision+1 || ordinary != "pending" ||
		snapshot.Work != nil || snapshot.CallbackOffer != nil {
		t.Fatalf("unresolved station claim released capacity: callback=%s revision=%d assigned=%t ordinary=%s work=%t offer=%t",
			state, revision, agent != "", ordinary, snapshot.Work != nil, snapshot.CallbackOffer != nil)
	}
}

func (f callbackStationFixture) claim(t *testing.T, owner *Store) CallbackStationClaim {
	t.Helper()
	got, err := owner.ClaimCallbackStation(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint, f.scope, f.digest)
	if err != nil || got.AttemptID != f.reservation.AttemptID || got.Scope != f.scope ||
		!got.Deadline.Equal(f.reservation.Deadline) || got.IssuedAt.IsZero() || !got.IssuedAt.Before(got.Deadline) ||
		got.StopReason != "" || got.SettledAt != nil {
		t.Fatalf("did not commit the exact original station claim: %+v, %v", got, err)
	}
	return got
}

func (f callbackStationFixture) assertClaimDenied(t *testing.T, store *Store, session [32]byte, scope CallbackStationScope, digest [32]byte) {
	t.Helper()
	got, err := store.ClaimCallbackStation(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, session, scope, digest)
	if err == nil || got.AttemptID != "" {
		t.Fatalf("unexpected station claim: attempt=%q err=%v", got.AttemptID, err)
	}
}

func (f callbackStationFixture) terminalProof(t *testing.T, claim CallbackStationClaim) CallbackStationProof {
	t.Helper()
	proof := CallbackStationProof{Kind: "station-terminal", Scope: f.scope, TokenDigest: f.digest}
	f.scan(t, `SELECT gen_random_uuid(),clock_timestamp()`, nil, &proof.StationLeg, &proof.At)
	if proof.At.Before(claim.IssuedAt) {
		t.Fatal("fixture clock is before station claim")
	}
	return proof
}

func (f callbackStationFixture) assertSettlementDenied(t *testing.T, store *Store, tenant, attempt string, proof CallbackStationProof) {
	t.Helper()
	got, err := store.SettleCallbackStation(f.ctx, tenant, attempt, proof)
	if err == nil || got.AttemptID != "" {
		t.Fatalf("unexpected settlement: attempt=%q err=%v", got.AttemptID, err)
	}
}

func (f callbackStationFixture) settleAndReplay(t *testing.T, store *Store, proof CallbackStationProof, terminal string) {
	t.Helper()
	got, err := store.SettleCallbackStation(f.ctx, f.tenant, f.reservation.AttemptID, proof)
	if err != nil || got.AttemptID != f.reservation.AttemptID || got.Scope != f.scope || !got.Deadline.Equal(f.reservation.Deadline) ||
		got.SettlementKind != proof.Kind || got.StationLeg != proof.StationLeg || got.SettledAt == nil ||
		got.EvidenceAt == nil || !got.EvidenceAt.Equal(proof.At) {
		t.Fatalf("unexpected station settlement: %+v, %v", got, err)
	}
	assertCallbackReservationReleased(t, f.callbackOfferFixture)
	f.assertWaiting(t, f.revision+2)
	var state string
	f.scan(t, `SELECT state FROM v2_voice.callback_reservations WHERE tenant_id=$1 AND attempt_id=$2`,
		[]any{f.tenant, f.reservation.AttemptID}, &state)
	if state != terminal {
		t.Fatalf("callback reservation state %q, want %q", state, terminal)
	}
	replay, err := New(f.db).SettleCallbackStation(f.ctx, f.tenant, f.reservation.AttemptID, proof)
	if err != nil || replay.AttemptID != got.AttemptID || replay.Scope != got.Scope || !replay.Deadline.Equal(got.Deadline) ||
		!replay.IssuedAt.Equal(got.IssuedAt) || replay.StopReason != got.StopReason || replay.StationLeg != got.StationLeg ||
		replay.SettlementKind != got.SettlementKind || replay.SettledAt == nil || !replay.SettledAt.Equal(*got.SettledAt) ||
		replay.EvidenceAt == nil || !replay.EvidenceAt.Equal(*got.EvidenceAt) {
		t.Fatalf("exact proof did not replay the original settlement: %+v, %v", replay, err)
	}
	f.assertWaiting(t, f.revision+2)
}

func (f callbackStationFixture) settleFromDrain(t *testing.T, store *Store, terminal string) {
	t.Helper()
	proof := CallbackStationProof{Kind: "runtime-drained", Scope: f.scope, TokenDigest: f.digest}
	f.scan(t, `SELECT clock_timestamp()`, nil, &proof.At)
	f.assertSettlementDenied(t, store, f.tenant, f.reservation.AttemptID, proof)
	f.scan(t, `UPDATE v2_voice.callback_station_runtimes SET retired_at=clock_timestamp()
		WHERE tenant_id=$1 AND runtime_id=$2 RETURNING retired_at`, []any{f.tenant, f.scope.RuntimeID}, &proof.At)
	f.assertSettlementDenied(t, store, f.tenant, f.reservation.AttemptID, proof)
	f.scan(t, `UPDATE v2_voice.callback_station_runtimes SET drained_at=clock_timestamp()
		WHERE tenant_id=$1 AND runtime_id=$2 RETURNING drained_at`, []any{f.tenant, f.scope.RuntimeID}, &proof.At)
	wrong := proof
	wrong.At = proof.At.Add(-time.Microsecond)
	f.assertSettlementDenied(t, store, f.tenant, f.reservation.AttemptID, wrong)
	wrong = proof
	wrong.Scope.SwitchCore = f.sibling.request
	f.assertSettlementDenied(t, store, f.tenant, f.reservation.AttemptID, wrong)
	f.assertCapacityHeld(t)
	f.settleAndReplay(t, store, proof, terminal)
}

func (f callbackStationFixture) raceTerminalThenReserve(t *testing.T, privileged *Store) {
	t.Helper()
	claim := f.claim(t, privileged)
	proof := f.terminalProof(t, claim)
	type cancelResult struct {
		CallbackReservation
		err error
	}
	type settleResult struct {
		CallbackStationClaim
		err error
	}
	start := make(chan struct{})
	cancellations := make(chan cancelResult, 1)
	settlements := make(chan settleResult, 1)
	go func() {
		<-start
		got, err := f.store.CancelCallback(f.ctx, f.tenant, f.agent, f.reservation.AttemptID, f.owner.fingerprint)
		cancellations <- cancelResult{got, err}
	}()
	go func() {
		<-start
		got, err := privileged.SettleCallbackStation(f.ctx, f.tenant, f.reservation.AttemptID, proof)
		settlements <- settleResult{got, err}
	}()
	close(start)
	select {
	case cancelled := <-cancellations:
		if cancelled.err != nil || cancelled.AttemptID != f.reservation.AttemptID ||
			(cancelled.State != "reserved" && cancelled.State != "cancelled") {
			t.Fatalf("concurrent cancellation lost its exact receipt: %+v", cancelled)
		}
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	var settled CallbackStationClaim
	select {
	case result := <-settlements:
		settled = result.CallbackStationClaim
		if result.err != nil || settled.AttemptID != f.reservation.AttemptID || settled.SettledAt == nil ||
			settled.SettlementKind != proof.Kind || settled.StationLeg != proof.StationLeg {
			t.Fatalf("concurrent terminal did not settle the exact ticket: %+v", result)
		}
	case <-f.ctx.Done():
		t.Fatal(f.ctx.Err())
	}
	f.assertWaiting(t, f.revision+2)
	if _, err := f.store.SetAvailable(f.ctx, f.tenant, f.agent, true); err != nil {
		t.Fatal(err)
	}
	offer := f.requireOffer(t, f.next(t, f.store))
	var request string
	f.scan(t, `SELECT gen_random_uuid()`, nil, &request)
	second, err := f.store.ReserveCallback(f.ctx, f.tenant, f.agent, f.callback, request, offer.Revision, f.owner.fingerprint)
	if err != nil || second.AttemptID == "" || second.AttemptID == f.reservation.AttemptID || second.State != "reserved" {
		t.Fatalf("could not reserve a new attempt after exact release: %+v, %v", second, err)
	}
	replayed, err := privileged.SettleCallbackStation(f.ctx, f.tenant, f.reservation.AttemptID, proof)
	if err != nil || replayed.AttemptID != settled.AttemptID || replayed.SettledAt == nil || !replayed.SettledAt.Equal(*settled.SettledAt) {
		t.Fatalf("old terminal did not replay its original settlement: %+v, %v", replayed, err)
	}
	current, err := f.store.CallbackReservation(f.ctx, f.tenant, f.agent, f.owner.fingerprint)
	if err != nil || current == nil {
		t.Fatalf("old settlement affected the new active reservation: %+v, %v", current, err)
	}
	assertSameCallbackReservation(t, *current, second)
	f.revision = offer.Revision
	f.assertCapacityHeld(t)
}
