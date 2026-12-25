package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
)

// INV-3. corePermissionCheck also verifies the exact reporting columns and
// rejects all direct privileges on export relations.
const exportCheck = `has_schema_privilege('v2_exports','USAGE')
 AND NOT has_schema_privilege('v2_exports','CREATE')
 AND current_setting('transaction_isolation')='read committed'
 AND current_setting('transaction_read_only')='off'
 AND (SELECT count(*)=3 FROM pg_class c WHERE c.relnamespace='v2_exports'::regnamespace
  AND c.relname IN ('slots','snapshots','audit') AND c.relowner='v2_schema_owner'::regrole
  AND c.relpersistence=CASE WHEN c.relname='audit' THEN 'p'::"char" ELSE 'u'::"char" END
  AND c.relrowsecurity AND c.relforcerowsecurity
  AND EXISTS (SELECT FROM pg_policy p WHERE p.polrelid=c.oid AND p.polcmd='*'
   AND p.polpermissive AND c.relowner=ANY(p.polroles)
   AND p.polname=CASE WHEN c.relname='slots' THEN 'slot_maintenance' ELSE 'tenant_scope' END))
 AND NOT has_function_privilege('v2_exports.purge_tenant(uuid)','EXECUTE')
 AND NOT has_function_privilege('v2_exports.lock_session(bytea,uuid)','EXECUTE')
 AND NOT EXISTS (SELECT FROM unnest(ARRAY['v2_exports.issue(bytea,uuid,bytea,bytea)',
   'v2_exports.claim(bytea,uuid,bytea)','v2_exports.sweep()']) f
  WHERE NOT EXISTS (SELECT FROM pg_proc p WHERE p.oid=f::regprocedure AND p.prosecdef
   AND p.proowner='v2_schema_owner'::regrole AND 'search_path=pg_catalog'=ANY(p.proconfig)
   AND has_function_privilege(p.oid,'EXECUTE')))`

var errExportCapacity = errors.New("report export capacity reached")

func issueExport(ctx context.Context, db *sql.DB, s identity.Session, owner, digest [32]byte, data []byte) error {
	return tenantTx(ctx, db, s.TenantID, func(tx *sql.Tx) error {
		var status string
		if err := tx.QueryRowContext(ctx, "SELECT v2_exports.issue($1,$2,$3,$4)", owner[:], s.UserID, digest[:], data).Scan(&status); err != nil {
			return err
		}
		switch status {
		case "issued":
			return nil
		case "capacity":
			return errExportCapacity
		case "denied":
			return identity.ErrSession
		default:
			return errCoreDB
		}
	})
}

func claimExport(ctx context.Context, db *sql.DB, s identity.Session, owner, digest [32]byte) ([]byte, error) {
	var data []byte
	err := tenantTx(ctx, db, s.TenantID, func(tx *sql.Tx) error {
		var authorized bool
		if err := tx.QueryRowContext(ctx, "SELECT * FROM v2_exports.claim($1,$2,$3)", owner[:], s.UserID, digest[:]).Scan(&authorized, &data); err != nil {
			return err
		}
		if !authorized {
			return identity.ErrSession
		}
		if data == nil {
			return operations.ErrNotFound
		}
		return nil
	})
	// Neither an audit failure nor an uncertain commit may expose any bytes.
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Sweep idle and suspended tenants too. Expiry is enforced independently in
// claim, so a delayed sweep never prolongs a ticket's validity.
func runReportExports(ctx context.Context, db *sql.DB) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		sweep, cancel := context.WithTimeout(ctx, 2*time.Second)
		_, err := db.ExecContext(sweep, "SELECT v2_exports.sweep()")
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Print("report export cleanup will retry")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
