//go:build callbackstationqa

package routing

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"

	"projectpoutinev2/internal/history"
)

type callbackOutcomeHistory struct {
	relay, projector *sql.DB
	sequence         int64
	otherTenant      string
}

func openCallbackOutcomeHistory(t *testing.T, ctx context.Context, owner *sql.DB) *callbackOutcomeHistory {
	t.Helper()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil {
		t.Fatal("invalid disposable History database DSN")
	}
	login := func(role string) *sql.DB {
		var secret [32]byte
		if _, err := rand.Read(secret[:]); err != nil {
			t.Fatal(err)
		}
		config.User, config.Password = role, hex.EncodeToString(secret[:])
		if _, err := owner.ExecContext(ctx, "ALTER ROLE "+pgx.Identifier{role}.Sanitize()+" LOGIN PASSWORD '"+config.Password+"'"); err != nil {
			t.Fatal("could not provision the disposable History login", role)
		}
		db := stdlib.OpenDB(*config)
		t.Cleanup(func() { _ = db.Close() })
		var actual string
		if err := db.QueryRowContext(ctx, "SELECT session_user").Scan(&actual); err != nil || actual != role {
			t.Fatal("could not authenticate the disposable History login", role)
		}
		return db
	}
	lane := &callbackOutcomeHistory{relay: login("v2_event_relay"), projector: login("v2_event_projector")}
	if err := owner.QueryRowContext(ctx, `INSERT INTO v2_identity.tenants (slug,name,provision_digest)
		VALUES ('callback-history-isolation','Callback History isolation',decode('00','hex')) RETURNING id::text`).Scan(&lane.otherTenant); err != nil {
		t.Fatal("could not provision the other disposable History tenant")
	}
	return lane
}

func (h *callbackOutcomeHistory) verify(t *testing.T, f callbackNoAnswerConsumeFixture, outcome callbackNoAnswerConsumeResult) {
	t.Helper()
	ctx := f.ctx
	outcomeKind := "interaction." + outcome.state
	ackLost := errors.New("disposable publisher accepted the message but lost the acknowledgment")
	var firstBody []byte
	var firstSubject string
	var priorRevision int64
	var outcomeEvent history.Event
	ordinaryDelivered := false
	publish := func(ctx context.Context, event history.Event) (int64, error) {
		body, err := json.Marshal(event)
		if err != nil {
			return 0, err
		}
		if event.TenantID != f.tenant {
			t.Fatal("relay used the wrong tenant")
		}
		if event.InteractionID == f.callback && event.Revision <= priorRevision {
			t.Fatal("callback history advanced out of revision order")
		}
		if event.Kind == outcomeKind {
			if event.InteractionID != f.callback || event.Revision != outcome.revision || !event.OccurredAt.Equal(outcome.appliedAt) || priorRevision == 0 {
				t.Fatalf("relay outcome came from exact interaction=%t at revision=%d time_match=%t after revision=%d, want revision=%d",
					event.InteractionID == f.callback, event.Revision, event.OccurredAt.Equal(outcome.appliedAt), priorRevision, outcome.revision)
			}
			if firstBody == nil {
				firstBody, firstSubject = body, event.Subject()
				h.sequence++
				if err := history.Project(ctx, h.projector, firstSubject, firstBody, h.sequence); err != nil {
					return 0, err
				}
				return 0, ackLost
			}
			if !bytes.Equal(body, firstBody) || event.Subject() != firstSubject {
				t.Fatal("retry changed the accepted event bytes, identity or subject")
			}
			outcomeEvent = event
		}
		if event.InteractionID == f.callback {
			priorRevision = event.Revision
		}
		if event.Kind == "offer.created" && event.InteractionID == f.ordinary {
			if outcomeEvent.EventID == "" {
				t.Fatal("follow-on ordinary offer preceded the callback outcome")
			}
			ordinaryDelivered = true
		}
		h.sequence++
		return h.sequence, history.Project(ctx, h.projector, event.Subject(), body, h.sequence)
	}
	lossCount := 0
	for step := 0; step < 20; step++ {
		delivered, err := history.RelayOne(ctx, h.relay, f.tenant, publish)
		if errors.Is(err, ackLost) && !delivered {
			lossCount++
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if !delivered {
			break
		}
	}
	if lossCount != 1 || outcomeEvent.EventID == "" || !ordinaryDelivered {
		t.Fatal("History did not retry the exact outcome and deliver the later ordinary offer")
	}

	for _, fault := range []struct {
		edit   func(*history.Event, *string)
		reason string
	}{
		{func(e *history.Event, _ *string) { e.OccurredAt = e.OccurredAt.AddDate(0, 0, 1) }, "conflicting_identity"},
		{func(_ *history.Event, subject *string) { *subject += ".mismatch" }, "invalid_envelope"},
		{func(e *history.Event, _ *string) { e.Version++ }, "invalid_envelope"},
		{func(e *history.Event, _ *string) { e.Revision = 1 }, "invalid_envelope"},
		{func(e *history.Event, subject *string) { e.Kind += "_unknown"; *subject = e.Subject() }, "invalid_envelope"},
	} {
		event, subject := outcomeEvent, firstSubject
		fault.edit(&event, &subject)
		body, err := json.Marshal(event)
		if err != nil {
			t.Fatal(err)
		}
		h.sequence++
		if err := history.Project(ctx, h.projector, subject, body, h.sequence); err != nil {
			t.Fatal(err)
		}
		var reason string
		f.scan(t, "SELECT reason FROM v2_history.quarantine WHERE stream_sequence=$1", []any{h.sequence}, &reason)
		if reason != fault.reason {
			t.Fatalf("History recorded quarantine %q, want %q", reason, fault.reason)
		}
	}
	events, err := history.Read(ctx, f.store.db, f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, event := range events {
		if event.EventID == outcomeEvent.EventID {
			if event.Kind != outcomeKind || event.Revision != outcome.revision || !event.OccurredAt.Equal(outcome.appliedAt) {
				t.Fatal("History replay changed the immutable outcome")
			}
			count++
		}
	}
	if count != 1 {
		t.Fatalf("History stored %d copies of the callback outcome", count)
	}
	tx, err := f.store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", h.otherTenant); err != nil {
		t.Fatal(err)
	}
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_history.events WHERE tenant_id=$1 AND event_id=$2",
		f.tenant, outcomeEvent.EventID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("another tenant could read the outcome: count=%d err=%v", count, err)
	}
	t.Log("History replay, one immutable callback outcome, later ordinary offer, quarantine and tenant isolation verified")
}
