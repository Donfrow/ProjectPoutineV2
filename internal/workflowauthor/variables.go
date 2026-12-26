package workflowauthor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"projectpoutinev2/internal/workflow"
)

// VKD-4. Setup holds the same tenant lock while scanning active and draft
// graphs. Use a new statement snapshot after waiting on the lock. Only
// standalone installations without Tenant Admin have no registry.
func validateDeclarations(ctx context.Context, tx *sql.Tx, tenant string, g workflow.Graph, inputs map[string]json.RawMessage) error {
	var enabled bool
	if err := tx.QueryRowContext(ctx, "SELECT to_regrole('v2_tenant_admin') IS NOT NULL").Scan(&enabled); err != nil {
		return err
	}
	kinds := map[string]string{}
	if enabled {
		if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(($1::uuid)::text,963634))", tenant); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, "SELECT name,kind FROM v2_workflow.variable_kinds_v1()")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var name, kind string
			if err := rows.Scan(&name, &kind); err != nil {
				return err
			}
			if name == "" || kind == "" || kinds[name] != "" {
				return errors.New("invalid tenant declarations")
			}
			kinds[name] = kind
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if issues := workflow.CheckDeclarations(g, kinds); len(issues) > 0 {
		return &InvalidGraph{Issues: issues}
	}
	if inputs != nil {
		if _, ok := workflow.FormulaSamples(kinds, inputs); !ok {
			return ErrInput
		}
	}
	return nil
}
