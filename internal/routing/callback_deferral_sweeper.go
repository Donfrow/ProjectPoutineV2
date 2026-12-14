package routing

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"math"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	MaxCallbackDeferralSweepPage = 64

	callbackDeferralScanRole   = "v2_callback_deferral_scan_runtime_qa"
	callbackDeferralMutateRole = "v2_callback_deferral_mutate_runtime_qa"
	callbackDeferralScanProc   = "v2_voice.pilot_scan_callback_deferrals(integer,timestamptz,uuid,uuid,bigint)"
	callbackDeferralMutateProc = "v2_voice.pilot_apply_callback_deferral(uuid,uuid,bigint,timestamptz,text)"
	callbackDeferralScanBudget = time.Second
	callbackDeferralRowBudget  = 500 * time.Millisecond
)

var errCallbackDeferralSweepInput = errors.New("invalid callback deferral sweep cursor or limit")
var errCallbackDeferralSweepResult = errors.New("invalid callback deferral database result")

// CallbackDeferralCursor is the exact ordered database key. The zero value
// starts a new pass. The scanner, rather than the client clock, decides what
// is due.
type CallbackDeferralCursor struct {
	DueAt         time.Time
	TenantID      string
	InteractionID string
	Revision      int64
}

func (key CallbackDeferralCursor) valid() bool {
	return callbackDeferralTime(key.DueAt) &&
		voicewire.IsUUID(key.TenantID) && voicewire.IsUUID(key.InteractionID) && key.Revision >= 2 && key.Revision < math.MaxInt64
}

func callbackDeferralTime(at time.Time) bool {
	return at.UnixMicro() > 0 && at.Year() <= 9999 && at == at.UTC().Truncate(time.Microsecond)
}

func (key CallbackDeferralCursor) compare(other CallbackDeferralCursor) int {
	if order := key.DueAt.Compare(other.DueAt); order != 0 {
		return order
	}
	if order := cmp.Compare(key.TenantID, other.TenantID); order != 0 {
		return order
	}
	if order := cmp.Compare(key.InteractionID, other.InteractionID); order != 0 {
		return order
	}
	return cmp.Compare(key.Revision, other.Revision)
}

type CallbackDeferralSweepFailure struct {
	Cursor CallbackDeferralCursor
	Err    error
}

// CallbackDeferralSweepResult reports attempted progress. More indicates
// that the next call should continue after Cursor. Once More is false, the
// next pass can start from zero to revisit failed rows and newly due work.
type CallbackDeferralSweepResult struct {
	Cursor   CallbackDeferralCursor
	More     bool
	Scanned  int
	Stored   int
	Replayed int
	Skipped  int
	Failures []CallbackDeferralSweepFailure
}

type CallbackDeferralSweeper struct {
	scanner *sql.DB
	mutator *sql.DB
}

// NewCallbackDeferralSweeper validates separate scratch scanner and mutator
// logins. The caller owns both pools and decides when to invoke SweepOnce.
func NewCallbackDeferralSweeper(ctx context.Context, scanner, mutator *sql.DB) (*CallbackDeferralSweeper, error) {
	if scanner == nil || mutator == nil || scanner == mutator {
		return nil, errors.New("callback deferral sweep requires distinct database connections")
	}
	for _, authority := range []struct {
		pool           *sql.DB
		role, function string
	}{
		{scanner, callbackDeferralScanRole, callbackDeferralScanProc},
		{mutator, callbackDeferralMutateRole, callbackDeferralMutateProc},
	} {
		check, cancel := context.WithTimeout(ctx, callbackDeferralScanBudget)
		var allowed bool
		err := authority.pool.QueryRowContext(check, `SELECT session_user::text=$1 AND current_user::text=$1
			AND coalesce(pg_catalog.has_function_privilege(current_user,pg_catalog.to_regprocedure($2)::oid,'EXECUTE'),false)`,
			authority.role, authority.function).Scan(&allowed)
		cancel()
		if err != nil || !allowed {
			return nil, errors.New("callback deferral sweep database authority is unavailable")
		}
	}
	return &CallbackDeferralSweeper{scanner: scanner, mutator: mutator}, nil
}

func (s *CallbackDeferralSweeper) SweepOnce(ctx context.Context, after CallbackDeferralCursor, limit int) (CallbackDeferralSweepResult, error) {
	return sweepCallbackDeferrals(ctx, after, limit, s.scan, s.resume)
}

func sweepCallbackDeferrals(ctx context.Context, after CallbackDeferralCursor, limit int,
	scan func(context.Context, CallbackDeferralCursor, int) ([]CallbackDeferralCursor, error),
	resume func(context.Context, CallbackDeferralCursor) (string, error)) (CallbackDeferralSweepResult, error) {
	progress := CallbackDeferralSweepResult{Cursor: after}
	if limit < 1 || limit > MaxCallbackDeferralSweepPage || (after != (CallbackDeferralCursor{}) && !after.valid()) {
		return progress, errCallbackDeferralSweepInput
	}
	batch, cancelBatch := context.WithTimeout(ctx, callbackDeferralScanBudget+time.Duration(limit)*callbackDeferralRowBudget)
	defer cancelBatch()
	scanCtx, cancelScan := context.WithTimeout(batch, callbackDeferralScanBudget)
	page, err := scan(scanCtx, after, limit)
	cancelScan()
	if err != nil {
		return progress, err
	}
	if len(page) > limit {
		return progress, errCallbackDeferralSweepResult
	}
	previous := after
	for _, key := range page {
		if !key.valid() || key.compare(previous) <= 0 {
			return progress, errCallbackDeferralSweepResult
		}
		previous = key
	}
	progress.More = len(page) == limit
	for _, key := range page {
		if err := batch.Err(); err != nil {
			progress.More = true
			return progress, err
		}
		rowCtx, cancelRow := context.WithTimeout(batch, callbackDeferralRowBudget)
		outcome, err := resume(rowCtx, key)
		cancelRow()
		progress.Cursor = key
		progress.Scanned++
		if err != nil {
			progress.Failures = append(progress.Failures, CallbackDeferralSweepFailure{Cursor: key, Err: err})
			continue
		}
		switch outcome {
		case "stored":
			progress.Stored++
		case "replayed":
			progress.Replayed++
		case "denied", "conflict":
			progress.Skipped++
		default:
			progress.Failures = append(progress.Failures, CallbackDeferralSweepFailure{Cursor: key, Err: errCallbackDeferralSweepResult})
		}
	}
	return progress, batch.Err()
}

func beginCallbackDeferralTransaction(ctx context.Context, pool *sql.DB, role string, readOnly bool) (*sql.Tx, error) {
	tx, err := pool.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted, ReadOnly: readOnly})
	if err != nil {
		return nil, err
	}
	var exact bool
	err = tx.QueryRowContext(ctx, `SELECT session_user::text=$1 AND current_user::text=$1`, role).Scan(&exact)
	if err != nil || !exact {
		_ = tx.Rollback()
		if err != nil {
			return nil, err
		}
		return nil, errors.New("callback deferral sweep database identity changed")
	}
	return tx, nil
}

func (s *CallbackDeferralSweeper) scan(ctx context.Context, after CallbackDeferralCursor, limit int) ([]CallbackDeferralCursor, error) {
	tx, err := beginCallbackDeferralTransaction(ctx, s.scanner, callbackDeferralScanRole, true)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var due, tenant, interaction, revision any
	if after != (CallbackDeferralCursor{}) {
		due, tenant, interaction, revision = after.DueAt, after.TenantID, after.InteractionID, after.Revision
	}
	rows, err := tx.QueryContext(ctx, `SELECT due_at,tenant_id,interaction_id,revision FROM
		v2_voice.pilot_scan_callback_deferrals($1,$2,$3,$4,$5)
		ORDER BY due_at,tenant_id,interaction_id,revision`, limit, due, tenant, interaction, revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]CallbackDeferralCursor, 0, limit)
	for rows.Next() {
		if len(page) == limit {
			return nil, errCallbackDeferralSweepResult
		}
		var key CallbackDeferralCursor
		if err := rows.Scan(&key.DueAt, &key.TenantID, &key.InteractionID, &key.Revision); err != nil {
			return nil, err
		}
		key.DueAt = key.DueAt.UTC()
		page = append(page, key)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return page, nil
}

func (s *CallbackDeferralSweeper) resume(ctx context.Context, key CallbackDeferralCursor) (string, error) {
	tx, err := beginCallbackDeferralTransaction(ctx, s.mutator, callbackDeferralMutateRole, false)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SET LOCAL synchronous_commit=on`); err != nil {
		return "", err
	}
	rows, err := tx.QueryContext(ctx, `SELECT outcome,interaction_state,revision,occurred_at FROM
		v2_voice.pilot_apply_callback_deferral($1,$2,$3,$4,'resume')`, key.TenantID, key.InteractionID, key.Revision, key.DueAt)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	if !rows.Next() {
		return "denied", rows.Err()
	}
	var outcome string
	var state sql.NullString
	var revision sql.NullInt64
	var at sql.NullTime
	if err := rows.Scan(&outcome, &state, &revision, &at); err != nil {
		return "", err
	}
	if rows.Next() || !validCallbackDeferralResume(key, outcome, state, revision, at) {
		return "", errCallbackDeferralSweepResult
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return outcome, nil
}

func validCallbackDeferralResume(key CallbackDeferralCursor, outcome string, state sql.NullString, revision sql.NullInt64, at sql.NullTime) bool {
	switch outcome {
	case "conflict":
		return !state.Valid && !revision.Valid && !at.Valid
	case "stored", "replayed":
		return state.Valid && state.String == "callback_waiting" && revision.Valid && key.Revision < math.MaxInt64 &&
			revision.Int64 == key.Revision+1 && at.Valid && callbackDeferralTime(at.Time.UTC()) && !at.Time.Before(key.DueAt)
	default:
		return false
	}
}
