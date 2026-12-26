package identity

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
)

type OpenQualityWork struct{ Disputes, Coaching int64 }

func (*OpenQualityWork) Error() string { return "open quality work" }
func (*OpenQualityWork) Unwrap() error { return ErrConflict }

type LifecycleResult struct {
	Revision int64 `json:"revision"`
	Removed  int   `json:"removed"`
}

func (s *Store) Lifecycle(ctx context.Context, tenant, action string, expected int64) (LifecycleResult, error) {
	var out LifecycleResult
	if !idPattern.MatchString(tenant) || expected < 0 {
		return out, ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err := setTenant(ctx, tx, tenant); err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, "SELECT * FROM v2_identity.lifecycle_step($1,$2,$3)", tenant, expected, action).Scan(&out.Revision, &out.Removed)
	if err == sql.ErrNoRows {
		return out, ErrConflict
	}
	if err != nil {
		return out, err
	}
	return out, tx.Commit()
}

func (s *Store) RemoveWorkspace(ctx context.Context, token, user, workspace string) error {
	tenant, hash, ok := sessionKey(token)
	if !ok || !idPattern.MatchString(user) {
		return ErrInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = setTenant(ctx, tx, tenant); err != nil {
		return err
	}
	if err = tx.QueryRowContext(ctx, "SELECT v2_identity.remove_workspace($1,$2,$3,$4)", tenant, hash[:], user, workspace).Scan(&ok); err != nil {
		var pg *pgconn.PgError
		if errors.As(err, &pg) && pg.Code == "23514" {
			// A concurrent manual call can fence retirement after preflight.
			return ErrConflict
		}
		if errors.As(err, &pg) && pg.Code == "P7146" {
			left, right, found := strings.Cut(pg.Detail, ",")
			disputes, first := strconv.ParseInt(left, 10, 64)
			coaching, second := strconv.ParseInt(right, 10, 64)
			if found && first == nil && second == nil && disputes >= 0 && coaching >= 0 {
				return &OpenQualityWork{disputes, coaching}
			}
			return ErrConflict
		}
		return err
	}
	if !ok {
		return ErrConflict
	}
	return tx.Commit()
}
