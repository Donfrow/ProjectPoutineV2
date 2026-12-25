package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"sync"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

// BWP-1. The runtime may exercise fixed functions only. Do not admit a
// connection after a grant, owner or tenant-policy change.
const workerPoolCheck = `has_schema_privilege('v2_worker','USAGE')
 AND NOT has_schema_privilege('v2_worker','CREATE')
 AND NOT EXISTS (SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
    WHERE left(n.nspname,3)='v2_' AND c.relkind IN ('r','p','v','m','f')
     AND (has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER')
       OR has_any_column_privilege(c.oid,'INSERT,UPDATE,REFERENCES,SELECT')))
 AND (SELECT count(*)=4 FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid
    WHERE n.nspname='v2_worker' AND c.relname IN ('jobs','attempts','receipts','replays')
     AND c.relowner='v2_schema_owner'::regrole AND c.relrowsecurity AND c.relforcerowsecurity
     AND EXISTS (SELECT FROM pg_policy p WHERE p.polrelid=c.oid AND p.polname='tenant_scope'
        AND p.polcmd='*' AND p.polpermissive AND c.relowner=ANY(p.polroles))
     AND NOT has_any_column_privilege(c.oid,'SELECT,INSERT,UPDATE,REFERENCES')
     AND NOT has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER'))
 AND EXISTS (SELECT FROM pg_policy p JOIN pg_class c ON p.polrelid=c.oid JOIN pg_namespace n ON n.oid=c.relnamespace
     WHERE n.nspname='v2_history' AND c.relname='events' AND c.relrowsecurity AND c.relforcerowsecurity
      AND p.polname='wrapup_reader' AND p.polpermissive AND p.polcmd='r'
      AND 'v2_schema_owner'::regrole=ANY(p.polroles))
 AND NOT has_function_privilege('v2_worker.purge_tenant(uuid)','EXECUTE')
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['v2_worker.tenants(uuid)','v2_worker.stage()','v2_worker.claim(integer)',
  'v2_worker.receive(uuid,integer)','v2_worker.settle(uuid,integer,text)','v2_worker.inspect()','v2_worker.retry(uuid,bigint,uuid)']) f
  WHERE NOT EXISTS (SELECT FROM pg_proc p WHERE p.oid=f::regprocedure AND p.prosecdef
    AND p.proowner='v2_schema_owner'::regrole AND has_function_privilege(p.oid,'EXECUTE')))`

type workerJob struct {
	ID            string    `json:"id"`
	InteractionID string    `json:"interactionId"`
	Kind          string    `json:"kind"`
	State         string    `json:"state"`
	Attempts      int       `json:"attempts"`
	Revision      int64     `json:"revision"`
	UpdatedAt     time.Time `json:"updatedAt"`
	Reason        string    `json:"reason"`
}
type workerList struct {
	Jobs      []workerJob `json:"jobs"`
	Truncated bool        `json:"truncated"`
}

func workerTx(ctx context.Context, db *sql.DB, tenant string, run func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", tenant); err != nil {
		return err
	}
	if err = run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (app *application) workerPoolRoutes(bind coreBinder) {
	bind("worker-pool", "GET /api/admin/jobs", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		result := workerList{Jobs: []workerJob{}}
		err := workerTx(r.Context(), app.coreDB, s.TenantID, func(tx *sql.Tx) error {
			rows, err := tx.QueryContext(r.Context(), "SELECT * FROM v2_worker.inspect()")
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				if len(result.Jobs) == 100 {
					result.Truncated = true
					break
				}
				var j workerJob
				if err = rows.Scan(&j.ID, &j.InteractionID, &j.Kind, &j.State, &j.Attempts, &j.Revision, &j.UpdatedAt, &j.Reason); err != nil {
					return err
				}
				result.Jobs = append(result.Jobs, j)
			}
			return rows.Err()
		})
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, result)
	})
	bind("worker-pool", "POST /api/admin/jobs/{id}/retry", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			Revision int64 `json:"revision"`
		}
		if !decode(w, r, &input) {
			return
		}
		id := r.PathValue("id")
		if !ids(id) || input.Revision <= 0 {
			writeError(w, errInput)
			return
		}
		var revision int64
		err := workerTx(r.Context(), app.coreDB, s.TenantID, func(tx *sql.Tx) error {
			return tx.QueryRowContext(r.Context(), "SELECT v2_worker.retry($1,$2,$3)", id, input.Revision, s.UserID).Scan(&revision)
		})
		switch {
		case err != nil:
			writeError(w, err)
		case revision < 0:
			writeError(w, routing.ErrNotFound)
		case revision == 0:
			write(w, http.StatusConflict, map[string]string{"error": "Only a current failed job can be retried. Refresh jobs first."})
		default:
			write(w, http.StatusOK, map[string]any{"id": id, "state": "queued", "revision": revision})
		}
	})
}

type workerClaim struct {
	id      string
	attempt int
}

func pollWorkerTenant(ctx context.Context, db *sql.DB, tenant string) error {
	intake, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	var batch []workerClaim
	err := workerTx(intake, db, tenant, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(intake, "SELECT v2_worker.stage()"); err != nil {
			return err
		}
		rows, err := tx.QueryContext(intake, "SELECT * FROM v2_worker.claim(8)")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item workerClaim
			if err := rows.Scan(&item.id, &item.attempt); err != nil {
				return err
			}
			batch = append(batch, item)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	// Claims have committed. Wait for the bounded batch before claiming more.
	var workers sync.WaitGroup
	for _, item := range batch {
		workers.Add(1)
		go func() {
			defer workers.Done()
			deliverWrapup(ctx, db, tenant, item)
		}()
	}
	workers.Wait()
	return nil
}

func deliverWrapup(parent context.Context, db *sql.DB, tenant string, item workerClaim) {
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()
	attemptCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	var accepted bool
	err := workerTx(attemptCtx, db, tenant, func(tx *sql.Tx) error {
		return tx.QueryRowContext(attemptCtx, "SELECT v2_worker.receive($1,$2)", item.id, item.attempt).Scan(&accepted)
	})
	stop()
	outcome := "done"
	if err != nil {
		outcome = "unconfirmed"
	} else if !accepted {
		return
	} // stale owner
	var settled bool
	err = workerTx(ctx, db, tenant, func(tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, "SELECT v2_worker.settle($1,$2,$3)", item.id, item.attempt, outcome).Scan(&settled)
	})
	if err != nil && parent.Err() == nil {
		log.Printf("wrap-up job %s attempt %d awaiting reconciliation", item.id, item.attempt)
	}
}

func workerTenants(ctx context.Context, db *sql.DB, cursor string) ([]string, error) {
	rows, err := db.QueryContext(ctx, "SELECT * FROM v2_worker.tenants(nullif($1,'')::uuid)", cursor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// BWP-2. A cursor is only for fairness. A replacement process can start
// from the first tenant because the receipt and lease are durable.
func runWorkerPool(ctx context.Context, db *sql.DB) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var cursor string
	for ctx.Err() == nil {
		page, cancel := context.WithTimeout(ctx, 5*time.Second)
		tenants, err := workerTenants(page, db, cursor)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Print("wrap-up tenant discovery will retry")
		}
		for _, tenant := range tenants {
			if ctx.Err() != nil {
				return
			}
			cursor = tenant
			if err := pollWorkerTenant(ctx, db, tenant); err != nil && ctx.Err() == nil {
				log.Print("wrap-up intake will retry")
			}
		}
		if len(tenants) < 32 {
			cursor = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
