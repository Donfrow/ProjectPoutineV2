package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/servicehealth"
)

// OPC-6, TOP-2. Only invoked in the disposable core-services namespace.
func testServiceHealth(t *testing.T, f coreFixture, srv *httptest.Server, owner, auditor, restricted string) {
	ctx := t.Context()
	client := srv.Client()
	path := func(tenant string) string { return "console/tenants/" + tenant + "/health" }
	const inspect = `{"action":"inspect"}`
	call := func(tenant, cookie, body string, status int) healthView {
		t.Helper()
		var v healthView
		coreQAResponse(t, client, coreQARequest(srv.URL, cookie, path(tenant), body), status, &v)
		if status == 200 && (v.TenantID != tenant || len(v.Services) != len(healthHosts)+len(coreRoles) || v.ObservedAt.IsZero()) {
			t.Fatal("incomplete health response")
		}
		return v
	}
	call(f.tenant, f.admin, inspect, 403)
	call(f.tenant, restricted, inspect, 403)
	call(f.tenant, owner, `{"action":"inspect","action":"restart"}`, 400)
	call(f.tenant, owner, `{"action":"inspect","host":"localhost"}`, 400)
	call(f.tenant, owner, `{"action":"restart","service":"taskrouter"}`, 422)
	req := coreQARequest(srv.URL, owner, path(f.tenant), inspect)
	req.Header.Set("Origin", "https://foreign.invalid")
	coreQAResponse(t, client, req, 403, nil)
	row := func(v healthView) healthService {
		t.Helper()
		for _, s := range v.Services {
			if s.ID == "report-exports" {
				return s
			}
		}
		t.Fatal("missing export row")
		return healthService{}
	}
	if s := row(call(f.tenant, auditor, inspect, 200)); s.Scope != "unknown" || s.Status != "unknown" {
		t.Fatal("reported a deployment without telemetry")
	}
	const gw = "2d5e073a-b23b-4058-bfab-df5b17d8c100"
	t.Setenv("V2_SERVICE_HEALTH_DB", coreFixtureDSN+"v2_health_platform_tenant")
	t.Setenv("V2_POD_UID", gw)
	t.Setenv("V2_POD_NAME", "platform-tenant-qa")
	wait, err := servicehealth.Start(ctx, "platform-tenant", []string{"report-exports", "workflow-preview"}, func(context.Context) bool { return true }, nil, nil)
	coreCheck(t, err)
	t.Cleanup(wait)
	profile := func(login string) *sql.DB {
		t.Helper()
		db, err := sql.Open("pgx", coreFixtureDSN+"v2_health_"+login)
		coreCheck(t, err)
		t.Cleanup(func() { db.Close() })
		return db
	}
	reporting := profile("reporting")
	exports := profile("report_exports")
	if _, err := reporting.ExecContext(ctx, "SELECT * FROM v2_health.requests"); err == nil {
		t.Fatal("reporter read command history")
	}
	uid := func(n int) string { return fmt.Sprintf("8e3f9b51-170d-4b2c-89fe-%012d", n) }
	beat := func(db *sql.DB, n int, boot, phase, want string) {
		t.Helper()
		var got string
		coreCheck(t, db.QueryRowContext(ctx, `SELECT v2_health.beat('report-exports',$1,$2,$3,2,true,'{}',true,$4)`, uid(n), boot, fmt.Sprintf("report-exports-%d", n), phase).Scan(&got))
		if got != want {
			t.Fatalf("phase %s expected %s got %s", phase, want, got)
		}
	}
	beat(reporting, 1, uid(11), "start", "rejected")
	body := func(i healthInstance, id string) string {
		b, err := json.Marshal(healthCommand{"restart", "report-exports", i.PodUID, i.BootID, id, "maintenance", "all-tenants"})
		coreCheck(t, err)
		return string(b)
	}
	poll := func(tenant string, done func(healthView) bool) {
		t.Helper()
		until := time.Now().Add(6 * time.Second)
		for {
			v := call(tenant, owner, inspect, 200)
			if done(v) {
				return
			}
			if time.Now().After(until) {
				t.Fatalf("timed out, export status %+v receipt %+v", row(v), v.Receipt)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	beat(exports, 1, uid(11), "start-v2", "continue")
	poll(f.tenant, func(v healthView) bool { return row(v).Scope == "shared" })
	single := row(call(f.tenant, owner, inspect, 200)).Instances[0]
	if single.CanRestart {
		t.Fatal("singleton eligible")
	}
	first := body(single, uid(21))
	call(f.tenant, owner, first, 409)
	// A fresh C8 peer alone cannot prove upgraded capacity.
	beat(exports, 2, uid(10), "start", "continue")
	call(f.tenant, owner, first, 409)
	beat(exports, 2, uid(10), "start-v2", "rejected")
	beat(exports, 2, uid(12), "start-v2", "continue")
	// A console binary cannot fall back to the legacy command function
	// during an interrupted upgrade, even via a direct authenticated POST.
	const signature = "(uuid,text,bigint,text,text,uuid,uuid,uuid,text,text)"
	_, err = f.db.ExecContext(ctx, "ALTER FUNCTION v2_health.console_v2"+signature+" RENAME TO console")
	coreCheck(t, err)
	call(f.tenant, owner, first, 503)
	_, err = f.db.ExecContext(ctx, "ALTER FUNCTION v2_health.console"+signature+" RENAME TO console_v2")
	coreCheck(t, err)
	call(f.tenant, auditor, first, 403)
	call(f.tenant, owner, strings.Replace(first, "all-tenants", "only-one", 1), 422)
	call(f.tenant, owner, strings.Replace(first, uid(11), uid(99), 1), 409)
	call(f.tenant, owner, first, 200)
	beat(exports, 1, uid(11), "pulse", "drain")
	beat(exports, 2, uid(12), "stop", "continue")
	// Advance only the disposable request clock to the end of the drain.
	advance := func(id string) {
		t.Helper()
		_, err := f.db.ExecContext(ctx, `UPDATE v2_health.requests SET changed_at=clock_timestamp()-interval '8 seconds',
		 requested_at=clock_timestamp()-interval '61 seconds' WHERE request_id=$1`, id)
		coreCheck(t, err)
	}
	advance(uid(21))
	beat(exports, 1, uid(11), "drained", "resume")
	if receipt := call(f.tenant, owner, first, 200).Receipt; receipt == nil || receipt.Status != "cancelled" {
		t.Fatal("peer loss did not cancel exit")
	}
	// The only ready sibling is still within 15 seconds, but it hasn't
	// reported since the drain started. No reused observation may grant exit.
	beat(exports, 2, uid(13), "start-v2", "continue")
	second := body(single, uid(22))
	call(f.tenant, owner, second, 200)
	beat(exports, 1, uid(11), "pulse", "drain")
	advance(uid(22))
	_, err = f.db.ExecContext(ctx, "UPDATE v2_health.instances SET last_seen=clock_timestamp()-interval '10 seconds' WHERE pod_uid=$1", uid(2))
	coreCheck(t, err)
	beat(exports, 1, uid(11), "drained", "resume")
	if receipt := call(f.tenant, owner, second, 200).Receipt; receipt == nil || receipt.Status != "cancelled" {
		t.Fatal("pre-drain peer observation allowed exit")
	}
	// Cancellation binds the actor, operation, tenant and original request.
	change := func(command, action string) string {
		return strings.Replace(command, `"action":"restart"`, `"action":"`+action+`"`, 1)
	}
	for _, running := range []bool{false, true} {
		n := 23
		if running {
			n++
		}
		beat(exports, 2, uid(13), "pulse", "continue")
		op := body(single, uid(n))
		cancel := change(op, "cancel-terminate")
		admission := call(f.tenant, owner, change(op, "terminate"), 200)
		if len(admission.Pending) != 1 || !admission.Pending[0].CanCancel || admission.Pending[0].Operation != "terminate" {
			t.Fatal("missing cancellable operation")
		}
		if running {
			beat(exports, 1, uid(11), "pulse", "drain")
		}
		call(f.tenant, auditor, cancel, 403)
		call(f.other, owner, cancel, 409)
		call(f.tenant, owner, op, 409)
		call(f.tenant, owner, change(op, "cancel-restart"), 409)
		if receipt := call(f.tenant, owner, cancel, 200).Receipt; receipt == nil || receipt.Status != "cancelled" || receipt.CanCancel {
			t.Fatal("cancellation receipt")
		}
		call(f.tenant, owner, cancel, 409)
		if running {
			beat(exports, 1, uid(11), "drained", "resume")
		} else {
			beat(exports, 1, uid(11), "pulse", "continue")
		}
		advance(uid(n))
	}
	busy := change(body(single, uid(25)), "terminate")
	call(f.tenant, owner, busy, 200)
	beat(exports, 1, uid(11), "pulse", "drain")
	advance(uid(25))
	beat(exports, 2, uid(13), "pulse", "continue")
	beat(exports, 1, uid(11), "busy", "resume")
	if v := call(f.tenant, owner, busy, 200); v.Receipt == nil || v.Receipt.Status != "cancelled" {
		t.Fatal("terminated while busy")
	}
	// Race the final heartbeat against the exact cancellation. Only one
	// may win. Simulate a lost final reply by leaving the old boot alive.
	racing := body(single, uid(26))
	call(f.tenant, owner, change(racing, "terminate"), 200)
	beat(exports, 1, uid(11), "pulse", "drain")
	advance(uid(26))
	beat(exports, 2, uid(13), "pulse", "continue")
	cancelResult := make(chan int, 1)
	go func() {
		resp, err := client.Do(coreQARequest(srv.URL, owner, path(f.tenant), change(racing, "cancel-terminate")))
		if err != nil {
			cancelResult <- 0
			return
		}
		resp.Body.Close()
		cancelResult <- resp.StatusCode
	}()
	var grant string
	coreCheck(t, exports.QueryRowContext(ctx, `SELECT v2_health.beat('report-exports',$1,$2,'report-exports-1',2,true,'{}',true,'drained')`, uid(1), uid(11)).Scan(&grant))
	code := <-cancelResult
	if !(code == 200 && grant == "resume" || code == 409 && grant == "terminate") {
		t.Fatalf("inconsistent cancellation %d and grant %s", code, grant)
	}
	beat(exports, 1, uid(11), "pulse", "continue")
	wantState := "cancelled"
	if grant == "terminate" {
		wantState = "unconfirmed"
	}
	if receipt := call(f.tenant, owner, change(racing, "terminate"), 200).Receipt; receipt == nil || receipt.Status != wantState {
		t.Fatal("racing receipt was replayed")
	}
	beat(exports, 1, uid(11), "stop", "continue")
	beat(exports, 2, uid(13), "stop", "continue")
	// Launch two real HTTPS processes with distinct pod identities and actual
	// reporter logins. The test supplies only the supervisor's relaunch step.
	dirs := coreTestPKI(t, []string{"report-exports", "workflow-preview"})
	launch := func(mode string, n int) <-chan error {
		t.Helper()
		cmd := exec.CommandContext(ctx, "/tmp/platform")
		cmd.Env = []string{"PLATFORM_MODE=" + mode, "CORE_TLS_DIR=" + dirs[mode], fmt.Sprintf("CORE_ADDR=127.0.0.1:%d", 19530+n),
			"CORE_SESSION_DB=" + coreFixtureDSN + "v2_core_session",
			"V2_SERVICE_HEALTH_DB=" + coreFixtureDSN + "v2_health_" + strings.ReplaceAll(mode, "-", "_"), "V2_POD_UID=" + uid(n), fmt.Sprintf("V2_POD_NAME=%s-%d", mode, n), "V2_HEALTH_SUPERVISED=true"}
		if mode != "workflow-preview" {
			cmd.Env = append(cmd.Env, "CORE_DB="+coreFixtureDSN+coreRoles[mode])
		}
		cmd.Stderr = os.Stderr
		coreCheck(t, cmd.Start())
		done := make(chan error, 1)
		go func() { done <- cmd.Wait(); close(done) }()
		t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
		return done
	}
	done := []<-chan error{launch("report-exports", 1), launch("report-exports", 2)}
	var targets []healthInstance
	poll(f.tenant, func(v healthView) bool {
		s := row(v)
		targets = s.Instances
		return len(targets) == 2 && s.Status == "ready" && targets[0].CanRestart && targets[1].CanRestart
	})
	for _, i := range row(call(f.tenant, auditor, inspect, 200)).Instances {
		if i.CanRestart || i.PID <= 0 || !ids(i.BootID) {
			t.Fatal("wrong identity or auditor controls")
		}
	}
	tenants := []string{f.tenant, f.other}
	commands := []string{body(targets[0], uid(31)), body(targets[1], uid(32))}
	replies := make(chan int, 2)
	for n := range tenants {
		go func() {
			r, err := client.Do(coreQARequest(srv.URL, owner, path(tenants[n]), commands[n]))
			if err != nil {
				replies <- 0
				return
			}
			r.Body.Close()
			replies <- r.StatusCode*10 + n
		}()
	}
	a, b := <-replies, <-replies
	if a > b {
		a, b = b, a
	}
	if a/10 != 200 || b/10 != 409 {
		t.Fatalf("cross-tenant race %d %d", a, b)
	}
	winner := a % 10
	tenant, other, command := tenants[winner], tenants[1-winner], commands[winner]
	call(other, owner, command, 409)
	call(tenant, owner, strings.Replace(command, "maintenance", "recovery", 1), 409)
	call(tenant, owner, command, 200)
	poll(tenant, func(v healthView) bool {
		return v.Receipt != nil && v.Receipt.Status == "draining" && row(v).Status == "degraded"
	})
	select {
	case err := <-done[winner]:
		coreCheck(t, err)
	case <-done[1-winner]:
		t.Fatal("wrong pod terminated")
	case <-time.After(14 * time.Second):
		t.Fatal("no graceful exit")
	}
	launch("report-exports", winner+1)
	poll(tenant, func(v healthView) bool {
		return v.Receipt != nil && v.Receipt.Status == "recovered" && row(v).Status == "ready"
	})
	v := call(tenant, owner, command, 200)
	if v.Receipt == nil || v.Receipt.Status != "recovered" || row(v).Instances[winner].BootID == targets[winner].BootID ||
		row(v).Instances[1-winner].BootID != targets[1-winner].BootID || row(v).Instances[winner].CanRestart {
		t.Fatal("recovery or cooldown not honored")
	}
	beat(exports, winner+1, targets[winner].BootID, "start-v2", "rejected")
	for _, ev := range call(other, auditor, inspect, 200).Events {
		if ev.RequestID == uid(31+winner) {
			t.Fatal("another tenant's restart history leaked")
		}
	}
	var count int
	coreCheck(t, f.db.QueryRowContext(ctx, "SELECT count(*) FROM v2_identity.console_audit WHERE tenant_id=$1 AND action LIKE 'health.%' AND target LIKE $2", tenant, "%/"+uid(31+winner)+"/maintenance").Scan(&count))
	if count != 4 {
		t.Fatalf("wanted exactly four audited restart transitions, got %d", count)
	}
	for _, cookie := range []string{restricted, auditor} {
		var audit json.RawMessage
		coreQAResponse(t, client, coreQARequest(srv.URL, cookie, "console/activity/audit", ""), 200, &audit)
		if strings.Contains(string(audit), uid(31+winner)) != (cookie == auditor) {
			t.Fatal("audit history access differs from service health")
		}
	}
	// Test termination on a different profile over the same real Linux
	// supervisor protocol. Replacement is evidence of the original boot ending.
	const preview = "workflow-preview"
	stopped, peer := launch(preview, 3), launch(preview, 4)
	previews := func(v healthView) []healthInstance {
		for _, s := range v.Services {
			if s.ID == preview {
				return s.Instances
			}
		}
		return nil
	}
	var before []healthInstance
	poll(tenant, func(v healthView) bool {
		before = previews(v)
		return len(before) == 2 && before[0].CanTerminate && before[1].CanTerminate
	})
	request := strings.Replace(body(before[0], uid(50)), "report-exports", preview, 1)
	terminate := change(request, "terminate")
	call(tenant, auditor, terminate, 403)
	call(tenant, owner, terminate, 200)
	call(tenant, owner, request, 409)
	poll(tenant, func(v healthView) bool {
		return v.Receipt != nil && v.Receipt.Operation == "terminate" && v.Receipt.Status == "draining"
	})
	select {
	case err := <-stopped:
		coreCheck(t, err)
	case <-peer:
		t.Fatal("terminated peer instead of selected instance")
	case <-time.After(14 * time.Second):
		t.Fatal("termination timed out")
	}
	call(tenant, owner, change(request, "cancel-terminate"), 409)
	if result := call(tenant, owner, terminate, 200); result.Receipt == nil || result.Receipt.Status != "terminating" {
		t.Fatal("claimed termination before new boot")
	}
	launch(preview, 3)
	poll(tenant, func(v healthView) bool {
		p := previews(v)
		return v.Receipt != nil && v.Receipt.Status == "terminated" && len(p) == 2 && p[0].Ready && p[0].BootID != before[0].BootID && p[1].BootID == before[1].BootID
	})
	t.Log("OPC-6 Linux workflow preview termination, legacy exclusion, cancellation and busy refusal passed")
	// Withdraw the owner after request acceptance. The reporter must
	// cancel before exit even though the request itself was valid.
	advance(uid(31 + winner))
	call(tenant, owner, body(row(v).Instances[winner], uid(40)), 200)
	_, err = f.db.ExecContext(ctx, "UPDATE v2_identity.system_accounts SET enabled=false,revision=revision+1 WHERE username='owner'")
	coreCheck(t, err)
	call(tenant, owner, inspect, 401)
	until := time.Now().Add(14 * time.Second)
	for {
		v := call(tenant, auditor, inspect, 200)
		if v.Receipt != nil && v.Receipt.RequestID == uid(40) && v.Receipt.Status == "cancelled" && row(v).Status == "ready" {
			break
		}
		if time.Now().After(until) {
			t.Fatal("revoked owner could still dispatch a restart")
		}
		time.Sleep(150 * time.Millisecond)
	}
	t.Log("OPC-6 TOP-2 service health role isolation, lost peer, cross-tenant serialization, process exit, recovery, boot fencing and audit passed")
}
