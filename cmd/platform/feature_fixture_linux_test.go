package main

import (
	"database/sql"
	"net/http"
	"testing"
)

type coreFixture struct {
	boss, base                                         string
	client                                             *http.Client
	admin, foreign, member, tenant, other, task, queue string
	db                                                 *sql.DB
	call                                               func(cookie, path, body string, status int, result any) http.Header
}

// Keep lifecycle changes inside the fixture transaction. Live workloads
// must still see the original tenant and account state after this check.
func testServicePurge(t *testing.T, f coreFixture) {
	t.Helper()
	ctx := t.Context()
	tx, err := f.db.BeginTx(ctx, nil)
	coreCheck(t, err)
	defer tx.Rollback()
	exec := func(q string, args ...any) { t.Helper(); _, err := tx.ExecContext(ctx, q, args...); coreCheck(t, err) }
	tables := []string{"v2_workflow.rehearsals", "v2_workflow.rehearsal_steps", "v2_workflow.rehearsal_cues", "v2_routing.campaign_versions", "v2_identity.campaign_tag_grants"}
	check := func(want bool) {
		t.Helper()
		for _, table := range tables {
			var present bool
			coreCheck(t, tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM "+table+" WHERE tenant_id=$1)", f.tenant).Scan(&present))
			if present != want {
				t.Fatalf("unexpected contents of %s during tenant purge", table)
			}
		}
	}
	check(true)
	for _, state := range []string{"active", "wrong tenant", "suspended"} {
		scope := f.tenant
		if state == "wrong tenant" {
			exec("UPDATE v2_identity.tenants SET active=false WHERE id=$1", f.tenant)
			scope = f.other
		}
		exec("SELECT set_config('app.current_tenant',$1,true)", scope)
		for _, q := range []string{"SELECT v2_workflow.purge_rehearsals($1)", "SELECT v2_routing.purge_campaigns($1)"} {
			if state == "suspended" {
				exec(q, f.tenant)
				continue
			}
			exec("SAVEPOINT guarded")
			if _, err := tx.ExecContext(ctx, q, f.tenant); err == nil {
				t.Fatalf("%s bypassed %s guard", q, state)
			}
			exec("ROLLBACK TO SAVEPOINT guarded")
		}
		if state != "suspended" {
			check(true)
		}
	}
	check(false)
	t.Log("INV-5 campaign and IVR ownership, suspension and purge guards passed")
}
