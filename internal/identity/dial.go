package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"errors"
	"regexp"
	"time"

	"projectpoutinev2/internal/dialplan"
)

var (
	ErrDialDenied   = errors.New("dial permission denied")
	ErrDialPending  = errors.New("verify the previous call outcome before trying again")
	ErrDialConflict = errors.New("this call request cannot be reused")
	countryCode     = regexp.MustCompile(`^[1-9][0-9]{0,2}$`)
)

// DialDecision is a snapshot, never a reusable capability. Only Identity
// evaluates the caller's policy. No dial plan leaves this boundary.
type DialDecision struct {
	Tenant, Agent, Station string
	Revision               int64
	Allowed                bool
}

// CheckDial verifies the caller's own session. Only an administrator can
// supply a subject. Caller identity, entitlement and station come from SQL.
func (s *Store) CheckDial(ctx context.Context, token, subject, digits string) (DialDecision, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return DialDecision{}, err
	}
	defer tx.Rollback()
	return readDial(ctx, tx, token, subject, digits, false)
}

func readDial(ctx context.Context, tx *sql.Tx, token, subject, digits string, exclusive bool) (DialDecision, error) {
	tenant, key, ok := sessionKey(token)
	if !ok {
		return DialDecision{}, ErrSession
	}
	if !dialplan.ValidDigits(digits) || subject != "" && !idPattern.MatchString(subject) {
		return DialDecision{}, ErrInvalid
	}
	// DPL-3. Serialize admission with admin edits, logout and station removal.
	// Wait before reading policy in a fresh READ COMMITTED statement.
	if _, err := tx.ExecContext(ctx, `SET LOCAL lock_timeout='500ms'`); err != nil {
		return DialDecision{}, err
	}
	lock := `SELECT set_config('app.current_tenant',$1,true),pg_advisory_xact_lock_shared(hashtextextended($1,963634))`
	if exclusive {
		lock = `SELECT set_config('app.current_tenant',$1,true),pg_advisory_xact_lock(hashtextextended($1,963634))`
	}
	if _, err := tx.ExecContext(ctx, lock, tenant); err != nil {
		return DialDecision{}, err
	}
	var raw []byte
	var entitled bool
	d := DialDecision{Tenant: tenant}
	err := tx.QueryRowContext(ctx, `SELECT agent,station,entitled,revision,rules
   FROM v2_identity.dial_inputs($1,$2,nullif($3::text,'')::uuid)`, tenant, key[:], subject).Scan(&d.Agent, &d.Station, &entitled, &d.Revision, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DialDecision{}, ErrDialDenied
	}
	if err != nil {
		return DialDecision{}, err
	}
	if entitled {
		d.Allowed, err = dialplan.Allowed(raw, d.Agent, digits)
		if err != nil {
			return DialDecision{}, err
		}
	}
	return d, nil
}

// ManualBinding comes exclusively from the server's leased station directory.
// The lease UUID identifies a single ownership generation.
type ManualBinding struct {
	Decision                  DialDecision
	Lease, Route, CountryCode string
	Expires                   time.Time
}

func (b ManualBinding) Current() bool {
	return b.Decision.Allowed && idPattern.MatchString(b.Lease) && idPattern.MatchString(b.Route) &&
		time.Now().Before(b.Expires)
}

func ValidCountryChoice(digits, code string) bool {
	return dialplan.ValidDigits(digits) && (code == "" || digits[0] != '+' && countryCode.MatchString(code) && 1+len(code)+len(digits) <= 32)
}

// SubmitManual durably reserves an operation before the single permitted
// submission. A duplicate, timeout or unknown switch outcome never redials.
// submit must atomically verify the binding and accept a bounded local handoff.
// An empty setup leg without error means the handoff definitively refused.
func (s *Store) SubmitManual(ctx context.Context, token, operation, digits, holder string, b ManualBinding, submit func(context.Context) (string, error)) (string, error) {
	if !idPattern.MatchString(operation) || !ValidCountryChoice(digits, b.CountryCode) {
		return "", ErrInvalid
	}
	if !b.Current() || submit == nil {
		return "", ErrDialDenied
	}
	d := b.Decision
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	current, err := readDial(ctx, tx, token, "", digits, true)
	if err != nil {
		return "", err
	}
	if current != d || !b.Current() {
		return "", ErrDialDenied
	}
	owned, err := ownsPhone(ctx, tx, token, holder, b)
	if err != nil {
		return "", err
	}
	if !owned {
		return "", ErrDialDenied
	}

	// A different session or changed digits cannot reuse the same intent.
	// The secret MAC key (the caller's token) is never persisted.
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(operation + "\x00" + b.CountryCode + "\x00" + digits))
	digest := mac.Sum(nil)
	res, err := tx.ExecContext(ctx, `INSERT INTO v2_identity.manual_calls
    (tenant_id,user_id,operation_id,station_id,lease_id,route_id,policy_revision,request_mac)
    SELECT $1,$2,$3,$4,$5,$6,$7,$8
    WHERE NOT EXISTS(SELECT FROM v2_identity.manual_calls WHERE tenant_id=$1 AND user_id=$2 AND state IN ('pending','submitted'))
    ON CONFLICT DO NOTHING`,
		d.Tenant, d.Agent, operation, d.Station, b.Lease, b.Route, d.Revision, digest)
	if err != nil {
		return "", err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return "", err
	}
	if n == 0 {
		var state, leg string
		var matches bool
		err = tx.QueryRowContext(ctx, `SELECT state,coalesce(setup_leg::text,''),
     station_id=$4 AND lease_id=$5 AND route_id=$6 AND request_mac=$7
     FROM v2_identity.manual_calls WHERE tenant_id=$1 AND user_id=$2 AND operation_id=$3`,
			d.Tenant, d.Agent, operation, d.Station, b.Lease, b.Route, digest).Scan(&state, &leg, &matches)
		if errors.Is(err, sql.ErrNoRows) {
			return "", ErrDialPending
		}
		if err != nil {
			return "", err
		}
		if !matches || state == "rejected" {
			return "", ErrDialConflict
		}
		if state != "submitted" {
			return "", ErrDialPending
		}
		return leg, nil
	}
	if err = tx.Commit(); err != nil {
		return "", ErrDialPending
	}

	// Revalidate after the reservation commits. A crash or failed commit
	// leaves the station fenced for reconciliation, including different IDs.
	final, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", ErrDialPending
	}
	defer final.Rollback()
	current, err = readDial(ctx, final, token, "", digits, true)
	if err != nil && !errors.Is(err, ErrDialDenied) {
		return "", ErrDialPending
	}
	state, leg := "rejected", ""
	owned = false
	if err == nil && current == d && b.Current() {
		owned, err = ownsPhone(ctx, final, token, holder, b)
		if err != nil {
			return "", ErrDialPending
		}
	}
	if owned && b.Current() {
		bounded, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		defer cancel()
		leg, err = submit(bounded)
		if err != nil || leg != "" && !idPattern.MatchString(leg) {
			return "", ErrDialPending
		}
		if leg != "" {
			state = "submitted"
		}
	}
	res, err = final.ExecContext(ctx, `UPDATE v2_identity.manual_calls
 SET state=$4,setup_leg=nullif($5::text,'')::uuid,settled_at=clock_timestamp()
 WHERE tenant_id=$1 AND user_id=$2 AND operation_id=$3 AND state='pending'`, d.Tenant, d.Agent, operation, state, leg)
	if err != nil {
		return "", ErrDialPending
	}
	if n, err = res.RowsAffected(); err != nil || n != 1 || final.Commit() != nil {
		return "", ErrDialPending
	}
	if state == "rejected" {
		return "", ErrDialDenied
	}
	return leg, nil
}
