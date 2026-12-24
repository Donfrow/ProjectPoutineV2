package operations

import (
	"context"
	"database/sql"
)

// CanReadCallbackQueue rechecks the current grant using the supervisor role.
// Historical event delivery confers no present-day authorization.
func (s *Store) CanReadCallbackQueue(ctx context.Context, tenant, user, queue string) (bool, error) {
	return tenantTx(ctx, s.supervisorDB, tenant, true, func(tx *sql.Tx) (bool, error) {
		if _, err := tx.ExecContext(ctx, "SELECT set_config('app.current_supervisor',$1,true)", user); err != nil {
			return false, err
		}
		var allowed bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_operations.supervisor_queues
 WHERE tenant_id=$1 AND supervisor_id=$2 AND queue_id=$3)`, tenant, user, queue).Scan(&allowed)
		return allowed, err
	})
}
