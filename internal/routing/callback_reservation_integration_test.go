package routing

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/callbacksignal"
)

func TestCallbackReservationsPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("set V2_CALLBACK_OFFER_TEST_DSN to a migrated disposable V2 callback QA database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("could not parse the callback reservation QA DSN")
	}
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	var database string
	if err := owner.QueryRowContext(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		t.Fatal("could not identify the disposable callback reservation QA database")
	}
	if !regexp.MustCompile(`^ppv2_offer_qa_[a-z0-9_]+$`).MatchString(database) {
		t.Fatal("callback reservation fixture requires a database named ppv2_offer_qa_...")
	}
	openRouting := func(t *testing.T) *Store {
		t.Helper()
		db := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, `SET ROLE v2_routing`)
			return err
		}))
		t.Cleanup(func() { _ = db.Close() })
		return New(db)
	}

	t.Run("browser signaling publishes only on first committed start", func(t *testing.T) {
		f := newCallbackOfferFixture(t, ctx, owner, true, true, false)
		enableCallbackReservations(t, f)
		store := openRouting(t)
		session := newCallbackReservationSession(t, f)
		offer := f.requireOffer(t, f.next(t, store))
		reservation, err := store.ReserveCallback(ctx, f.tenant, f.agent, f.callback, session.request, offer.Revision, session.fingerprint)
		if err != nil {
			t.Fatal(err)
		}
		var browserRequest, grant, boot string
		f.scan(t, `SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid()`, nil, &browserRequest, &grant, &boot)
		sdp := "v=0\r\nm=audio 9 UDP/TLS/RTP/SAVPF 0\r\na=rtpmap:0 PCMU/8000\r\na=rtcp-mux\r\na=fingerprint:sha-256 A0" +
			strings.Repeat(":A0", 31) + "\r\n"
		intent := callbacksignal.Intent{Tenant: f.tenant, Queue: f.queue, Binding: f.binding, Agent: f.agent,
			Attempt: reservation.AttemptID, Interaction: reservation.InteractionID, Request: browserRequest,
			Revision: offer.Revision + 1, Session: session.fingerprint, OfferDigest: sha256.Sum256([]byte(sdp)), Cutoff: reservation.Deadline}
		adapter := callbacksignal.Adapter{Grant: grant, Boot: boot, Leaf: sha256.Sum256([]byte("scratch browser signaling adapter"))}
		scope := CallbackBrowserRequest{AttemptID: intent.Attempt, InteractionID: intent.Interaction, RequestID: intent.Request, Revision: intent.Revision}
		commit := func(ctx context.Context, exact callbacksignal.Intent) (bool, error) {
			result, err := store.StartCallbackBrowser(ctx, exact.Tenant, exact.Agent, scope, exact.OfferDigest, exact.Session)
			return result.Fresh && result.Deadline.Equal(exact.Cutoff), err
		}
		authorize := func(ctx context.Context, access callbacksignal.Access) (bool, error) {
			receipt, err := store.PollCallbackBrowser(ctx, access.Intent.Tenant, access.Intent.Agent, scope, access.Intent.Session)
			return err == nil && !receipt.Fresh && receipt.Deadline.Equal(intent.Cutoff) && access.Adapter == adapter, err
		}
		newSlot := func() *callbacksignal.Rendezvous {
			slot, err := callbacksignal.New(intent, adapter, commit, authorize)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(slot.Close)
			return slot
		}
		slot := newSlot()
		if err := slot.Start(ctx, intent, sdp); err != nil {
			t.Fatal("fresh PostgreSQL commit did not publish the local offer", err)
		}
		var count int
		f.scan(t, `SELECT count(*) FROM v2_voice.callback_browser_intents WHERE tenant_id=$1 AND attempt_id=$2 AND offer_digest=$3`,
			[]any{f.tenant, reservation.AttemptID, intent.OfferDigest[:]}, &count)
		if count != 1 {
			t.Fatal("expected one exact committed offer digest")
		}
		ticket, err := slot.Take(ctx, intent, adapter)
		if err != nil || ticket.SDP != sdp || !ticket.Cutoff.Equal(reservation.Deadline) {
			t.Fatal("observed commit could not be checked out once", err)
		}
		replacement := newSlot()
		if err := replacement.Start(ctx, intent, sdp); !errors.Is(err, callbacksignal.ErrUnavailable) {
			t.Fatal("replacement reconstructed its offer from durable replay", err)
		}
		if got, err := replacement.Take(ctx, intent, adapter); err == nil || got != (callbacksignal.Offer{}) {
			t.Fatal("replacement obtained signaling transport data without a new commit")
		}
	})

	t.Run("exact session race and durable cancellation", func(t *testing.T) {
		f := newCallbackOfferFixture(t, ctx, owner, true, true, false)
		store := openRouting(t)
		f.addOrdinary(t)
		offer := f.requireOffer(t, f.next(t, store))
		first, second := newCallbackReservationSession(t, f), newCallbackReservationSession(t, f)
		if _, err := store.ReserveCallback(ctx, f.tenant, f.agent, f.callback, first.request, offer.Revision, first.fingerprint); err == nil {
			t.Fatal("reservation succeeded with reservation opt-in at its default")
		}
		enableCallbackReservations(t, f)
		if _, err := store.ReserveCallback(ctx, f.tenant, f.agent, f.callback, first.request, offer.Revision-1, first.fingerprint); err == nil {
			t.Fatal("reservation accepted an old offer revision")
		}

		type outcome struct {
			session callbackReservationSession
			receipt CallbackReservation
			err     error
		}
		start := make(chan struct{})
		results := make(chan outcome, 2)
		for _, session := range []callbackReservationSession{first, second} {
			go func() {
				<-start
				receipt, err := store.ReserveCallback(ctx, f.tenant, f.agent, f.callback, session.request, offer.Revision, session.fingerprint)
				results <- outcome{session, receipt, err}
			}()
		}
		close(start)
		read := func() outcome {
			select {
			case result := <-results:
				return result
			case <-ctx.Done():
				t.Fatal(ctx.Err())
				return outcome{}
			}
		}
		winner, loser := read(), read()
		if winner.err != nil {
			winner, loser = loser, winner
		}
		if winner.err != nil || loser.err == nil || loser.receipt.AttemptID != "" {
			t.Fatalf("expected one winner for the exact offer, got errors %v and %v", winner.err, loser.err)
		}
		reserved := winner.receipt
		if reserved.AttemptID == "" || reserved.InteractionID != f.callback || reserved.State != "reserved" || !reserved.Deadline.Equal(*offer.OfferExpiresAt) {
			t.Fatalf("incomplete reservation receipt: %+v", reserved)
		}
		var attempts int
		f.scan(t, `SELECT count(*) FROM v2_voice.callback_reservations WHERE tenant_id=$1 AND interaction_id=$2`, []any{f.tenant, f.callback}, &attempts)
		if attempts != 1 {
			t.Fatalf("exact offer race persisted %d reservation attempts", attempts)
		}
		if snapshot := f.next(t, store); snapshot.Work != nil || snapshot.CallbackOffer != nil || !snapshot.Available {
			t.Fatalf("reserved callback did not retain exclusive capacity: %+v", snapshot)
		}
		var ordinaryState string
		f.scan(t, `SELECT state FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.ordinary}, &ordinaryState)
		if ordinaryState != "pending" {
			t.Fatalf("ordinary item advanced during reservation: %s", ordinaryState)
		}

		restarted := openRouting(t)
		ownerReceipt, err := restarted.CallbackReservation(ctx, f.tenant, f.agent, winner.session.fingerprint)
		if err != nil || ownerReceipt == nil {
			t.Fatalf("exact session lost its reservation when reopening the store: %v", err)
		}
		assertSameCallbackReservation(t, *ownerReceipt, reserved)
		if sibling, err := restarted.CallbackReservation(ctx, f.tenant, f.agent, loser.session.fingerprint); sibling != nil || (err != nil && !errors.Is(err, ErrNotFound)) {
			t.Fatalf("sibling browser received reservation data or an unexpected error: %v, %v", sibling, err)
		}
		if cancellation, err := restarted.CancelCallback(ctx, f.tenant, f.agent, reserved.AttemptID, loser.session.fingerprint); !errors.Is(err, ErrNotFound) || cancellation.AttemptID != "" {
			t.Fatalf("sibling browser cancel was not fenced: attempt=%q err=%v", cancellation.AttemptID, err)
		}
		retry, err := restarted.ReserveCallback(ctx, f.tenant, f.agent, f.callback, winner.session.request, offer.Revision, winner.session.fingerprint)
		if err != nil {
			t.Fatalf("exact retry failed after reopening the store: %v", err)
		}
		assertSameCallbackReservation(t, retry, reserved)
		for _, change := range []struct {
			name, request, interaction string
			revision                   int64
			fingerprint                [32]byte
		}{
			{"request", loser.session.request, f.callback, offer.Revision, winner.session.fingerprint},
			{"revision", winner.session.request, f.callback, offer.Revision + 1, winner.session.fingerprint},
			{"task", winner.session.request, f.ordinary, offer.Revision, winner.session.fingerprint},
			{"session", winner.session.request, f.callback, offer.Revision, loser.session.fingerprint},
		} {
			got, err := restarted.ReserveCallback(ctx, f.tenant, f.agent, change.interaction, change.request, change.revision, change.fingerprint)
			if err == nil || got.AttemptID != "" {
				t.Fatalf("changed %s replay received attempt %q, err=%v", change.name, got.AttemptID, err)
			}
		}

		cancelled, err := restarted.CancelCallback(ctx, f.tenant, f.agent, reserved.AttemptID, winner.session.fingerprint)
		if err != nil {
			t.Fatal(err)
		}
		reserved.State = "cancelled"
		assertSameCallbackReservation(t, cancelled, reserved)
		replayed, err := store.CancelCallback(ctx, f.tenant, f.agent, reserved.AttemptID, winner.session.fingerprint)
		if err != nil {
			t.Fatal(err)
		}
		assertSameCallbackReservation(t, replayed, cancelled)
		terminal, err := store.ReserveCallback(ctx, f.tenant, f.agent, f.callback, winner.session.request, offer.Revision, winner.session.fingerprint)
		if err != nil {
			t.Fatalf("exact reserve replay lost its terminal receipt: %v", err)
		}
		assertSameCallbackReservation(t, terminal, cancelled)
		assertCallbackReservationGone(t, store, f, winner.session)
		assertCallbackReservationReleased(t, f)
		if snapshot := f.next(t, store); snapshot.Available || snapshot.Work != nil || snapshot.CallbackOffer != nil {
			t.Fatalf("explicit cancellation did not take the Agent unavailable without reoffering: %+v", snapshot)
		}

		// The next real routing pass observes the unchanged source-based tie
		// break and uses the capacity released by cancellation.
		if _, err := restarted.SetAvailable(ctx, f.tenant, f.agent, true); err != nil {
			t.Fatal(err)
		}
		if next := f.requireOffer(t, f.next(t, restarted)); next.Revision <= offer.Revision {
			t.Fatalf("callback resumed matching with stale offer revision: %d -> %d", offer.Revision, next.Revision)
		}
	})

	for _, scenario := range []struct{ name, terminal string }{
		{"expiry", "expired"}, {"binding withdrawal", "withdrawn"}, {"membership withdrawal", "withdrawn"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newCallbackOfferFixture(t, ctx, owner, true, true, false)
			enableCallbackReservations(t, f)
			store := openRouting(t)
			offer := f.requireOffer(t, f.next(t, store))
			session := newCallbackReservationSession(t, f)
			reserved, err := store.ReserveCallback(ctx, f.tenant, f.agent, f.callback, session.request, offer.Revision, session.fingerprint)
			if err != nil || reserved.State != "reserved" {
				t.Fatalf("reserve before %s: %+v, %v", scenario.name, reserved, err)
			}
			if scenario.name == "expiry" {
				backdateCallbackReservation(t, f, reserved.AttemptID)
			} else {
				f.withdrawOffer(t, scenario.name)
			}
			assertCallbackReservationGone(t, store, f, session)
			assertCallbackReservationReleased(t, f)
			var state string
			var available bool
			f.scan(t, `SELECT r.state,a.available FROM v2_voice.callback_reservations r
				JOIN v2_routing.agent_state a ON a.tenant_id=r.tenant_id AND a.agent_id=r.agent_id
				WHERE r.tenant_id=$1 AND r.attempt_id=$2`, []any{f.tenant, reserved.AttemptID}, &state, &available)
			if state != scenario.terminal || available != (scenario.terminal == "withdrawn") {
				t.Fatalf("wrong terminal state=%s or Agent availability=%t after %s", state, available, scenario.name)
			}
			if scenario.name == "expiry" {
				f.exec(t, `INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,enqueued_at)
					VALUES ($1,$2,$3,'older-ordinary-qa','Ordinary work',$4)`, f.tenant, f.queue, f.ordinary, f.queued.Add(-time.Second))
				if _, err := store.SetAvailable(ctx, f.tenant, f.agent, true); err != nil {
					t.Fatal(err)
				}
				snapshot := f.next(t, store)
				if snapshot.Work == nil || snapshot.Work.ID != f.ordinary || snapshot.CallbackOffer != nil {
					t.Fatalf("older ordinary work could not use released callback capacity: %+v", snapshot)
				}
			}
		})
	}
}

type callbackReservationSession struct {
	request     string
	fingerprint [32]byte
}

func newCallbackReservationSession(t *testing.T, f callbackOfferFixture) callbackReservationSession {
	t.Helper()
	var session callbackReservationSession
	if _, err := rand.Read(session.fingerprint[:]); err != nil {
		t.Fatal(err)
	}
	f.scan(t, `SELECT gen_random_uuid()`, nil, &session.request)
	f.exec(t, `INSERT INTO v2_identity.sessions (tenant_id,token_hash,user_id,expires_at)
		VALUES ($1,$2,$3,clock_timestamp()+interval '1 hour')`, f.tenant, session.fingerprint[:], f.agent)
	return session
}

func enableCallbackReservations(t *testing.T, f callbackOfferFixture) {
	t.Helper()
	f.exec(t, `UPDATE v2_voice.bindings SET local_callback_reservations=true WHERE tenant_id=$1 AND generation=$2`, f.tenant, f.binding)
}

func backdateCallbackReservation(t *testing.T, f callbackOfferFixture, attempt string) {
	t.Helper()
	f.exec(t, `UPDATE v2_voice.callback_reservations SET deadline=clock_timestamp()-interval '1 second' WHERE tenant_id=$1 AND attempt_id=$2`,
		f.tenant, attempt)
}

func assertSameCallbackReservation(t *testing.T, got, want CallbackReservation) {
	t.Helper()
	if got.AttemptID != want.AttemptID || got.InteractionID != want.InteractionID || !got.Deadline.Equal(want.Deadline) || got.State != want.State {
		t.Fatalf("callback reservation %+v; want %+v", got, want)
	}
}

func assertCallbackReservationGone(t *testing.T, store *Store, f callbackOfferFixture, session callbackReservationSession) {
	t.Helper()
	if got, err := store.CallbackReservation(f.ctx, f.tenant, f.agent, session.fingerprint); err != nil || got != nil {
		t.Fatalf("terminal callback reservation is still active: %v, %v", got, err)
	}
}

func assertCallbackReservationReleased(t *testing.T, f callbackOfferFixture) {
	t.Helper()
	var state, source string
	var enqueued time.Time
	var agent sql.NullString
	var expires sql.NullTime
	f.scan(t, `SELECT state,callback_source_id,enqueued_at,assigned_agent_id,offer_expires_at
		FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.callback}, &state, &source, &enqueued, &agent, &expires)
	if state != "callback_waiting" || source != f.source || !enqueued.Equal(f.queued) || agent.Valid || expires.Valid {
		t.Fatalf("callback did not resume its original dormant rank: state=%s source=%q enqueued=%v assigned=%t deadline=%t",
			state, source, enqueued, agent.Valid, expires.Valid)
	}
}
