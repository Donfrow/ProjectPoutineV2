//go:build callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
)

// Only the ephemeral, Unix-socket-only clone from test-callback334-clone.cjs.
func TestCallback334Clone(t *testing.T) {
	if os.Getenv("V2_CALLBACK334_CLONE") != "1" {
		t.Skip("requires a disposable V2 clone")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	cfg, err := pgx.ParseConfig("host=/var/run/postgresql dbname=ppv2_334_qa user=postgres sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	owner := stdlib.OpenDB(*cfg)
	defer owner.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := owner.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("ALTER ROLE v2_event_relay LOGIN; ALTER ROLE v2_event_projector LOGIN")
	reader := stationServiceFixtureLogin(t, ctx, owner, cfg, callbackLifecycleLocalRole)
	if !validCallbackLifecycleReader(reader) {
		t.Fatal("unsafe reader")
	}
	relay := stationServiceFixtureLogin(t, ctx, owner, cfg, "v2_event_relay")
	projector := stationServiceFixtureLogin(t, ctx, owner, cfg, "v2_event_projector")
	app, _ := browserLinkFixtureApplication(t, cfg)
	app.callbackLifecycleDB = reader
	app.callbackLifecycleLocal = true
	var sequence int64
	lifecycleFixtureScan(t, ctx, owner, "SELECT max(stream_sequence) FROM v2_history.events", nil, &sequence)
	var original, name, empty, completedTenant string
	for _, kind := range []string{"completed", "manual", "no_answer", "platform_fault"} {
		var tenant, queue, interaction string
		var at time.Time
		if kind == "completed" {
			lifecycleFixtureScan(t, ctx, owner, "SELECT tenant_id,queue_id,callback_task FROM v2_voice.callback_requests WHERE callback_task='8ac4d576-63b8-421d-8e58-64f0e66bbfa4'", nil, &tenant, &queue, &interaction)
			lifecycleFixtureScan(t, ctx, owner, "SELECT occurred_at FROM v2_routing.outbox WHERE interaction_id=$1 AND event_kind='interaction.callback_completed'", []any{interaction}, &at)
			original = queue
			completedTenant = tenant
			lifecycleFixtureScan(t, ctx, owner, "SELECT name FROM v2_routing.queues WHERE id=$1", []any{queue}, &name)
			lifecycleFixtureScan(t, ctx, owner, "INSERT INTO v2_routing.queues(tenant_id,name) VALUES ($1,'Empty callback reporting queue') RETURNING id", []any{tenant}, &empty)
		} else {
			lifecycleFixtureScan(t, ctx, owner, "SELECT tenant_id,queue_id,interaction_id,occurred_at FROM v2_voice.callback_local_deferral_episodes WHERE source_kind=$1 ORDER BY occurred_at DESC LIMIT 1", []any{kind}, &tenant, &queue, &interaction, &at)
		}
		// After the installed relay catches up, recreate projection lag only
		// in the disposable clone. Preserve the original routing outbox.
		exec(`WITH removed AS (
			DELETE FROM v2_history.events WHERE tenant_id=$1 AND interaction_id=$2
			  AND revision>1 AND kind LIKE 'interaction.callback%' RETURNING tenant_id,event_id
		) DELETE FROM v2_history.delivery d USING removed r
		  WHERE (d.tenant_id,d.event_id)=(r.tenant_id,r.event_id)`, tenant, interaction)
		exec("UPDATE v2_identity.tenants SET slug='hqa-'||id::text WHERE id=$1", tenant)
		account, err := app.identity.CreateStaff(ctx, tenant, identity.AccountInput{Email: "check@callback-lifecycle.invalid", DisplayName: "Clone QA", Password: lifecycleFixturePassword}, "reporting")
		if err != nil {
			t.Fatal(err)
		}
		_, token, err := app.identity.Login(ctx, "hqa-"+tenant, account.Email, lifecycleFixturePassword)
		if err != nil {
			t.Fatal(err)
		}
		hash := sha256.Sum256([]byte(token))
		from, to := at.Add(-time.Hour), at.Add(time.Hour)
		check := func(start time.Time, want [6]int) {
			t.Helper()
			var got [6]int
			err := reader.QueryRowContext(ctx, "SELECT waiting,deferred_in_period,resumed_in_period,physical_pickups,completed_in_period,distinct_sources FROM v2_history.count_callback_lifecycle($1,$2,$3,$4,$5)", tenant, hash[:], queue, start, to).Scan(&got[0], &got[1], &got[2], &got[3], &got[4], &got[5])
			if err != nil || got != want {
				t.Fatalf("%s got %v want %v err %v", kind, got, want, err)
			}
		}
		if kind == "completed" {
			check(from, [6]int{})
		}
		drain := func() {
			for {
				sent, err := history.RelayOne(ctx, relay, tenant, func(ctx context.Context, e history.Event) (int64, error) {
					data, err := json.Marshal(e)
					if err != nil {
						return 0, err
					}
					for range 2 {
						sequence++
						if err := history.Project(ctx, projector, e.Subject(), data, sequence); err != nil {
							return 0, err
						}
					}
					return sequence, nil
				})
				if err != nil {
					t.Fatal(err)
				}
				if !sent {
					break
				}
			}
		}
		drain()
		if kind == "completed" {
			check(from, [6]int{0, 0, 0, 1, 1, 1})
			check(at, [6]int{0, 0, 0, 0, 1, 1})
			// Fault injection stays inside rolled-back transactions on the clone.
			for _, fault := range []struct {
				sql, outcome     string
				pickup, complete int
			}{
				{"DELETE FROM v2_voice.callback_physical_pickup_evidence WHERE tenant_id=$1 AND kind='recipient_media'", "ok", 0, 0},
				{"DELETE FROM v2_voice.callback_physical_terminal_pilot_receipts WHERE tenant_id=$1", "ok", 1, 0},
				{"DELETE FROM v2_history.events WHERE tenant_id=$1 AND kind='interaction.callback_wrap_up'", "ok", 1, 0},
				{"INSERT INTO v2_history.events SELECT tenant_id,gen_random_uuid(),interaction_id,n,kind,occurred_at,digest,received_at,n FROM v2_history.events CROSS JOIN generate_series(10001,10510) n WHERE tenant_id=$1 AND kind='interaction.callback_bridged'", "ok", 1, 1},
				{"INSERT INTO v2_history.events SELECT tenant_id,gen_random_uuid(),interaction_id,n,kind,occurred_at,digest,received_at,n FROM v2_history.events CROSS JOIN generate_series(10001,10511) n WHERE tenant_id=$1 AND kind='interaction.callback_bridged'", "overflow", -1, -1},
			} {
				tx, err := owner.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = tx.ExecContext(ctx, "SET LOCAL session_replication_role=replica"); err != nil {
					t.Fatal(err)
				}
				if _, err = tx.ExecContext(ctx, fault.sql, tenant); err != nil {
					t.Fatal(err)
				}
				if _, err = tx.ExecContext(ctx, "SET LOCAL SESSION AUTHORIZATION v2_callback_lifecycle_reader"); err != nil {
					t.Fatal(err)
				}
				var outcome string
				var pickup, complete int
				err = tx.QueryRowContext(ctx, "SELECT outcome,coalesce(physical_pickups,-1),coalesce(completed_in_period,-1) FROM v2_history.count_callback_lifecycle($1,$2,$3,$4,$5)", tenant, hash[:], queue, from, to).Scan(&outcome, &pickup, &complete)
				if e := tx.Rollback(); e != nil {
					t.Fatal(e)
				}
				if err != nil || outcome != fault.outcome || pickup != fault.pickup || complete != fault.complete {
					t.Fatalf("fault %s got %s %d %d %v", fault.sql, outcome, pickup, complete, err)
				}
			}
			t.Log("missing media, terminal and wrap, 512/513 boundary verified")
		} else {
			pickup := 0
			if kind == "manual" {
				pickup = 1
			}
			check(from, [6]int{1, 1, 1, pickup, 0, 1})
			if kind == "platform_fault" {
				// Model a second attempt after resume, with its own reservation,
				// typed outcome and due record, on the same original callback.
				// This is a read-model fixture. Leave the sealed station roles
				// disabled and bypass write triggers only for its seed transaction.
				seed, err := owner.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				defer seed.Rollback()
				if _, err = seed.ExecContext(ctx, "SET LOCAL session_replication_role=replica"); err != nil {
					t.Fatal(err)
				}
				if _, err = seed.ExecContext(ctx, cloneSecondAttempt, interaction); err != nil {
					t.Fatal(err)
				}
				if err = seed.Commit(); err != nil {
					t.Fatal(err)
				}
				drain()
				check(from, [6]int{0, 2, 1, 0, 0, 1})
				var deferred int
				lifecycleFixtureScan(t, ctx, reader, "SELECT deferred FROM v2_history.count_callback_lifecycle($1,$2,$3,$4,$5)", []any{tenant, hash[:], queue, from, to}, &deferred)
				if deferred != 1 {
					t.Fatal("second attempt did not enter current Deferred")
				}
				t.Log("two attempts, one source, current Deferred verified")
			}
		}
		var n int
		lifecycleFixtureScan(t, ctx, reader, "SELECT count(*) FROM v2_history.count_callback_lifecycle($1,$2,$3,$4,$5)", []any{tenant, hash[:], empty, from, to}, &n)
		if kind != "completed" && n != 0 {
			t.Fatal("foreign queue exposed")
		}
		exec("UPDATE v2_identity.sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1", hash[:])
		lifecycleFixtureScan(t, ctx, reader, "SELECT count(*) FROM v2_history.count_callback_lifecycle($1,$2,$3,$4,$5)", []any{tenant, hash[:], queue, from, to}, &n)
		if n != 0 {
			t.Fatal("expired session exposed")
		}
		t.Log(kind, "projection and duplicate verified")
	}
	runCallbackLifecycleChrome(t, ctx, cfg, app, completedTenant, original, name, empty)
}

const cloneSecondAttempt = `
WITH next AS MATERIALIZED (
 SELECT e.*,gen_random_uuid() AS attempt,gen_random_uuid() AS request,
        e.deferred_revision+4 AS rev,e.occurred_at+interval '10 minutes' AS stamp,
        e.due_at+interval '10 minutes' AS due
 FROM v2_voice.callback_local_deferral_episodes e WHERE e.interaction_id=$1
), reservation AS (
 INSERT INTO v2_voice.callback_reservations
 SELECT (jsonb_populate_record(r,jsonb_build_object('attempt_id',n.attempt,'request_id',gen_random_uuid(),
     'offer_revision',n.rev-2,'deadline',n.stamp+interval '1 minute'))).*
 FROM next n JOIN v2_voice.callback_reservations r USING (tenant_id,attempt_id)
), fault AS (
 INSERT INTO v2_voice.callback_local_preflight_faults
 SELECT (jsonb_populate_record(f,jsonb_build_object('attempt_id',n.attempt,'request_id',n.request,
     'revision',n.rev,'occurred_at',n.stamp,'observed_at',n.stamp,'due_at',n.due,
     'platform_fault_count',2,'max_platform_faults',3))).*
 FROM next n JOIN v2_voice.callback_local_preflight_faults f USING (tenant_id,attempt_id)
), episode AS (
 INSERT INTO v2_voice.callback_local_deferral_episodes
 SELECT tenant_id,attempt,interaction_id,queue_id,binding,source_task,agent_id,source_kind,request,
        original_enqueued_at,rev,2,scheduled_seconds,stamp,due FROM next
), due AS (
 INSERT INTO v2_voice.callback_local_deferral_due SELECT due,tenant_id,interaction_id,rev FROM next
), outbox AS (
 INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
 SELECT tenant_id,interaction_id,rev,'interaction.callback_platform_fault_deferred',agent_id,stamp FROM next
)
UPDATE v2_routing.interactions i SET state='callback_deferred', revision=n.rev
FROM next n WHERE (i.tenant_id,i.id)=(n.tenant_id,n.interaction_id)`
