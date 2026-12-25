package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

// ILG-6, ILG-9, ILG-11. The test uses the real tenant gateway. Only the
// disposable bootstrap connection can change the independent log grant.
func testInteractionLog(t *testing.T, f coreFixture) {
	t.Helper()
	exec := func(stmt string, args ...any) {
		t.Helper()
		_, err := f.db.ExecContext(t.Context(), stmt, args...)
		coreCheck(t, err)
	}
	count := func(stmt string, tenant string, want int) {
		t.Helper()
		var n int
		coreCheck(t, f.db.QueryRowContext(t.Context(), stmt, tenant).Scan(&n))
		if n != want {
			t.Fatalf("interaction log count %d, expected %d", n, want)
		}
	}
	access := func(tenant string, enabled bool) {
		t.Helper()
		exec(`SELECT v2_interaction_log.set_access($1,id,$2)
			FROM v2_identity.users WHERE tenant_id=$1 AND role='admin'`, tenant, enabled)
	}
	path := "admin/interaction-log/" + f.task
	f.call(f.member, path, "", 403, nil)
	f.call(f.admin, path, "", 403, nil)
	access(f.tenant, true)
	access(f.other, true)
	f.call(f.foreign, path, "", 404, nil)
	f.call(f.admin, "admin/interaction-log/not-an-id", "", 404, nil)
	var first, again json.RawMessage
	f.call(f.admin, path, "", 200, &first)
	f.call(f.admin, path, "", 200, &again)
	var result interactionTimeline
	coreCheck(t, json.Unmarshal(first, &result))
	if result.InteractionID != f.task || len(result.Entries) != 2 || result.Truncated ||
		result.Entries[0].Revision != 0 || result.Entries[1].Revision != 1 ||
		result.Entries[0].EventID == result.Entries[1].EventID ||
		!bytes.Equal(first, again) || bytes.Contains(first, []byte(f.tenant)) ||
		bytes.Contains(first, []byte("synthetic-private-text")) || bytes.Contains(first, []byte("@")) {
		t.Fatal("unstable, incomplete or unredacted interaction log")
	}
	count("SELECT count(*) FROM v2_interaction_log.audit WHERE tenant_id=$1 AND entries=2", f.tenant, 2)
	count("SELECT count(*) FROM v2_interaction_log.audit WHERE tenant_id=$1 AND entries=0", f.other, 1)

	// A missing audit sink may not turn a protected read into an unlogged read.
	exec("ALTER TABLE v2_interaction_log.audit ADD CONSTRAINT test_no_audit CHECK(false) NOT VALID")
	f.call(f.admin, path, "", 503, nil)
	exec("ALTER TABLE v2_interaction_log.audit DROP CONSTRAINT test_no_audit")
	access(f.tenant, false)
	f.call(f.admin, path, "", 403, nil)
	access(f.tenant, true)
	f.call(f.admin, path, "", 200, nil)

	// Historical events remain available to Reporting independently of the
	// log's retention window. Old audit rows must actually be deleted.
	exec(`INSERT INTO v2_history.events(tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
		VALUES($1,gen_random_uuid(),$2,3,'offer.expired',now()-interval '91 days',decode(repeat('00',32),'hex'),9000)`, f.tenant, f.queue)
	f.call(f.admin, "admin/interaction-log/"+f.queue, "", 404, nil)
	exec("DELETE FROM v2_history.events WHERE tenant_id=$1 AND interaction_id=$2", f.tenant, f.queue)
	exec("UPDATE v2_interaction_log.audit SET accessed_at=now()-interval '91 days' WHERE tenant_id=$1 AND entries=0", f.tenant)
	exec("SELECT v2_interaction_log.expire($1)", f.tenant)
	count("SELECT count(*) FROM v2_interaction_log.audit WHERE tenant_id=$1 AND entries=0", f.tenant, 0)
	count("SELECT count(*) FROM v2_interaction_log.audit WHERE tenant_id=$1 AND entries=2", f.tenant, 3)
	tx, err := f.db.BeginTx(t.Context(), nil)
	coreCheck(t, err)
	defer tx.Rollback()
	do := func(stmt string, args ...any) {
		t.Helper()
		_, err := tx.ExecContext(t.Context(), stmt, args...)
		coreCheck(t, err)
	}
	for _, scope := range []string{f.tenant, f.other} {
		do("SELECT set_config('app.current_tenant',$1,true)", scope)
		do("SAVEPOINT protected")
		if _, err = tx.ExecContext(t.Context(), "SELECT v2_interaction_log.purge($1)", f.other); err == nil {
			t.Fatal("purge allowed before suspension")
		}
		do("ROLLBACK TO SAVEPOINT protected")
	}
	do("UPDATE v2_identity.tenants SET active=false WHERE id=$1", f.other)
	do("SELECT v2_interaction_log.purge($1)", f.other)
	do("UPDATE v2_identity.tenants SET active=true WHERE id=$1", f.other)
	coreCheck(t, tx.Commit())
	count("SELECT count(*) FROM v2_interaction_log.audit WHERE tenant_id=$1", f.other, 0)
	f.call(f.foreign, path, "", 403, nil)
	t.Log("ILG-6/9/11 grant, audit, ordering, tenant isolation, retention and purge passed")
}
