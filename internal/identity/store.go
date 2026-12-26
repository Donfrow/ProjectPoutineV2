package identity

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/mail"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrInvalid  = errors.New("check the tenant, name, email, and password")
	ErrLogin    = errors.New("tenant, sign-in ID or password is incorrect")
	ErrSession  = errors.New("sign in to continue")
	ErrConflict = errors.New("that tenant or email already exists")
	slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$`)
	idPattern   = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
)

type Store struct {
	db            *sql.DB
	principalOnly bool
}

func New(db *sql.DB) *Store { return &Store{db: db} }

// NewSessionReader validates private API sessions without access to tenant
// listings, staff contact details or login credentials (INV-1, INV-3).
func NewSessionReader(db *sql.DB) *Store {
	return &Store{db: db, principalOnly: true}
}

// ActiveTenant checks an operator-provisioned background binding without
// granting the connector a user session or listing other tenants.
func (s *Store) ActiveTenant(ctx context.Context, tenant string) bool {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return false
	}
	defer tx.Rollback()
	if setTenant(ctx, tx, tenant) != nil {
		return false
	}
	var active bool
	return tx.QueryRowContext(ctx, "SELECT active FROM v2_identity.tenants WHERE id=$1", tenant).Scan(&active) == nil && active
}

type Tenant struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type User struct {
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	StationID   string `json:"stationId,omitempty"`
	Removable   bool   `json:"removable,omitempty"`
}

type Staff struct {
	User
	Role string `json:"role"`
}

type Session struct {
	UserID      string `json:"userId"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Role        string `json:"role"`
	TenantID    string `json:"tenantId"`
	TenantSlug  string `json:"tenantSlug"`
	TenantName  string `json:"tenantName"`
}

type AccountInput struct {
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
}

type TenantInput struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Email       string `json:"email"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
}

func Normalize(value string) string { return strings.ToLower(strings.TrimSpace(value)) }

func validAccount(input *AccountInput) bool {
	input.Email = Normalize(input.Email)
	input.DisplayName = strings.TrimSpace(input.DisplayName)
	address, err := mail.ParseAddress(input.Email)
	return err == nil && address.Address == input.Email && len(input.Email) <= 254 &&
		validName(input.DisplayName) && len(input.Password) >= 12 && len(input.Password) <= 256
}

func validName(name string) bool {
	return len(name) <= 120 && utf8.RuneCountInString(name) > 0 && !strings.ContainsAny(name, "\r\n\x00")
}

func hashPassword(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 600000, 32)
}

func credential(password string) (salt, hash []byte, err error) {
	salt = make([]byte, 16)
	if _, err = rand.Read(salt); err != nil {
		return nil, nil, err
	}
	hash, err = hashPassword(password, salt)
	return salt, hash, err
}

func setTenant(ctx context.Context, tx *sql.Tx, tenant string) error {
	_, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant', $1, true)`, tenant)
	return err
}

func (s *Store) CreateTenant(ctx context.Context, input TenantInput, key []byte) (Tenant, error) {
	return s.CreateTenantWithAudit(ctx, input, key, nil)
}

// CreateTenantWithAudit runs the operator's audit insert in the same transaction
// as the initial tenant and account. Idempotent retries do not add another entry.
func (s *Store) CreateTenantWithAudit(ctx context.Context, input TenantInput, key []byte, audit func(*sql.Tx, Tenant) error) (Tenant, error) {
	input.Slug = Normalize(input.Slug)
	input.Name = strings.TrimSpace(input.Name)
	account := AccountInput{Email: input.Email, DisplayName: input.DisplayName, Password: input.Password}
	if !slugPattern.MatchString(input.Slug) || !validName(input.Name) || !validAccount(&account) {
		return Tenant{}, ErrInvalid
	}
	input.Email, input.DisplayName = account.Email, account.DisplayName
	canonical, err := json.Marshal(input)
	if err != nil {
		return Tenant{}, err
	}
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(canonical)
	fingerprint := mac.Sum(nil)
	salt, hash, err := credential(input.Password)
	if err != nil {
		return Tenant{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Tenant{}, err
	}
	defer tx.Rollback()
	t := Tenant{Slug: input.Slug, Name: input.Name}
	err = tx.QueryRowContext(ctx, `INSERT INTO v2_identity.tenants (slug,name,provision_digest)
		VALUES ($1,$2,$3) ON CONFLICT (slug) DO NOTHING RETURNING id::text`, t.Slug, t.Name, fingerprint).Scan(&t.ID)
	if errors.Is(err, sql.ErrNoRows) {
		var previous []byte
		err = tx.QueryRowContext(ctx, `SELECT id::text, name, provision_digest FROM v2_identity.tenants WHERE slug=$1`, t.Slug).
			Scan(&t.ID, &t.Name, &previous)
		if err != nil {
			return Tenant{}, err
		}
		if !hmac.Equal(previous, fingerprint) {
			return Tenant{}, ErrConflict
		}
		return t, tx.Commit()
	}
	if err != nil {
		return Tenant{}, err
	}
	if err = setTenant(ctx, tx, t.ID); err != nil {
		return Tenant{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO v2_identity.users (tenant_id,email,display_name,role,salt,password_hash)
		VALUES ($1,$2,$3,'admin',$4,$5)`, t.ID, input.Email, input.DisplayName, salt, hash)
	if err != nil {
		return Tenant{}, err
	}
	if audit != nil {
		if err := audit(tx, t); err != nil {
			return Tenant{}, err
		}
	}
	return t, tx.Commit()
}

func (s *Store) Tenants(ctx context.Context) ([]Tenant, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id::text,slug,name FROM v2_identity.tenants ORDER BY slug LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Tenant, 0)
	for rows.Next() {
		var item Tenant
		if err := rows.Scan(&item.ID, &item.Slug, &item.Name); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) CreateAgent(ctx context.Context, tenant string, input AccountInput) (User, error) {
	return s.createUser(ctx, tenant, input, "agent", nil)
}

// CreateAgentForAdmin binds the station write to a live signed-in admin.
func (s *Store) CreateAgentForAdmin(ctx context.Context, token string, input AccountInput) (User, error) {
	tenant, fingerprint, ok := sessionKey(token)
	if !ok {
		return User{}, ErrSession
	}
	return s.createUser(ctx, tenant, input, "agent", fingerprint[:])
}

// StationUnavailable also covers a quota decrease racing the last seat.
func StationUnavailable(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "P7147"
}

func (s *Store) CreateStaff(ctx context.Context, tenant string, input AccountInput, role string) (Staff, error) {
	if role != "supervisor" && role != "reporting" && role != "quality" {
		return Staff{}, ErrInvalid
	}
	user, err := s.createUser(ctx, tenant, input, role, nil)
	return Staff{User: user, Role: role}, err
}

func (s *Store) createUser(ctx context.Context, tenant string, input AccountInput, role string, adminFingerprint []byte) (User, error) {
	if !validAccount(&input) {
		return User{}, ErrInvalid
	}
	salt, hash, err := credential(input.Password)
	if err != nil {
		return User{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()
	if err := setTenant(ctx, tx, tenant); err != nil {
		return User{}, err
	}
	if adminFingerprint != nil {
		// Hashing and a concurrent lifecycle change can outlast a session.
		// Recheck after the tenant lock, then keep logout behind the insert.
		if _, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,963634))`, tenant); err != nil {
			return User{}, err
		}
		var authorized bool
		if err = tx.QueryRowContext(ctx, `SELECT v2_identity.lock_admin_session($1)`, adminFingerprint).Scan(&authorized); err != nil {
			return User{}, err
		}
		if !authorized {
			return User{}, ErrSession
		}
	}
	u := User{Email: input.Email, DisplayName: input.DisplayName}
	err = tx.QueryRowContext(ctx, `INSERT INTO v2_identity.users (tenant_id,email,display_name,role,salt,password_hash)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (tenant_id,email) DO NOTHING RETURNING id::text`,
		tenant, input.Email, input.DisplayName, role, salt, hash).Scan(&u.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrConflict
	}
	if err != nil {
		return User{}, err
	}
	if role == "agent" {
		err = tx.QueryRowContext(ctx, `SELECT id FROM v2_identity.agent_stations WHERE tenant_id=$1 AND user_id=$2`,
			tenant, u.ID).Scan(&u.StationID)
		if err != nil {
			return User{}, err
		}
	}
	return u, tx.Commit()
}

func (s *Store) Staff(ctx context.Context, tenant string) ([]Staff, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := setTenant(ctx, tx, tenant); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,email,display_name,role FROM v2_identity.users
		WHERE tenant_id=$1 AND active AND role IN ('supervisor','reporting','quality') ORDER BY display_name,id LIMIT 100`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	staff := make([]Staff, 0)
	for rows.Next() {
		var person Staff
		if err := rows.Scan(&person.ID, &person.Email, &person.DisplayName, &person.Role); err != nil {
			return nil, err
		}
		staff = append(staff, person)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return staff, tx.Commit()
}

func (s *Store) Agents(ctx context.Context, tenant string) ([]User, error) {
	return s.agents(ctx, tenant, nil)
}

type AgentDirectory struct {
	Agents           []User `json:"agents"`
	StationCount     int    `json:"stationCount"`
	StationLimit     int    `json:"stationLimit"`
	LifecycleEnabled bool   `json:"lifecycleEnabled"`
}

// Read the total and visible page at one snapshot. A full page of agents
// must not be mistaken for a full tenant, or a partial page for free seats.
func (s *Store) AgentDirectory(ctx context.Context, session Session, lifecycle bool, ids []string) (AgentDirectory, error) {
	if session.Role != "admin" {
		return AgentDirectory{}, ErrSession
	}
	tenant := session.TenantID
	if ids != nil && !validAgentPage(ids) {
		return AgentDirectory{}, ErrInvalid
	}
	out := AgentDirectory{Agents: []User{}}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = setTenant(ctx, tx, tenant); err != nil {
		return out, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT used, maximum FROM v2_identity.station_capacity()`).Scan(&out.StationCount, &out.StationLimit); err != nil {
		return out, err
	}
	ready := "false"
	if lifecycle {
		if err = tx.QueryRowContext(ctx, `SELECT v2_identity.can_retire_agent($1)`, session.UserID).Scan(&out.LifecycleEnabled); err != nil {
			return out, err
		}
		if out.LifecycleEnabled {
			ready = "v2_identity.station_removal_ready(u.id)"
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT u.id,u.email,u.display_name,s.id,`+ready+`
		FROM v2_identity.users u LEFT JOIN v2_identity.agent_stations s ON (u.tenant_id,u.id)=(s.tenant_id,s.user_id)
		WHERE u.tenant_id=$1 AND u.role='agent' AND u.active
		AND ($2::text[] IS NULL OR u.id=ANY($2::text[]::uuid[]))
		ORDER BY u.display_name,u.id LIMIT $3`, tenant, ids, AgentPageSize)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var u User
		if err = rows.Scan(&u.ID, &u.Email, &u.DisplayName, &u.StationID, &u.Removable); err != nil {
			return out, err
		}
		out.Agents = append(out.Agents, u)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

// CAP-1. Resolve a bounded set of policy members beyond the first directory
// page without granting any additional identity columns to Routing.
const AgentPageSize = 100

func validAgentPage(ids []string) bool {
	if len(ids) == 0 || len(ids) > AgentPageSize {
		return false
	}
	for _, id := range ids {
		if !idPattern.MatchString(id) {
			return false
		}
	}
	return true
}

func (s *Store) AgentsByID(ctx context.Context, tenant string, ids []string) ([]User, error) {
	if !validAgentPage(ids) {
		return nil, ErrInvalid
	}
	return s.agents(ctx, tenant, ids)
}

func (s *Store) agents(ctx context.Context, tenant string, ids []string) ([]User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := setTenant(ctx, tx, tenant); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id::text,email,display_name FROM v2_identity.users
		WHERE tenant_id=$1 AND role='agent' AND active
		AND ($2::text[] IS NULL OR id=ANY($2::text[]::uuid[]))
		ORDER BY display_name,id LIMIT $3`, tenant, ids, AgentPageSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]User, 0)
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.Email, &u.DisplayName); err != nil {
			return nil, err
		}
		result = append(result, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, tx.Commit()
}

// SEC-1. Email addresses and tenant-local login IDs use disjoint namespaces.
// Reuse the same check after the password hash and tenant lock. A concurrent
// rename must invalidate an old login ID before a new session can be issued.
const currentLogin = `(u.email=$2 OR u.id=(SELECT a.user_id FROM v2_identity.login_aliases a
    WHERE a.tenant_id=$1 AND a.login_id=$2 AND a.is_current))`

func (s *Store) Login(ctx context.Context, slug, email, password string) (Session, string, error) {
	slug, email = Normalize(slug), Normalize(email)
	if !slugPattern.MatchString(slug) || len(email) > 254 || len(password) > 256 {
		return Session{}, "", ErrLogin
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, "", err
	}
	defer tx.Rollback()
	var session Session
	session.TenantSlug = slug
	err = tx.QueryRowContext(ctx, `SELECT id::text,name FROM v2_identity.tenants WHERE slug=$1 AND active`, slug).
		Scan(&session.TenantID, &session.TenantName)
	foundTenant := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Session{}, "", err
	}
	salt, expected := make([]byte, 16), make([]byte, 32)
	if foundTenant {
		if err := setTenant(ctx, tx, session.TenantID); err != nil {
			return Session{}, "", err
		}
		err = tx.QueryRowContext(ctx, `SELECT id::text,email,display_name,role,salt,password_hash FROM v2_identity.users u
			WHERE tenant_id=$1 AND active AND `+currentLogin, session.TenantID, email).
			Scan(&session.UserID, &session.Email, &session.DisplayName, &session.Role, &salt, &expected)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Session{}, "", err
		}
	}
	hash, err := hashPassword(password, salt)
	if err != nil {
		return Session{}, "", err
	}
	if !hmac.Equal(hash, expected) || session.UserID == "" {
		return Session{}, "", ErrLogin
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return Session{}, "", err
	}
	token := session.TenantID + "." + base64.RawURLEncoding.EncodeToString(secret)
	tokenHash := sha256.Sum256([]byte(token))
	// A lifecycle change may have committed during password verification.
	// Share the Router's tenant fence only for the final issuance.
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended(($1::uuid)::text,963634))", session.TenantID); err != nil {
		return Session{}, "", err
	}
	var current bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_identity.tenants t JOIN v2_identity.users u ON u.tenant_id=t.id
	 WHERE t.id=$1 AND t.active AND u.id=$3 AND u.active AND u.role=$4 AND u.password_hash=$5 AND `+currentLogin+`)`,
		session.TenantID, email, session.UserID, session.Role, expected).Scan(&current); err != nil {
		return Session{}, "", err
	}
	if !current {
		return Session{}, "", ErrLogin
	}
	// Clear expired sessions from this tenant in the same scoped transaction.
	if _, err := tx.ExecContext(ctx, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash IN
		(SELECT token_hash FROM v2_identity.sessions WHERE tenant_id=$1 AND expires_at<=clock_timestamp() ORDER BY expires_at,token_hash LIMIT 100)`, session.TenantID); err != nil {
		return Session{}, "", err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO v2_identity.sessions (tenant_id,token_hash,user_id,expires_at)
		VALUES ($1,$2,$3,clock_timestamp()+interval '8 hours')`, session.TenantID, tokenHash[:], session.UserID)
	if err != nil {
		return Session{}, "", err
	}
	return session, token, tx.Commit()
}

func sessionKey(token string) (string, [32]byte, bool) {
	tenant, key, ok := strings.Cut(token, ".")
	return tenant, sha256.Sum256([]byte(token)), ok && idPattern.MatchString(tenant) && len(key) == 43
}

func (s *Store) Session(ctx context.Context, token string) (Session, error) {
	tenant, hash, ok := sessionKey(token)
	if !ok {
		return Session{}, ErrSession
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Session{}, err
	}
	defer tx.Rollback()
	if err := setTenant(ctx, tx, tenant); err != nil {
		return Session{}, err
	}
	session := Session{TenantID: tenant}
	const principal = ` FROM v2_identity.sessions x
		JOIN v2_identity.users u ON (u.tenant_id,u.id)=(x.tenant_id,x.user_id) `
	const valid = ` WHERE x.tenant_id=$1 AND x.token_hash=$2 AND x.expires_at>clock_timestamp() AND u.active `
	if s.principalOnly {
		err = tx.QueryRowContext(ctx, `SELECT u.id::text,u.role`+principal+valid+`AND v2_identity.routing_active()`, tenant, hash[:]).
			Scan(&session.UserID, &session.Role)
	} else {
		err = tx.QueryRowContext(ctx, `SELECT u.id::text,u.email,u.display_name,u.role,t.slug,t.name`+principal+
			`JOIN v2_identity.tenants t ON t.id=x.tenant_id`+valid+`AND t.active`, tenant, hash[:]).
			Scan(&session.UserID, &session.Email, &session.DisplayName, &session.Role, &session.TenantSlug, &session.TenantName)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrSession
	}
	if err != nil {
		return Session{}, err
	}
	return session, tx.Commit()
}

func (s *Store) Logout(ctx context.Context, token string) error {
	tenant, hash, ok := sessionKey(token)
	if !ok {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setTenant(ctx, tx, tenant); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND token_hash=$2`, tenant, hash[:]); err != nil {
		return err
	}
	return tx.Commit()
}
