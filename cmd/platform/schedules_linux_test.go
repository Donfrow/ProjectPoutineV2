package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/schedule"
)

// SCH-3, SCH-12, REF-5. Runs via the real tenant gateway and private service.
func testSchedule(t *testing.T, f coreFixture) {
	t.Helper()
	const root = "admin/schedules"
	const draft = `{"name":"Coverage","zone":"America/Toronto","weekly":[{"day":7,"start":"01:00","end":"02:00"}],"exceptions":[]}`
	const at = "2026-11-01T05:15:00Z"
	f.call(f.member, root, draft, 403, nil)
	f.call(f.admin, root, `{"name":"Hours","zone":"Local","weekly":[]}`, 422, nil)
	var preview, result schedule.Result
	f.call(f.admin, root+"/evaluate", fmt.Sprintf(`{"draft":%s,"at":"%s"}`, draft, at), 200, &preview)
	var created schedule.Definition
	f.call(f.admin, root, draft, 200, &created)
	if !ids(created.ID) || created.Version != 1 {
		t.Fatal("schedule was not created")
	}
	lookup := fmt.Sprintf(`{"id":"%s","at":"%s"}`, created.ID, at)
	f.call(f.foreign, root+"/evaluate", lookup, 404, nil)
	f.call(f.admin, root+"/evaluate", lookup, 200, &result)
	if !result.Open || result.MinutesUntilClose == nil || *result.MinutesUntilClose != 105 || preview.MinutesUntilClose == nil || *result.MinutesUntilClose != *preview.MinutesUntilClose || preview.Local != result.Local {
		t.Fatal("preview and saved schedule diverge at fall-back")
	}
	var foreign struct {
		Schedules []schedule.Definition `json:"schedules"`
	}
	f.call(f.foreign, root, "", 200, &foreign)
	if len(foreign.Schedules) != 0 {
		t.Fatal("schedule crossed tenants")
	}
	update, err := json.Marshal(created)
	coreCheck(t, err)
	f.call(f.foreign, root, string(update), 404, nil)
	f.call(f.admin, root, string(update), 200, nil)
	f.call(f.admin, root, string(update), 409, nil)
	f.call(f.admin, root+"/remove", fmt.Sprintf(`{"id":"%s","version":1}`, created.ID), 409, nil)
	removal := fmt.Sprintf(`{"id":"%s","version":2}`, created.ID)
	f.call(f.foreign, root+"/remove", removal, 404, nil)

	// Hold a newly inserted owner's reference open across the retirement check.
	// The FK's key-share lock forces the delete to wait and recheck references.
	tx, err := f.db.BeginTx(t.Context(), nil)
	coreCheck(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(t.Context(), "INSERT INTO v2_schedule.uses(tenant_id,schedule_id,owner_kind,owner_id) VALUES($1,$2,'workflow',$3)", f.tenant, created.ID, f.task)
	coreCheck(t, err)
	committed := commitWhenScheduleBlocked(t, tx)
	f.call(f.admin, root+"/remove", removal, 409, nil)
	coreCheck(t, <-committed)
	_, err = f.db.ExecContext(t.Context(), "DELETE FROM v2_schedule.uses WHERE tenant_id=$1 AND schedule_id=$2", f.tenant, created.ID)
	coreCheck(t, err)
	f.call(f.admin, root+"/remove", removal, 200, nil)
	f.call(f.admin, root+"/remove", removal, 404, nil)

	// The first two authorization reads still see an active tenant while
	// suspension and purge are uncommitted. The calendar write must wait.
	f.call(f.foreign, root, draft, 200, &created)
	purge, err := f.db.BeginTx(t.Context(), nil)
	coreCheck(t, err)
	defer purge.Rollback()
	step := func(q string, args ...any) {
		t.Helper()
		_, err := purge.ExecContext(t.Context(), q, args...)
		coreCheck(t, err)
	}
	step("SELECT set_config('app.current_tenant',$1,true)", f.other)
	step("INSERT INTO v2_schedule.uses(tenant_id,schedule_id,owner_kind,owner_id) VALUES($1,$2,'workflow',$3)", f.other, created.ID, f.task)
	step("UPDATE v2_identity.tenants SET active=false WHERE id=$1", f.other)
	step("SAVEPOINT before_purge")
	_, err = purge.ExecContext(t.Context(), "SELECT v2_schedule.purge($1)", f.other)
	var databaseError *pgconn.PgError
	if !errors.As(err, &databaseError) || databaseError.Code != "23503" {
		t.Fatal("schedule purge must refuse required owner references")
	}
	step("ROLLBACK TO before_purge")
	step("DELETE FROM v2_schedule.uses WHERE tenant_id=$1 AND schedule_id=$2", f.other, created.ID)
	step("SELECT v2_schedule.purge($1)", f.other)
	committed = commitWhenScheduleBlocked(t, purge)
	f.call(f.foreign, root, draft, 401, nil)
	coreCheck(t, <-committed)
	f.call(f.foreign, root, draft, 401, nil)
	_, err = f.db.ExecContext(t.Context(), "UPDATE v2_identity.tenants SET active=true WHERE id=$1", f.other)
	coreCheck(t, err)
	f.call(f.foreign, root, "", 200, &foreign)
	if len(foreign.Schedules) != 0 {
		t.Fatal("stale calendar create survived suspension and purge")
	}
	t.Log("SCH-1/3/12, REF-5 draft and saved hours, DST, ownership, stale save, concurrent deletion and purge fencing passed")
}

func commitWhenScheduleBlocked(t *testing.T, tx *sql.Tx) <-chan error {
	committed := make(chan error, 1)
	go func() {
		defer close(committed)
		until := time.Now().Add(time.Second)
		for time.Now().Before(until) {
			var waiting bool
			err := tx.QueryRowContext(t.Context(), `SELECT EXISTS(SELECT FROM pg_locks l JOIN pg_stat_activity a ON a.pid=l.pid
				WHERE a.usename='v2_schedule' AND NOT l.granted AND pg_backend_pid()=ANY(pg_blocking_pids(l.pid)))`).Scan(&waiting)
			if err != nil {
				committed <- err
				return
			}
			if waiting {
				committed <- tx.Commit()
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		_ = tx.Rollback()
		committed <- fmt.Errorf("schedule operation failed to lock its parent")
	}()
	return committed
}
