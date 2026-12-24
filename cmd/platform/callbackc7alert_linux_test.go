//go:build linux && callbackstationqa

package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/callbacknotification"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

// The caller has already verified the disposable bootstrap database. Only the
// seed and assertions use owner access. The worker uses the routing login.
func runC7Alert(t *testing.T, ctx context.Context, owner, routingDB *sql.DB, tenant string) {
	t.Helper()
	var empty bool
	if !voicewire.IsUUID(tenant) || tenant != os.Getenv("V2_CALLBACK_ENROLLMENT_TENANT") || os.Getenv("V2_CALLBACK_ALERTS") != "true" {
		t.Fatal("C7 alert requires the synthetic bootstrap tenant and enabled alerts")
	}
	if err := owner.QueryRowContext(ctx, `SELECT current_user='v2_bootstrap' AND NOT EXISTS(SELECT FROM v2_identity.tenants)`).Scan(&empty); err != nil || !empty {
		t.Fatal("C7 alert requires an empty disposable database", err)
	}
	var login string
	if err := routingDB.QueryRowContext(ctx, "SELECT current_user").Scan(&login); err != nil || login != "v2_routing" {
		t.Fatal("C7 requires the routing login", err)
	}
	id := func() string {
		t.Helper()
		var value string
		if err := owner.QueryRowContext(ctx, "SELECT gen_random_uuid()").Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	seed := func(query string, args ...any) {
		t.Helper()
		res, err := owner.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		if n, e := res.RowsAffected(); e != nil || n != 1 {
			t.Fatalf("expected one C7 seed row, got %d (%v)", n, e)
		}
	}
	author, queue, binding, flow, alert, schedule := id(), id(), id(), id(), id(), id()
	observation, call, source, task, request := id(), id(), id(), id(), id()
	seed(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES($1,$2,'C7 alert QA',decode('00','hex'))`, tenant, "callback332-"+strings.ReplaceAll(tenant, "-", "")[:20])
	seed(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
 VALUES($1,$2,'c7@example.invalid','C7 QA','admin',decode('00','hex'),decode('00','hex'))`, tenant, author)
	seed(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES($1,$2,'C7 QA')`, tenant, queue)
	// Position alerts require an online queue member. Keep that agent unavailable
	// so that the booking cannot be assigned during the bootstrap rehearsal.
	agent := id()
	seed(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
 VALUES($1,$2,'agent@example.invalid','C7 Agent','agent',decode('00','hex'),decode('00','hex'))`, tenant, agent)
	seed(`INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id) VALUES($1,$2,$3)`, tenant, queue, agent)
	seed(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
 VALUES($1,$2,sha256(uuid_send(gen_random_uuid())),now()+interval '2 minutes')`, tenant, agent)
	seed(`INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers)
 VALUES($1,$2,$3,true,true,true,true)`, tenant, queue, binding)
	publish := func(workflow, channel, role, graph string) {
		seed(`INSERT INTO v2_workflow.workflows(tenant_id,id,name,channel,role,head,active) VALUES($1,$2,$3,$4,$5,1,1)`, tenant, workflow, "C7 "+channel, channel, role)
		seed(`INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id)
 VALUES($1,$2,1,encode(sha256($3::bytea),'hex'),$3,$4)`, tenant, workflow, []byte(graph), author)
		seed(`INSERT INTO v2_workflow.publications(tenant_id,workflow_id,number,previous,author_id) VALUES($1,$2,1,0,$3)`, tenant, workflow, author)
	}
	publish(flow, "voice", "standard", `{"channel":"voice"}`)
	publish(alert, "digital", "callbackAlert", fmt.Sprintf(`{"revision":"r1","channel":"digital","role":"callbackAlert","nodes":[
 {"id":"start","kind":"start","config":{"scheduleId":"%s"},"exits":{"next":"mark"}},
 {"id":"mark","kind":"setVariable","config":{"variable":"alerted","value":true},"exits":{"next":"end"}},
 {"id":"end","kind":"disconnect"}]}`, schedule))
	seed(`INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
 SELECT tenant_id,$2,$3,workflow_id,number,digest,snapshot,true,true FROM v2_workflow.revisions WHERE tenant_id=$1 AND workflow_id=$4 AND number=1`, tenant, binding, queue, flow)
	now := time.Now().UTC()
	rule := callbackAlertRule{Binding: binding, Workflow: alert, Revision: 1, Trigger: "position", Threshold: 1, Enabled: true, Opens: now.Add(-time.Hour), Closes: now.Add(time.Hour)}
	saved, err := routing.InTenant(ctx, routingDB, tenant, func(tx *sql.Tx) (callbackAlertRule, error) {
		return saveCallbackAlert(ctx, tx, identity.Session{TenantID: tenant, UserID: author, Role: "admin"}, rule)
	})
	if err != nil || saved.Version != 1 {
		t.Fatal("save C7 alert", err)
	}
	seed(`INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES($1,$2,$3,$4,now()-interval '1 minute')`, tenant, binding, queue, observation)
	seed(`INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
 VALUES($1,$2,$3,$4,$5,'parked',now()+interval '20 seconds',gen_random_uuid(),gen_random_uuid())`, tenant, binding, queue, call, observation)
	seed(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject,voice_deadline,state)
 SELECT tenant_id,queue_id,$2,'voice:'||id::text,'Local voice call',deadline,'callback_converted' FROM v2_voice.calls WHERE id=$1`, call, source)
	seed(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id)
 VALUES($1,$2,$3,$4,'Local queue callback','callback_waiting','callback',$5)`, tenant, queue, task, "callback:"+request, source)
	_, err = routing.InTenant(ctx, routingDB, tenant, func(tx *sql.Tx) (sql.Result, error) {
		if _, e := tx.ExecContext(ctx, `INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at,booked_for)
 VALUES($1,$2,$3,$4,$5,$6,$7,'local_fixture',now()-interval '5 seconds',now()-interval '3 seconds',now()-interval '1 second')`, tenant, request, call, binding, queue, source, task); e != nil {
			return nil, e
		}
		return tx.ExecContext(ctx, `INSERT INTO v2_workflow.callback_variables(tenant_id,task_id,variables) VALUES($1,$2,'{"keep":7}')`, tenant, task)
	})
	if err != nil {
		t.Fatal("C7 conversion", err)
	}
	const outcome = `SELECT count(*),coalesce(max(f.intent::text),'') FROM v2_workflow.alert_fires f
 JOIN v2_voice.callback_requests q ON q.tenant_id=f.tenant_id AND q.callback_task=f.task_id
 JOIN v2_workflow.callback_variables v ON v.tenant_id=f.tenant_id AND v.task_id=f.task_id
 WHERE f.tenant_id=$1 AND f.task_id=$2 AND f.completed_at IS NOT NULL AND q.booking_admitted_at>=q.booked_for AND v.variables='{"keep":7,"alerted":true}'::jsonb`
	var n int
	var intent string
	loop, stop := context.WithTimeout(ctx, 10*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); runCallbackAlerts(loop, routingDB) }()
	defer func() { stop(); <-done }()
	for {
		if err = owner.QueryRowContext(loop, outcome, tenant, task).Scan(&n, &intent); err != nil {
			var status string
			e := owner.QueryRowContext(ctx, `SELECT concat_ws('/',q.booking_admitted_at IS NOT NULL,q.variables_saved,
			(SELECT count(*) FROM v2_workflow.alert_watches),(SELECT count(*) FROM v2_workflow.alert_fires),
			(SELECT count(*) FROM v2_workflow.alert_fires WHERE completed_at IS NOT NULL),
			(SELECT count(*) FROM v2_workflow.callback_due_tenants(NULL))) FROM v2_voice.callback_requests q WHERE q.tenant_id=$1`, tenant).Scan(&status)
			t.Fatal("C7 admission/variables/watches/fires/completed/due", status, e)
		}
		if n > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	stop()
	<-done
	if n != 1 || intent == "" {
		t.Fatal("C7 alert did not complete exactly once")
	}
	seed(`UPDATE v2_workflow.alert_watches SET next_check=now() WHERE tenant_id=$1 AND task_id=$2 AND lease IS NULL`, tenant, task)
	worker := callbacknotification.Worker{DB: routingDB, Position: routing.QueuePositionTx}
	if count, e := worker.Sweep(ctx, tenant, 1); e != nil || count != 1 {
		t.Fatal("C7 replay sweep", count, e)
	}
	var replay string
	if err = owner.QueryRowContext(ctx, outcome, tenant, task).Scan(&n, &replay); err != nil || n != 1 || replay != intent {
		t.Fatal("C7 replay changed the result", err)
	}
	if err = owner.QueryRowContext(ctx, "SELECT count(*) FROM v2_workflow.alert_fires WHERE tenant_id=$1", tenant).Scan(&n); err != nil || n != 1 {
		t.Fatal("C7 duplicate alert", err)
	}
	t.Log("C7 routing login admitted one due booking, completed one position alert and preserved its receipt on replay")
}
