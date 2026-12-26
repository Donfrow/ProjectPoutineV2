package identity

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"regexp"
	"time"
)

var (
	ErrPhoneConflict = errors.New("phone control changed or work is still active")
	phoneHolder      = regexp.MustCompile("^[a-f0-9]{64}$")
)

type PhoneRequest struct {
	// The HTTP handler compares these with the current cookie identity.
	// Neither value is an authority for the station or database scope.
	TenantID   string `json:"tenantId"`
	UserID     string `json:"userId"`
	Action     string `json:"action"`
	Holder     string `json:"holder"`
	Generation string `json:"generation,omitempty"`
}

func (p PhoneRequest) valid() bool {
	if !phoneHolder.MatchString(p.Holder) {
		return false
	}
	switch p.Action {
	case "status", "acquire":
		return p.Generation == ""
	case "renew", "release", "takeover":
		return idPattern.MatchString(p.Generation)
	}
	return false
}

type PhoneStatus struct {
	State      string     `json:"state"`
	Generation string     `json:"generation,omitempty"`
	ExpiresAt  *time.Time `json:"expiresAt,omitempty"`
	CanRelease bool       `json:"canRelease"`
}

// PhoneLease authenticates both a browser session and an ephemeral tab. The
// station and agent are always resolved from the session inside Identity.
func (s *Store) PhoneLease(ctx context.Context, token string, p PhoneRequest) (PhoneStatus, error) {
	if !p.valid() {
		return PhoneStatus{}, ErrInvalid
	}
	tenant, key, ok := sessionKey(token)
	if !ok {
		return PhoneStatus{}, ErrSession
	}
	proof := sha256.Sum256([]byte(p.Holder))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return PhoneStatus{}, err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true)`, tenant); err != nil {
		return PhoneStatus{}, err
	}
	var out PhoneStatus
	err = tx.QueryRowContext(ctx, `SELECT status,coalesce(generation::text,''),expires_at,safe
 FROM v2_identity.phone_action($1,$2,$3,nullif($4::text,'')::uuid)`, key[:], proof[:], p.Action, p.Generation).Scan(&out.State, &out.Generation, &out.ExpiresAt, &out.CanRelease)
	if err != nil {
		return PhoneStatus{}, err
	}
	switch out.State {
	case "session":
		return PhoneStatus{}, ErrSession
	case "conflict":
		return PhoneStatus{}, ErrPhoneConflict
	case "free", "busy", "mine":
		if err = tx.Commit(); err != nil {
			return PhoneStatus{}, err
		}
		return out, nil
	default:
		return PhoneStatus{}, ErrDialDenied
	}
}

func ownsPhone(ctx context.Context, tx *sql.Tx, token, holder string, b ManualBinding) (bool, error) {
	tenant, key, ok := sessionKey(token)
	if !ok || tenant != b.Decision.Tenant || !phoneHolder.MatchString(holder) {
		return false, nil
	}
	proof := sha256.Sum256([]byte(holder))
	var owned bool
	err := tx.QueryRowContext(ctx, `SELECT v2_identity.owns_phone($1,$2,$3,$4,$5)`,
		key[:], b.Decision.Agent, b.Decision.Station, proof[:], b.Lease).Scan(&owned)
	return owned, err
}
