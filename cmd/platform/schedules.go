package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/schedule"
)

// SCH-3. Each definition fits in the 16 KiB request budget. Bound list
// responses and serialize concurrent creation at the tenant quota.
const scheduleLimit = 64
const scheduleCheck = `
 has_schema_privilege('v2_schedule','USAGE')
 AND NOT has_schema_privilege('v2_schedule','CREATE')
 AND NOT has_function_privilege('v2_schedule.purge(uuid)','EXECUTE')
 AND has_function_privilege('v2_schedule.lock_active()','EXECUTE')
 AND EXISTS (SELECT FROM pg_proc f WHERE f.oid='v2_schedule.lock_active()'::regprocedure
             AND f.proowner='v2_schema_owner'::regrole AND f.prosecdef AND f.provolatile='v')
 AND EXISTS (SELECT FROM pg_constraint k JOIN pg_class c ON c.oid=k.confrelid
             JOIN pg_namespace n ON n.oid=c.relnamespace
             WHERE k.conrelid='v2_schedule.calendars'::regclass AND k.conname='calendars_tenant_fk'
             AND k.contype='f' AND k.convalidated AND k.confdeltype='r'
             AND n.nspname='v2_identity' AND c.relname='tenants')
 AND EXISTS (SELECT FROM pg_policy p WHERE p.polrelid='v2_schedule.calendars'::regclass
             AND p.polname='schedule_active' AND NOT p.polpermissive AND p.polcmd='*' AND r.oid=ANY(p.polroles))
 AND has_table_privilege('v2_schedule.calendars','SELECT')
 AND has_table_privilege('v2_schedule.calendars','DELETE')
 AND has_table_privilege('v2_schedule.uses','SELECT')
 AND NOT has_any_column_privilege('v2_schedule.uses','UPDATE,INSERT,REFERENCES')
 AND NOT has_table_privilege('v2_schedule.uses','DELETE,TRUNCATE,TRIGGER')
 AND NOT has_column_privilege('v2_schedule.calendars','id','INSERT,UPDATE')
 AND NOT has_column_privilege('v2_schedule.calendars','tenant_id','UPDATE')
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['tenant_id','definition','editor']) col
       WHERE NOT has_column_privilege('v2_schedule.calendars',col,'INSERT'))
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['editor','version','definition','updated_at']) col
       WHERE NOT has_column_privilege('v2_schedule.calendars',col,'UPDATE'))
 AND (SELECT count(*) FROM pg_class c JOIN pg_policy p ON p.polrelid=c.oid
    WHERE c.oid IN ('v2_schedule.calendars'::regclass,'v2_schedule.uses'::regclass)
    AND c.relforcerowsecurity AND row_security_active(c.oid)
    AND p.polname='schedule_scope' AND p.polpermissive AND p.polcmd='*' AND r.oid=ANY(p.polroles))=2
 AND NOT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
    WHERE left(n.nspname,3)='v2_' AND c.relkind IN ('r','p','v','m','f')
    AND c.oid NOT IN ('v2_schedule.calendars'::regclass,'v2_schedule.uses'::regclass)
    AND (has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER') OR has_any_column_privilege(c.oid,'SELECT,INSERT,UPDATE,REFERENCES')))`

type savedSchedule struct {
	schedule.Definition
	Uses []string `json:"uses"`
}

func (app *application) scheduleRoutes(bind coreBinder) {
	bind("schedule", "GET /api/admin/schedules", "admin", app.listSchedules)
	bind("schedule", "POST /api/admin/schedules", "admin", app.saveSchedule)
	bind("schedule", "POST /api/admin/schedules/evaluate", "admin", app.evaluateSchedule)
	bind("schedule", "POST /api/admin/schedules/remove", "admin", app.removeSchedule)
}

func scheduleTx[T any](ctx context.Context, db *sql.DB, tenant string, work func(*sql.Tx) (T, error)) (T, error) {
	var zero T
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", tenant); err != nil {
		return zero, err
	}
	var active bool
	if err = tx.QueryRowContext(ctx, "SELECT coalesce(v2_schedule.lock_active(),false)").Scan(&active); err != nil {
		return zero, err
	}
	if !active {
		return zero, identity.ErrSession
	}
	value, err := work(tx)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, routing.ErrNotFound
	}
	if err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	return value, nil
}

func (app *application) listSchedules(w http.ResponseWriter, r *http.Request, s identity.Session) {
	ctx := r.Context()
	list, err := scheduleTx(ctx, app.coreDB, s.TenantID, func(tx *sql.Tx) ([]savedSchedule, error) {
		rows, err := tx.QueryContext(ctx, `SELECT c.id,c.version,c.definition,
  to_jsonb(ARRAY(SELECT DISTINCT u.owner_kind FROM v2_schedule.uses u
    WHERE (u.tenant_id,u.schedule_id)=(c.tenant_id,c.id) ORDER BY 1))
  FROM v2_schedule.calendars c WHERE c.tenant_id=$1 ORDER BY c.definition->>'name', c.id LIMIT $2`, s.TenantID, scheduleLimit+1)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		entries := []savedSchedule{}
		for rows.Next() {
			var record savedSchedule
			var definition, uses []byte
			var id string
			var version int64
			if err = rows.Scan(&id, &version, &definition, &uses); err != nil {
				return nil, err
			}
			if err = json.Unmarshal(definition, &record.Definition); err != nil {
				return nil, err
			}
			if err = json.Unmarshal(uses, &record.Uses); err != nil {
				return nil, err
			}
			if len(entries) >= scheduleLimit {
				return nil, errCoreUnavailable
			}
			record.ID, record.Version = id, version
			entries = append(entries, record)
		}
		return entries, rows.Err()
	})
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, map[string]any{"schedules": list, "limit": scheduleLimit})
}

var (
	errScheduleFull  = errors.New("Remove an unused schedule before creating another.")
	errScheduleStale = errors.New("The schedule changed. Refresh and review the current version.")
)

func (app *application) saveSchedule(w http.ResponseWriter, r *http.Request, s identity.Session) {
	var d schedule.Definition
	if !decode(w, r, &d) {
		return
	}
	d.Name = strings.TrimSpace(d.Name)
	if d.ID == "" && d.Version != 0 || d.ID != "" && (!ids(d.ID) || d.Version <= 0) {
		writeError(w, errInput)
		return
	}
	if err := d.Validate(); err != nil {
		write(w, 422, map[string]string{"error": err.Error()})
		return
	}
	ctx := r.Context()
	saved, err := scheduleTx(ctx, app.coreDB, s.TenantID, func(tx *sql.Tx) (savedSchedule, error) {
		id, version := d.ID, d.Version
		d.ID, d.Version = "", 0
		payload, err := json.Marshal(d)
		if err != nil {
			return savedSchedule{}, err
		}
		out := savedSchedule{Definition: d, Uses: []string{}}
		if id == "" {
			if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,680703))", s.TenantID); err != nil {
				return out, err
			}
			var count int
			if err = tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_schedule.calendars WHERE tenant_id=$1", s.TenantID).Scan(&count); err != nil {
				return out, err
			}
			if count >= scheduleLimit {
				return out, errScheduleFull
			}
			err = tx.QueryRowContext(ctx, `INSERT INTO v2_schedule.calendars(tenant_id,definition,editor)
      VALUES($1,$2,$3) RETURNING id,version`, s.TenantID, payload, s.UserID).Scan(&out.ID, &out.Version)
			return out, err
		}
		if err := lockSchedule(ctx, tx, s.TenantID, id, version); err != nil {
			return out, err
		}
		var uses []byte
		err = tx.QueryRowContext(ctx, `UPDATE v2_schedule.calendars SET definition=$3,editor=$4,version=version+1,updated_at=clock_timestamp()
      WHERE tenant_id=$1 AND id=$2
      RETURNING id,version,to_jsonb(ARRAY(SELECT DISTINCT owner_kind FROM v2_schedule.uses WHERE tenant_id=$1 AND schedule_id=$2 ORDER BY 1))`,
			s.TenantID, id, payload, s.UserID).Scan(&out.ID, &out.Version, &uses)
		if err == nil {
			err = json.Unmarshal(uses, &out.Uses)
		}
		return out, err
	})
	if errors.Is(err, errScheduleFull) || errors.Is(err, errScheduleStale) {
		write(w, 409, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, saved)
}

func lockSchedule(ctx context.Context, tx *sql.Tx, tenant, id string, version int64) error {
	var current int64
	if err := tx.QueryRowContext(ctx, "SELECT version FROM v2_schedule.calendars WHERE tenant_id=$1 AND id=$2 FOR UPDATE", tenant, id).Scan(&current); err != nil {
		return err
	}
	if current != version {
		return errScheduleStale
	}
	return nil
}

func (app *application) removeSchedule(w http.ResponseWriter, r *http.Request, s identity.Session) {
	var in struct {
		ID      string `json:"id"`
		Version int64  `json:"version"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !ids(in.ID) || in.Version <= 0 {
		writeError(w, errInput)
		return
	}
	ctx := r.Context()
	owner, err := scheduleTx(ctx, app.coreDB, s.TenantID, func(tx *sql.Tx) (string, error) {
		// Acquire the parent row lock first. A fresh statement then observes any
		// owner link which held a key-share lock while the delete was waiting.
		if err := lockSchedule(ctx, tx, s.TenantID, in.ID, in.Version); err != nil {
			return "", err
		}
		var kind string
		err := tx.QueryRowContext(ctx, "SELECT owner_kind FROM v2_schedule.uses WHERE tenant_id=$1 AND schedule_id=$2 ORDER BY 1 LIMIT 1", s.TenantID, in.ID).Scan(&kind)
		if err == nil {
			return kind, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM v2_schedule.calendars WHERE tenant_id=$1 AND id=$2", s.TenantID, in.ID)
		return "", err
	})
	if errors.Is(err, errScheduleStale) {
		write(w, 409, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	if owner != "" {
		write(w, 409, map[string]string{"error": "Remove the " + owner + " reference before deleting this schedule."})
		return
	}
	write(w, 200, map[string]bool{"removed": true})
}

func (app *application) evaluateSchedule(w http.ResponseWriter, r *http.Request, s identity.Session) {
	var in struct {
		ID    string               `json:"id"`
		Draft *schedule.Definition `json:"draft"`
		At    string               `json:"at"`
	}
	if !decode(w, r, &in) {
		return
	}
	if (in.ID == "") == (in.Draft == nil) || in.ID != "" && !ids(in.ID) {
		writeError(w, errInput)
		return
	}
	now := time.Now().UTC()
	if in.At != "" {
		at, err := schedule.ParseInstant(in.At)
		if err != nil {
			write(w, 422, map[string]string{"error": err.Error()})
			return
		}
		now = at
	}
	var d schedule.Definition
	if in.Draft != nil {
		d = *in.Draft
		// Preview is an uncommitted definition. Never attest a client-supplied revision.
		d.ID, d.Version = "", 0
	} else {
		ctx := r.Context()
		saved, err := scheduleTx(ctx, app.coreDB, s.TenantID, func(tx *sql.Tx) (schedule.Definition, error) {
			var body []byte
			var version int64
			var definition schedule.Definition
			err := tx.QueryRowContext(ctx, "SELECT version,definition FROM v2_schedule.calendars WHERE tenant_id=$1 AND id=$2", s.TenantID, in.ID).Scan(&version, &body)
			if err != nil {
				return definition, err
			}
			if err = json.Unmarshal(body, &definition); err != nil {
				return definition, err
			}
			definition.ID, definition.Version = in.ID, version
			return definition, nil
		})
		if err != nil {
			writeError(w, err)
			return
		}
		d = saved
	}
	result, err := d.Evaluate(now)
	if err != nil {
		if in.Draft == nil {
			writeError(w, errCoreUnavailable)
			return
		}
		write(w, 422, map[string]string{"error": err.Error()})
		return
	}
	write(w, 200, result)
}
