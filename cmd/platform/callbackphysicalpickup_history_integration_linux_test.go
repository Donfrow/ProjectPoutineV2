//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
)

const physicalPickupHistoryRole = "v2_callback_pickup_history_runtime_qa"

func qualifyPhysicalPickupHistory(t *testing.T, ctx context.Context, owner *sql.DB, config *pgx.ConnConfig,
	app *application, pickup *physicalPickupFixture, fixture stationServiceAttemptFixture, ownerSession [32]byte) {
	t.Helper()
	if os.Getenv("V2_CALLBACK_PHYSICAL_PICKUP_HISTORY_QA") != "1" {
		return
	}
	if !pickup.projects() || config.User != "station_qa" || !strings.HasPrefix(config.Database, "ppv2_offer_qa_") || ownerSession == ([32]byte{}) {
		t.Fatal("physical pickup History requires the exact disposable signed-in physical fixture")
	}
	var original history.Event
	var queue string
	var originalReadyUntil time.Time
	pickup.mu.Lock()
	err := pickup.auditProjection(ctx)
	pickup.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	err = pickup.audit.QueryRowContext(ctx, `SELECT p.event_id,p.tenant_id,p.interaction_id,p.revision,o.event_kind,p.commit_at,r.queue_id,l.ready_until
		FROM v2_voice.callback_physical_pickups AS p
		JOIN v2_voice.callback_reservations AS r ON (r.tenant_id,r.attempt_id,r.interaction_id)=(p.tenant_id,p.attempt_id,p.interaction_id)
		JOIN v2_routing.outbox AS o ON (o.tenant_id,o.id,o.interaction_id,o.revision,o.agent_id,o.occurred_at)
			=(p.tenant_id,p.event_id,p.interaction_id,p.revision,r.agent_id,p.commit_at)
		JOIN v2_identity.sessions AS s ON (s.tenant_id,s.user_id,s.token_hash)=(r.tenant_id,r.agent_id,r.session_hash)
		JOIN v2_voice.callback_browser_station_links AS l ON (l.tenant_id,l.attempt_id)=(p.tenant_id,p.attempt_id)
		WHERE (p.tenant_id,p.attempt_id,p.interaction_id,r.agent_id,r.session_hash)=($1,$2,$3,$4,$5)
		  AND o.event_kind='interaction.callback_bridged' AND s.expires_at>statement_timestamp()`,
		fixture.tenant, fixture.attempt, fixture.task, fixture.agent, ownerSession[:]).Scan(
		&original.EventID, &original.TenantID, &original.InteractionID, &original.Revision, &original.Kind, &original.OccurredAt, &queue, &originalReadyUntil)
	if err != nil {
		t.Fatalf("physical pickup History did not find the committed event and original browser owner: %v", err)
	}
	original.Version, original.OccurredAt = 1, original.OccurredAt.UTC()
	reader := stationServiceFixtureLogin(t, ctx, owner, config, physicalPickupHistoryRole)
	for _, query := range []string{
		`SELECT event_id FROM v2_history.events LIMIT 0`,
		`SELECT canonical_body FROM v2_voice.callback_physical_pickup_evidence LIMIT 0`,
	} {
		_, err := reader.ExecContext(ctx, query)
		var postgres *pgconn.PgError
		if !errors.As(err, &postgres) || postgres.Code != "42501" {
			t.Fatal("the physical pickup reporting login could inspect direct evidence")
		}
	}
	stationServiceFixtureExec(t, ctx, owner, `ALTER ROLE v2_event_relay LOGIN`)
	stationServiceFixtureExec(t, ctx, owner, `ALTER ROLE v2_event_projector LOGIN`)
	relay := stationServiceFixtureLogin(t, ctx, owner, config, "v2_event_relay")
	projector := stationServiceFixtureLogin(t, ctx, owner, config, "v2_event_projector")
	reporter, reportSession := physicalPickupHistorySession(t, ctx, app, fixture.tenant, "reporting")
	supervisor, supervisorSession := physicalPickupHistorySession(t, ctx, app, fixture.tenant, "supervisor")
	from, to := original.OccurredAt, original.OccurredAt.Add(time.Microsecond)
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, reportSession, queue, from, to, 0)
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, supervisorSession, queue, from, to, -1)
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, ownerSession, queue, from, to, -1)

	deliverPhysicalPickupHistory(t, ctx, owner, relay, projector, original, func() {
		physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, reportSession, queue, from, to, 1)
	})
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, reportSession, queue, from, to, 1)
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, reportSession, queue, from.Add(-time.Microsecond), from, 0)
	var otherQueue string
	if err := owner.QueryRowContext(ctx, `INSERT INTO v2_routing.queues (tenant_id,name)
		VALUES ($1,'Isolated physical pickup reporting queue') RETURNING id`, fixture.tenant).Scan(&otherQueue); err != nil {
		t.Fatal(err)
	}
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, reportSession, otherQueue, from, to, 0)
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_operations.supervisor_queues (tenant_id,supervisor_id,queue_id)
		VALUES ($1,$2,$3)`, fixture.tenant, supervisor.ID, queue)
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, supervisorSession, queue, from, to, 1)
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, supervisorSession, otherQueue, from, to, -1)
	stationServiceFixtureExec(t, ctx, owner, `DELETE FROM v2_operations.supervisor_queues
		WHERE (tenant_id,supervisor_id,queue_id)=($1,$2,$3)`, fixture.tenant, supervisor.ID, queue)
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, supervisorSession, queue, from, to, -1)
	// The bound is the original short media readiness window. Wait on the
	// database clock so the historical check does not move the real call's clocks.
	if !originalReadyUntil.After(from) || originalReadyUntil.Sub(from) > 5*time.Second {
		t.Fatal("physical pickup used an unexpected owner media readiness window")
	}
	if _, err := owner.ExecContext(ctx, `SELECT pg_sleep(greatest(0,extract(epoch FROM ($1::timestamptz-clock_timestamp())))+.005)`,
		originalReadyUntil); err != nil {
		t.Fatalf("wait for original physical pickup owner readiness to elapse: %v", err)
	}
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, reportSession, queue, from, to, 1)
	stationServiceFixtureExec(t, ctx, owner, `UPDATE v2_identity.sessions SET expires_at=clock_timestamp()-interval '1 second'
		WHERE (tenant_id,user_id,token_hash)=($1,$2,$3)`, fixture.tenant, reporter.ID, reportSession[:])
	physicalPickupHistoryCount(t, ctx, reader, fixture.tenant, reportSession, queue, from, to, -1)
	fmt.Printf("STATION_BROWSER_PHYSICAL_PICKUP_HISTORY_VERIFIED %s %s %s\n", pickup.nonce, fixture.attempt, original.EventID)
}

func physicalPickupHistorySession(t *testing.T, ctx context.Context, app *application, tenant, role string) (identity.Staff, [32]byte) {
	t.Helper()
	const password = "Disposable physical pickup reporting test"
	email := role + "@physical-pickup-history.invalid"
	account, err := app.identity.CreateStaff(ctx, tenant, identity.AccountInput{Email: email, DisplayName: "Physical Pickup " + role, Password: password}, role)
	if err != nil {
		t.Fatalf("create physical pickup %s account: %v", role, err)
	}
	session, token, err := app.identity.Login(ctx, "hqa-"+tenant, email, password)
	if err != nil || token == "" || session.UserID != account.ID || session.Role != role || session.TenantID != tenant {
		t.Fatalf("sign in as physical pickup %s: %v", role, err)
	}
	return account, sha256.Sum256([]byte(token))
}

func physicalPickupHistoryCount(t *testing.T, ctx context.Context, db *sql.DB, tenant string, session [32]byte,
	queue string, from, to time.Time, want int64) {
	t.Helper()
	var outcome string
	var visits, callbacks sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT outcome,pickup_visits,logical_callbacks FROM
		v2_history.pilot_count_qualified_callback_pickups($1,$2,$3,$4,$5)`, tenant, session[:], queue, from, to).
		Scan(&outcome, &visits, &callbacks)
	if want == -1 && errors.Is(err, sql.ErrNoRows) {
		return
	}
	if want == -1 || err != nil || outcome != "ok" || !visits.Valid || !callbacks.Valid || visits.Int64 != want || callbacks.Int64 != want {
		t.Fatalf("physical pickup aggregate returned %q %v/%v, expected %d: %v", outcome, visits, callbacks, want, err)
	}
}

func deliverPhysicalPickupHistory(t *testing.T, ctx context.Context, owner, relay, projector *sql.DB, original history.Event, afterLostDelivery func()) {
	t.Helper()
	var sequence int64
	if err := owner.QueryRowContext(ctx, `SELECT greatest(
		coalesce((SELECT max(stream_sequence) FROM v2_history.events),0),
		coalesce((SELECT max(stream_sequence) FROM v2_history.delivery),0),
		coalesce((SELECT max(stream_sequence) FROM v2_history.quarantine),0))`).Scan(&sequence); err != nil {
		t.Fatal(err)
	}
	ackLost := errors.New("disposable physical pickup publish acknowledgment lost after projection")
	var firstBody []byte
	var firstSequence, replaySequence int64
	publish := func(ctx context.Context, event history.Event) (int64, error) {
		if event.TenantID != original.TenantID || event.Kind == original.Kind && event != original {
			return 0, errors.New("physical pickup history relay changed the owner tenant or exact event")
		}
		body, err := json.Marshal(event)
		if err != nil {
			return 0, err
		}
		if event.EventID == original.EventID && firstBody != nil && !bytes.Equal(body, firstBody) {
			return 0, errors.New("physical pickup history replay changed the event bytes")
		}
		sequence++
		if err := history.Project(ctx, projector, event.Subject(), body, sequence); err != nil {
			return 0, err
		}
		if event == original {
			if firstBody == nil {
				firstBody, firstSequence = body, sequence
				return 0, ackLost
			}
			if replaySequence != 0 {
				return 0, errors.New("physical pickup history relay retried after its replay was acknowledged")
			}
			replaySequence = sequence
		}
		return sequence, nil
	}
	for i := 0; i < 20; i++ {
		delivered, err := history.RelayOne(ctx, relay, original.TenantID, publish)
		if !delivered && errors.Is(err, ackLost) {
			afterLostDelivery()
			continue
		}
		if err != nil {
			t.Fatalf("physical pickup history delivery failed: %v", err)
		}
		if !delivered && firstSequence > 0 && replaySequence > firstSequence {
			var exact bool
			digest := sha256.Sum256(firstBody)
			err := owner.QueryRowContext(ctx, `SELECT (h.interaction_id,h.revision,h.kind,h.occurred_at,h.digest,h.stream_sequence)
				=($3,$4,$5,$6,$7,$8) AND d.stream_sequence=$9
				FROM v2_history.events AS h JOIN v2_history.delivery AS d ON (d.tenant_id,d.event_id)=(h.tenant_id,h.event_id)
				WHERE (h.tenant_id,h.event_id)=($1,$2)`, original.TenantID, original.EventID, original.InteractionID,
				original.Revision, original.Kind, original.OccurredAt, digest[:], firstSequence, replaySequence).Scan(&exact)
			if err != nil || !exact {
				t.Fatalf("physical pickup history did not preserve one committed projection and acknowledged retry: %v", err)
			}
			return
		}
		if !delivered {
			break
		}
	}
	t.Fatal("physical pickup history did not deliver the exact event and its replay")
}
