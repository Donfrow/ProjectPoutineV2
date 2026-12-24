//go:build linux && callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/routing"
)

// The harness executes each phase in a fresh process on the same disposable
// server. The only recovery input is a public digest of the unacknowledged event.
func TestCallbackC10HistoryRecovery(t *testing.T) {
	phase := os.Getenv("C10_PHASE")
	if phase == "" {
		t.Skip("requires disposable C10 no-answer fixture")
	}
	if phase != "loss" && phase != "recover" {
		t.Fatal("unknown phase")
	}
	ctx := t.Context()
	config, err := pgx.ParseConfig(os.Getenv("V2_CALL_LATER_CHROME_BOOTSTRAP_DSN"))
	if err != nil || config.Host != "127.0.0.1" || config.Port != 29348 || config.Database != "poutine_v2" || config.User != "v2_bootstrap" {
		t.Fatal("invalid clone target")
	}
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	var exact bool
	if err := owner.QueryRowContext(ctx, `SELECT system_identifier::text=$1 AND system_identifier<>7714077369538420775 FROM pg_control_system()`, os.Getenv("V2_NO_ANSWER_MTLS_CLONE_ID")).Scan(&exact); err != nil || !exact {
		t.Fatal("clone guard")
	}
	login := func(name string) *sql.DB { return stationServiceFixtureLogin(t, ctx, owner, config, name) }
	var tenant, queue, task, attempt, source string
	var rev int64
	var due, occurred time.Time
	lifecycleFixtureScan(t, ctx, owner, `SELECT e.tenant_id,e.queue_id,e.interaction_id,e.attempt_id,e.source_task,e.deferred_revision,e.due_at,e.occurred_at
 FROM v2_voice.callback_local_deferral_episodes e JOIN v2_voice.callback_local_no_answer_outcomes n USING(tenant_id,attempt_id,interaction_id)
 WHERE n.customer_attempt_count=1 AND e.source_kind='no_answer' AND e.deferred_revision=n.revision
 AND (SELECT count(*) FROM v2_voice.callback_local_deferral_episodes)=1`, nil, &tenant, &queue, &task, &attempt, &source, &rev, &due, &occurred)
	relay, projector := login("v2_event_relay"), login("v2_event_projector")
	lost := errors.New("ack lost after history commit")
	publish := func(sequence int64, kind string, revision int64) string {
		t.Helper()
		var digest string
		delivered, err := history.RelayOne(ctx, relay, tenant, func(ctx context.Context, event history.Event) (int64, error) {
			if event.TenantID != tenant || event.InteractionID != task || event.Kind != kind || event.Revision != revision {
				t.Fatal("unexpected event lineage")
			}
			raw, e := json.Marshal(event)
			if e != nil {
				return 0, e
			}
			digest = fmt.Sprintf("%x", sha256.Sum256(raw))
			if sequence == 2 && digest != os.Getenv("C10_ACK") {
				t.Fatal("changed event on retry")
			}
			if e = history.Project(ctx, projector, event.Subject(), raw, sequence); e != nil {
				return 0, e
			}
			if sequence == 1 {
				return 0, lost
			}
			return sequence, nil
		})
		if sequence == 1 {
			if delivered || !errors.Is(err, lost) {
				t.Fatal("did not lose acknowledgment", err)
			}
		} else if err != nil || !delivered {
			t.Fatal("missing delivery", err)
		}
		return digest
	}
	checkRows := func(eventCount, deliveryCount int) {
		t.Helper()
		var ok bool
		lifecycleFixtureScan(t, ctx, owner, `SELECT (SELECT count(*) FROM v2_history.events WHERE tenant_id=$1 AND interaction_id=$2)=$3
 AND (SELECT count(*) FROM v2_history.delivery WHERE tenant_id=$1)=$4
 AND NOT EXISTS(SELECT FROM v2_history.quarantine)
 AND (SELECT count(*) FROM v2_voice.callback_reservations WHERE tenant_id=$1 AND interaction_id=$2)=1
 AND (SELECT count(*) FROM v2_voice.callback_local_no_answer_receipts WHERE tenant_id=$1 AND attempt_id=$5)=2
 AND EXISTS(SELECT FROM v2_routing.interactions i JOIN v2_voice.callback_local_deferral_episodes e ON (i.tenant_id,i.id)=(e.tenant_id,e.interaction_id)
 WHERE i.tenant_id=$1 AND i.id=$2 AND i.assigned_agent_id IS NULL AND i.enqueued_at=e.original_enqueued_at)`, []any{tenant, task, eventCount, deliveryCount, attempt}, &ok)
		if !ok {
			t.Fatal("duplicate, missing or shifted work")
		}
	}
	if phase == "loss" {
		digest := publish(1, "interaction.callback_deferred", rev)
		checkRows(1, 0)
		t.Log("C10_ACK", digest)
		return
	}
	checkRows(1, 0)
	publish(2, "interaction.callback_deferred", rev)
	checkRows(1, 1)
	reader := login(callbackLifecycleLocalRole)
	if !validCallbackLifecycleReader(reader) {
		t.Fatal("reader role invalid")
	}
	app, _ := browserLinkFixtureApplication(t, config)
	app.callbackLifecycleLocal = true
	app.callbackLifecycleDB = reader
	api := httptest.NewTLSServer(app.routes())
	defer api.Close()
	_, reporter := lifecycleFixtureLogin(t, ctx, app, api, tenant, "reporting")
	supervisor, sc := lifecycleFixtureLogin(t, ctx, app, api, tenant, "supervisor")
	from, to := occurred.UTC().Add(-time.Minute), due.UTC().Add(3*time.Minute)
	report, supervise := lifecycleFixtureCountsPath("reporting", queue, from, to), lifecycleFixtureCountsPath("supervisor", queue, from, to)
	get := func(path string, c *http.Cookie, status int) []byte {
		t.Helper()
		return lifecycleFixtureGet(t, ctx, api, app.host, path, c, status)
	}
	get(supervise, sc, 404)
	get(report, sc, 403)
	stationServiceFixtureExec(t, ctx, owner, "INSERT INTO v2_operations.supervisor_queues(tenant_id,supervisor_id,queue_id) VALUES($1,$2,$3)", tenant, supervisor.ID, queue)
	verify := func(resumed int64) {
		t.Helper()
		for _, raw := range [][]byte{get(report, reporter, 200), get(supervise, sc, 200)} {
			var view callbackLifecycleCounts
			if json.Unmarshal(raw, &view) != nil || view.Window.DistinctSources == nil || *view.Window.DistinctSources != 1 || view.Window.Deferred != 1 || view.Window.Resumed != resumed || view.Window.VerifiedPickups != 0 || view.Window.VerifiedCompletions != 0 || view.Current.Waiting != resumed || view.Current.Deferred != 1-resumed {
				t.Fatalf("incorrect callback report: %+v", view)
			}
		}
	}
	verify(0)
	sweeper, err := routing.NewInstalledCallbackDeferralSweeper(ctx, login("v2_callback_deferral_scan_runtime"), login("v2_callback_deferral_mutate_runtime"))
	if err != nil {
		t.Fatal(err)
	}
	sweep := func(count int) {
		t.Helper()
		r, err := sweeper.SweepOnce(ctx, routing.CallbackDeferralCursor{}, 2)
		if err != nil || r.Stored != count || r.Scanned != count || len(r.Failures) > 0 {
			t.Fatalf("expected %d resumptions: %+v %v", count, r, err)
		}
	}
	sweep(0)
	if time.Until(due) > 65*time.Second || time.Until(due) <= 0 {
		t.Fatal("unexpected retry time")
	}
	time.Sleep(time.Until(due) + 200*time.Millisecond)
	sweep(1)
	sweep(0)
	publish(3, "interaction.callback_resumed", rev+1)
	checkRows(2, 2)
	verify(1)
	stationServiceFixtureExec(t, ctx, owner, "DELETE FROM v2_operations.supervisor_queues WHERE tenant_id=$1 AND supervisor_id=$2", tenant, supervisor.ID)
	get(supervise, sc, 404)
	t.Logf("C10_LINEAGE %x", sha256.Sum256([]byte(tenant+source+task+attempt)))
}
