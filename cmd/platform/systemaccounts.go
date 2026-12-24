package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const systemCookie = "__Host-poutine-system"

var systemName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{2,63}$`)

type systemAccount struct {
	FirstName  string `json:"firstName"`
	LastName   string `json:"lastName"`
	Email      string `json:"email"`
	Role       string `json:"role"`
	Enabled    bool   `json:"enabled"`
	Version    string `json:"version"`
	Username   string `json:"username"`
	MustChange bool   `json:"mustChange"`
	revision   int64
	expires    time.Time
}

type systemAccounts struct {
	db       *sql.DB
	mu       sync.Mutex
	sessions map[string]systemAccount
}

func (app *application) systemRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/system/login", app.systemLogin)
	mux.HandleFunc("GET /api/system/session", func(w http.ResponseWriter, r *http.Request) {
		if a, ok := app.requireSystemAccount(w, r, true); ok {
			write(w, 200, a)
		}
	})
	mux.HandleFunc("POST /api/system/logout", func(w http.ResponseWriter, r *http.Request) {
		app.endSystemSession(w, r)
		write(w, 200, struct{}{})
	})
	mux.HandleFunc("POST /api/system/password", app.systemPassword)
	mux.HandleFunc("GET /api/system/users", app.systemUsers)
	mux.HandleFunc("POST /api/system/users", app.systemUsers)
	mux.HandleFunc("POST /api/system/profile", app.updateSystemProfile)
}

func (app *application) endSystemSession(w http.ResponseWriter, r *http.Request) {
	s := &app.systemAccounts
	if c, err := r.Cookie(systemCookie); err == nil {
		s.mu.Lock()
		delete(s.sessions, c.Value)
		s.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: systemCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
}

func (app *application) issueSystemSession(w http.ResponseWriter, r *http.Request, a systemAccount) {
	s := &app.systemAccounts
	var raw [32]byte
	rand.Read(raw[:])
	key := hex.EncodeToString(raw[:])
	now := time.Now()
	a.expires = now.Add(8 * time.Hour)
	if a.MustChange {
		a.expires = now.Add(10 * time.Minute)
	}
	s.mu.Lock()
	if s.sessions == nil {
		s.sessions = make(map[string]systemAccount)
	}
	if c, err := r.Cookie(systemCookie); err == nil {
		delete(s.sessions, c.Value)
	}
	for k, v := range s.sessions {
		if !now.Before(v.expires) || (v.Username == a.Username && v.revision < a.revision) {
			delete(s.sessions, k)
		}
	}
	if len(s.sessions) >= 4096 {
		s.mu.Unlock()
		writeError(w, errBusy)
		return
	}
	s.sessions[key] = a
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: systemCookie, Value: key, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	write(w, 200, a)
}

func (app *application) requireSystemAccount(w http.ResponseWriter, r *http.Request, allowTemporary bool) (systemAccount, bool) {
	s := &app.systemAccounts
	var a systemAccount
	if c, err := r.Cookie(systemCookie); err == nil {
		s.mu.Lock()
		a = s.sessions[c.Value]
		s.mu.Unlock()
	}
	if time.Now().Before(a.expires) {
		var rev int64
		err := s.db.QueryRowContext(r.Context(), "SELECT revision,must_change,access_role,enabled,(revision+profile_revision)::text,first_name,last_name,email FROM v2_identity.system_accounts WHERE username=$1 AND enabled", a.Username).Scan(&rev, &a.MustChange, &a.Role, &a.Enabled, &a.Version, &a.FirstName, &a.LastName, &a.Email)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			writeError(w, err)
			return systemAccount{}, false
		}
		if err == nil && rev == a.revision {
			if a.MustChange && !allowTemporary {
				writeError(w, errAccess)
				return systemAccount{}, false
			}
			return a, true
		}
	}
	write(w, 401, map[string]string{"error": "System Admin sign-in required"})
	return systemAccount{}, false
}

type systemCredentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (app *application) systemLogin(w http.ResponseWriter, r *http.Request) {
	var input systemCredentials
	if !decode(w, r, &input) {
		return
	}
	a := systemAccount{Username: strings.ToLower(strings.TrimSpace(input.Username))}
	if !systemName.MatchString(a.Username) || len(input.Password) == 0 || len(input.Password) > 72 {
		writeError(w, errInput)
		return
	}
	if !app.attempts.allow(a.Username) {
		writeError(w, errBusy)
		return
	}
	if !app.acquireHash(w) {
		return
	}
	defer func() { <-app.hashSlots }()
	var hash string
	err := app.systemAccounts.db.QueryRowContext(r.Context(), "SELECT password_hash,revision,must_change,access_role,enabled,(revision+profile_revision)::text,first_name,last_name,email FROM v2_identity.system_accounts WHERE username=$1 AND enabled", a.Username).Scan(&hash, &a.revision, &a.MustChange, &a.Role, &a.Enabled, &a.Version, &a.FirstName, &a.LastName, &a.Email)
	if errors.Is(err, sql.ErrNoRows) {
		// Spend the same bcrypt cost even for unknown usernames.
		_, _ = bcrypt.GenerateFromPassword([]byte(input.Password), 12)
	} else if err != nil {
		writeError(w, err)
		return
	}
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(input.Password)) != nil {
		write(w, 401, map[string]string{"error": "Invalid username or password"})
		return
	}
	app.issueSystemSession(w, r, a)
}

func validSystemPassword(p string) bool { return len(strings.TrimSpace(p)) >= 12 && len(p) <= 72 }

func (app *application) systemPassword(w http.ResponseWriter, r *http.Request) {
	a, ok := app.requireSystemAccount(w, r, true)
	if !ok {
		return
	}
	var input struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
	}
	if !decode(w, r, &input) {
		return
	}
	if !validSystemPassword(input.New) || input.New == input.Current || len(input.Current) > 72 {
		write(w, 422, map[string]string{"error": "Choose a different password of 12 to 72 bytes."})
		return
	}
	if !app.attempts.allow("change:" + a.Username) {
		writeError(w, errBusy)
		return
	}
	if !app.acquireHash(w) {
		return
	}
	defer func() { <-app.hashSlots }()
	db := app.systemAccounts.db
	var old string
	err := db.QueryRowContext(r.Context(), "SELECT password_hash FROM v2_identity.system_accounts WHERE username=$1 AND revision=$2", a.Username, a.revision).Scan(&old)
	if err != nil {
		writeError(w, err)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(old), []byte(input.Current)) != nil {
		write(w, 403, map[string]string{"error": "Current password is incorrect."})
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.New), 12)
	if err != nil {
		writeError(w, err)
		return
	}
	err = db.QueryRowContext(r.Context(), "UPDATE v2_identity.system_accounts SET password_hash=$1,must_change=false,revision=revision+1 WHERE username=$2 AND revision=$3 RETURNING revision,(revision+profile_revision)::text", string(hash), a.Username, a.revision).Scan(&a.revision, &a.Version)
	if err != nil {
		writeError(w, err)
		return
	}
	a.MustChange = false
	app.issueSystemSession(w, r, a)
}

func (app *application) systemUsers(w http.ResponseWriter, r *http.Request) {
	actor, ok := app.consoleAccess(w, r, "accounts")
	if !ok {
		return
	}
	db := app.systemAccounts.db
	if r.Method == "GET" {
		rows, err := db.QueryContext(r.Context(), "SELECT username,must_change,access_role,enabled,(revision+profile_revision)::text,first_name,last_name,email FROM v2_identity.system_accounts ORDER BY username")
		if err != nil {
			writeError(w, err)
			return
		}
		defer rows.Close()
		users := []systemAccount{}
		for rows.Next() {
			var a systemAccount
			if err := rows.Scan(&a.Username, &a.MustChange, &a.Role, &a.Enabled, &a.Version, &a.FirstName, &a.LastName, &a.Email); err != nil {
				writeError(w, err)
				return
			}
			users = append(users, a)
		}
		if err := rows.Err(); err != nil {
			writeError(w, err)
			return
		}
		write(w, 200, map[string]any{"users": users})
		return
	}
	var input struct {
		Username  string `json:"username"`
		Password  string `json:"password"`
		Role      string `json:"role"`
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		Email     string `json:"email"`
	}
	if !decode(w, r, &input) {
		return
	}
	profile, valid := normalizedAdminProfile(input.FirstName, input.LastName, input.Email)
	if !valid {
		invalidAdminProfile(w)
		return
	}
	if !consoleRole(input.Role) {
		writeError(w, errInput)
		return
	}
	name := strings.ToLower(strings.TrimSpace(input.Username))
	if !systemName.MatchString(name) || !validSystemPassword(input.Password) {
		writeError(w, errInput)
		return
	}
	if !app.acquireHash(w) {
		return
	}
	defer func() { <-app.hashSlots }()
	hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), 12)
	if err != nil {
		writeError(w, err)
		return
	}
	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		writeError(w, err)
		return
	}
	defer tx.Rollback()
	if !lockProfileOwner(w, r, tx, actor) {
		return
	}
	result, err := tx.ExecContext(r.Context(), "INSERT INTO v2_identity.system_accounts(username,password_hash,created_by,access_role,first_name,last_name,email) VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT DO NOTHING", name, string(hash), actor, input.Role, profile.first, profile.last, profile.email)
	if err != nil {
		writeError(w, err)
		return
	}
	if n, _ := result.RowsAffected(); n == 0 {
		write(w, 409, map[string]string{"error": "Username or email address already exists."})
		return
	}
	if err = consoleAudit(r.Context(), tx, actor, "account.create."+input.Role, "", name); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, 201, systemAccount{Username: name, MustChange: true, Role: input.Role, Enabled: true, Version: "1", FirstName: profile.first, LastName: profile.last, Email: profile.email})
}
