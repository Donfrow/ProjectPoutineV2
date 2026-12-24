package routing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	alert "projectpoutinev2/internal/callbacknotification"
	qp "projectpoutinev2/internal/queueposition"
)

func TestCallbackNextAlertsPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "ppv2_offer_qa_next" {
		t.Fatal("wrong fixture database")
	}
	db := stdlib.OpenDB(*config)
	t.Cleanup(func() { db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	if tenant := os.Getenv("V2_ALERT_CRASH_CHILD"); tenant != "" {
		worker := alert.Worker{DB: db, Position: QueuePositionTx}
		_, err = worker.Sweep(ctx, tenant, 1)
		t.Fatal("child passed the crash barrier", err)
	}
	f := newCallbackOfferFixture(t, ctx, db, true, true, false)
	f.exec(t, `INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES ($1,$2,decode('ab','hex'),now()+interval '1 hour')`, f.tenant, f.agent)
	var schedule string
	f.scan(t, `INSERT INTO v2_workflow.alert_hours VALUES($1,gen_random_uuid(),1,now()-interval '1 hour',now()+interval '1 hour',false) RETURNING id`, []any{f.tenant}, &schedule)
	for _, trigger := range []string{"position", "estimated_wait"} {
		var id string
		f.scan(t, `INSERT INTO v2_workflow.workflows(tenant_id,name,channel,role,head,active)
 VALUES($1,$2,'digital','callbackAlert',1,1) RETURNING id`, []any{f.tenant, trigger}, &id)
		graph := fmt.Sprintf(`{"revision":"r1","channel":"digital","role":"callbackAlert","nodes":[
 {"id":"a","kind":"start","config":{"scheduleId":"%s"},"exits":{"next":"b"}},
 {"id":"b","kind":"setVariable","config":{"variable":"%s","value":true},"exits":{"next":"c"}},
 {"id":"c","kind":"disconnect"}]}`, schedule, trigger)
		f.exec(t, `INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id)
 VALUES($1,$2,1,encode(sha256($3::bytea),'hex'),$3,$4)`, f.tenant, id, []byte(graph), f.agent)
		f.exec(t, `INSERT INTO v2_workflow.publications(tenant_id,workflow_id,number,previous,author_id)
 VALUES($1,$2,1,0,$3)`, f.tenant, id, f.agent)
		f.exec(t, `INSERT INTO v2_workflow.alert_rules(tenant_id,binding,trigger_kind,threshold,threshold_variable,workflow_id,revision,schedule_id,schedule_revision,enabled)
 VALUES($1,$2,$3,CASE WHEN $3='position' THEN 4 ELSE 1 END,CASE WHEN $3='position' THEN 'limit' END,$4,1,$5,1,true)`, f.tenant, f.binding, trigger, id, schedule)
	}
	// A real conversion write under the routing role enrolls both rules in one watch.
	f.exec(t, "DELETE FROM v2_voice.callback_requests WHERE tenant_id=$1", f.tenant)
	_, err = InTenant(ctx, db, f.tenant, func(tx *sql.Tx) (int, error) {
		if _, e := tx.ExecContext(ctx, "SET LOCAL ROLE v2_routing"); e != nil {
			return 0, e
		}
		_, e := tx.ExecContext(ctx, `INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at,booked_for)
 VALUES($1,$2,$3,$4,$5,$6,$7,'local_fixture',now()-interval '2s',now()-interval '1s',now())`, f.tenant, f.request, f.call, f.binding, f.queue, f.source, f.callback)
		if e != nil {
			return 0, e
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO v2_workflow.callback_variables(tenant_id,task_id,variables)
 VALUES($1,$2,'{"limit":3,"preserve":7,"secret":{"secure":true,"kind":"token"}}')`, f.tenant, f.callback)
		return 0, e
	})
	if err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
 SELECT tenant_id,binding,queue_id,gen_random_uuid(),observation,'parked',clock_timestamp()+interval '20 seconds',gen_random_uuid(),gen_random_uuid()
 FROM v2_voice.calls CROSS JOIN generate_series(1,6) WHERE id=$1`, f.call)
	f.exec(t, `WITH samples AS (
 INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,voice_deadline,voice_can_answer,assigned_agent_id,state,revision)
 SELECT $1,$2,'voice:'||id,'Local voice call',deadline,true,$3,'completed',4 FROM v2_voice.calls WHERE tenant_id=$1 AND state='parked'
 RETURNING tenant_id,id,assigned_agent_id)
 INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
 SELECT tenant_id,id,n,k,assigned_agent_id,now()-age FROM samples CROSS JOIN
 (VALUES(2,'interaction.voice_bridged',interval '2 minutes'),(4,'interaction.completed',interval '1 minute')) v(n,k,age)`, f.tenant, f.queue, f.agent)
	var reads atomic.Int32
	wantPosition := 1
	worker := alert.Worker{DB: db, Position: func(c context.Context, tx *sql.Tx, r qp.Request) (qp.Result, error) {
		reads.Add(1)
		p, e := QueuePositionTx(c, tx, r)
		if e == nil && (p.State != qp.Pending || p.Position != wantPosition || p.Wait == nil || !p.Wait.Available) {
			return p, fmt.Errorf("incomplete position %+v wait %+v", p, p.Wait)
		}
		return p, e
	}}
	sweep := func() {
		t.Helper()
		n, e := worker.Sweep(ctx, f.tenant, 1)
		if e != nil || n != 1 {
			t.Fatalf("sweep=%d: %v", n, e)
		}
	}
	due := func() {
		f.exec(t, `UPDATE v2_workflow.alert_watches SET next_check=now(),lease_until=CASE WHEN lease IS NOT NULL THEN now()-interval '1s' END WHERE tenant_id=$1`, f.tenant)
	}
	assertCount := func(want int) {
		t.Helper()
		var n int
		f.scan(t, "SELECT count(*) FROM v2_workflow.alert_fires WHERE tenant_id=$1", []any{f.tenant}, &n)
		if n != want {
			t.Fatalf("got %d fires, want %d", n, want)
		}
	}
	if n, e := worker.Sweep(ctx, f.agent, 1); e != nil || n != 0 {
		t.Fatal("foreign claim", n, e)
	}
	sweep()
	assertCount(0)
	if reads.Load() != 0 {
		t.Fatal("unadmitted booking reached position read")
	}
	if n, e := InTenant(ctx, db, f.tenant, func(tx *sql.Tx) (int64, error) { return AdmitDueBookings(ctx, tx, f.tenant) }); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	due()
	sweep()
	assertCount(0)
	f.exec(t, "UPDATE v2_workflow.alert_hours SET enabled=true WHERE tenant_id=$1", f.tenant)
	f.exec(t, `INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,enqueued_at)
	 SELECT $1,$2,'ahead-'||n,'Earlier work',now()-interval '2 min' FROM generate_series(1,3)n`, f.tenant, f.queue)
	wantPosition = 4
	due()
	sweep()
	assertCount(0)
	f.exec(t, `UPDATE v2_workflow.callback_variables SET variables=variables||'{"limit":4}' WHERE tenant_id=$1`, f.tenant)
	due()
	sweep()
	assertCount(0)
	t.Log("raising an unfired threshold from 3 to 4 did not alert at position 4")
	f.exec(t, `DELETE FROM v2_routing.interactions WHERE tenant_id=$1 AND external_id LIKE 'ahead-%'`, f.tenant)
	wantPosition = 1
	due()
	reads.Store(0)
	results := make(chan error, 2)
	for range 2 {
		go func() { _, e := worker.Sweep(ctx, f.tenant, 1); results <- e }()
	}
	for range 2 {
		if e := <-results; e != nil {
			var pg interface{ SQLState() string }
			if !errors.As(e, &pg) || pg.SQLState() != "40001" {
				t.Fatal(e)
			}
		}
	}
	if reads.Load() != 1 {
		t.Fatal("two rules must share one position read", reads.Load())
	}
	assertCount(2)
	var merged bool
	f.scan(t, `SELECT variables @> '{"limit":4,"position":true,"estimated_wait":true,"preserve":7,"secret":{"secure":true,"kind":"token"}}'
 FROM v2_workflow.callback_variables WHERE tenant_id=$1`, []any{f.tenant}, &merged)
	if !merged {
		t.Fatal("lost private changes")
	}
	for i, limit := range []int{3, 4, 2, 3} {
		f.exec(t, `UPDATE v2_workflow.callback_variables SET variables=jsonb_set(variables,'{limit}',to_jsonb($2::int)) WHERE tenant_id=$1`, f.tenant, limit)
		due()
		sweep()
		assertCount([]int{2, 2, 3, 3}[i])
	}
	// Stop an actual child after marking, before completion and private delta commit.
	f.exec(t, `UPDATE v2_workflow.callback_variables SET variables=(variables-'position') || '{"limit":1}' WHERE tenant_id=$1`, f.tenant)
	f.exec(t, `CREATE FUNCTION v2_workflow.crash_barrier() RETURNS trigger LANGUAGE plpgsql AS $$
 BEGIN PERFORM pg_sleep(8); RETURN NEW; END $$;
 CREATE TRIGGER crash_barrier BEFORE UPDATE ON v2_workflow.alert_fires FOR EACH ROW EXECUTE FUNCTION v2_workflow.crash_barrier()`)
	due()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCallbackNextAlertsPostgres$")
	child.Env = append(os.Environ(), "V2_ALERT_CRASH_CHILD="+f.tenant)
	child.Stderr = os.Stderr
	child.Stdout = os.Stdout
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	for {
		var blocked bool
		f.scan(t, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE wait_event='PgSleep' AND query LIKE 'UPDATE v2_workflow.alert_fires%')`, nil, &blocked)
		if blocked {
			break
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err = child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if child.Wait() == nil {
		t.Fatal("child was not interrupted")
	}
	f.exec(t, "DROP TRIGGER crash_barrier ON v2_workflow.alert_fires; DROP FUNCTION v2_workflow.crash_barrier()")
	if n, e := worker.Sweep(ctx, f.tenant, 1); e != nil || n != 0 {
		t.Fatal("lease stolen", n, e)
	}
	assertCount(3)
	f.scan(t, `SELECT NOT (variables ? 'position') FROM v2_workflow.callback_variables WHERE tenant_id=$1`, []any{f.tenant}, &merged)
	if !merged {
		t.Fatal("crashed delta was committed")
	}
	due()
	sweep()
	assertCount(4)
	var incomplete int
	f.scan(t, "SELECT count(*) FROM v2_workflow.alert_fires WHERE tenant_id=$1 AND completed_at IS NULL", []any{f.tenant}, &incomplete)
	if incomplete != 0 {
		t.Fatal("restart left an incomplete mark")
	}
	f.scan(t, `SELECT variables @> '{"position":true}' FROM v2_workflow.callback_variables WHERE tenant_id=$1`, []any{f.tenant}, &merged)
	if !merged {
		t.Fatal("restart lost private delta")
	}
	// Simulate the state left by an older worker that committed only its mark.
	f.exec(t, `UPDATE v2_workflow.alert_fires SET completed_at=NULL WHERE tenant_id=$1 AND threshold=1 AND rule_id IN (SELECT id FROM v2_workflow.alert_rules WHERE tenant_id=$1 AND trigger_kind='position')`, f.tenant)
	f.exec(t, `UPDATE v2_workflow.callback_variables SET variables=variables-'position' WHERE tenant_id=$1`, f.tenant)
	due()
	sweep()
	assertCount(4)
	f.scan(t, `SELECT count(*) FROM v2_workflow.alert_fires WHERE tenant_id=$1 AND completed_at IS NULL`, []any{f.tenant}, &incomplete)
	f.scan(t, `SELECT NOT (variables ? 'position') FROM v2_workflow.callback_variables WHERE tenant_id=$1`, []any{f.tenant}, &merged)
	if incomplete != 1 || !merged {
		t.Fatal("replayed legacy ambiguous mark")
	}
	t.Log("interrupted transaction rolled back, restart recovered once, legacy incomplete mark stayed spent")
	f.exec(t, `INSERT INTO v2_voice.callback_local_deferral_policy(tenant_id,queue_id,binding) VALUES($1,$2,$3)`, f.tenant, f.queue, f.binding)
	resume := func(kind string, revision int) {
		t.Helper()
		var attempt string
		f.scan(t, `INSERT INTO v2_voice.callback_reservations(tenant_id,interaction_id,binding,queue_id,agent_id,offer_revision,request_id,session_hash,deadline,state)
		 VALUES($1,$2,$3,$4,$5,$6,gen_random_uuid(),decode(repeat('cd',32),'hex'),now()-interval '1 minute',$7) RETURNING attempt_id`,
			[]any{f.tenant, f.callback, f.binding, f.queue, f.agent, revision - 1, kind + "_deferred"}, &attempt)
		f.exec(t, `INSERT INTO v2_voice.callback_local_deferral_episodes
		 SELECT tenant_id,$2,id,queue_id,$3,callback_source_id,$4,$5,gen_random_uuid(),enqueued_at,$6,1,60,
		 now()-interval '61 seconds',now()-interval '1 second' FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$7`,
			f.tenant, attempt, f.binding, f.agent, kind, revision, f.callback)
		f.exec(t, `INSERT INTO v2_voice.callback_local_deferral_transitions
		 SELECT tenant_id,interaction_id,deferred_revision,due_at,'resume',now(),60 FROM v2_voice.callback_local_deferral_episodes WHERE tenant_id=$1 AND attempt_id=$2`, f.tenant, attempt)
		f.exec(t, `UPDATE v2_routing.interactions SET revision=$3 WHERE tenant_id=$1 AND id=$2`, f.tenant, f.callback, revision+1)
		due()
	}
	resume("platform_fault", 5)
	sweep()
	assertCount(4)
	resume("no_answer", 9)
	sweep()
	assertCount(4)
	// First sandbox attempts to overwrite a secure marker. The independent
	// wait alert still runs, and the prior position marker stays private.
	f.exec(t, `UPDATE v2_workflow.callback_variables SET variables=(variables-'estimated_wait')||'{"position":{"secure":true,"kind":"token"}}' WHERE tenant_id=$1`, f.tenant)
	resume("manual", 13)
	if _, e := worker.Sweep(ctx, f.tenant, 1); e == nil {
		t.Fatal("secure overwrite accepted")
	}
	assertCount(5)
	f.scan(t, `SELECT variables @> '{"position":{"secure":true},"estimated_wait":true}' FROM v2_workflow.callback_variables WHERE tenant_id=$1`, []any{f.tenant}, &merged)
	if !merged {
		t.Fatal("a failed alert suppressed the second rule")
	}
	t.Log("only manual resume opened another episode, independent wait delta survived denied secure write")
	f.exec(t, `UPDATE v2_routing.interactions SET state='callback_completed',assigned_agent_id=$2,revision=revision+1 WHERE tenant_id=$1 AND id=$3`, f.tenant, f.agent, f.callback)
	due()
	sweep()
	if n, e := worker.Sweep(ctx, f.tenant, 1); e != nil || n != 0 {
		t.Fatal("terminal watch retained", n, e)
	}
}
