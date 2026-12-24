package main

import (
	"database/sql"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
)

type adminProfile struct{ first, last, email string }

var adminMailLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func normalizedAdminProfile(first, last, email string) (adminProfile, bool) {
	p := adminProfile{strings.TrimSpace(first), strings.TrimSpace(last), strings.TrimSpace(email)}
	for _, name := range []string{p.first, p.last} {
		if name == "" || utf8.RuneCountInString(name) > 80 || strings.IndexFunc(name, unicode.IsControl) >= 0 ||
			!strings.ContainsFunc(name, unicode.IsLetter) {
			return adminProfile{}, false
		}
	}
	if len(p.email) > 254 || strings.ContainsFunc(p.email, func(c rune) bool { return c < '!' || c > '~' }) {
		return adminProfile{}, false
	}
	p.email = strings.ToLower(p.email)
	a, err := mail.ParseAddress(p.email)
	if err != nil || a.Name != "" || a.Address != p.email {
		return adminProfile{}, false
	}
	local, domain, _ := strings.Cut(p.email, "@")
	if len(local) > 64 || !strings.Contains(domain, ".") {
		return adminProfile{}, false
	}
	for _, label := range strings.Split(domain, ".") {
		if !adminMailLabel.MatchString(label) {
			return adminProfile{}, false
		}
	}
	return p, true
}

func invalidAdminProfile(w http.ResponseWriter) {
	write(w, 422, map[string]string{"error": "Enter a first and last name, each up to 80 characters, and a valid email address."})
}

// Serialize with access changes and recheck ownership after acquiring the lock.
func lockProfileOwner(w http.ResponseWriter, r *http.Request, tx *sql.Tx, actor string) bool {
	if _, err := tx.ExecContext(r.Context(), "SELECT pg_advisory_xact_lock(8732547321)"); err != nil {
		writeError(w, err)
		return false
	}
	var authorized bool
	if err := tx.QueryRowContext(r.Context(), `SELECT EXISTS(SELECT FROM v2_identity.system_accounts
 WHERE username=$1 AND enabled AND access_role='owner' AND NOT must_change)`, actor).Scan(&authorized); err != nil {
		writeError(w, err)
		return false
	}
	if !authorized {
		writeError(w, errAccess)
		return false
	}
	return true
}

func (app *application) updateSystemProfile(w http.ResponseWriter, r *http.Request) {
	actor, ok := app.consoleAccess(w, r, "accounts")
	if !ok {
		return
	}
	var in struct {
		Username  string `json:"username"`
		Version   string `json:"version"`
		FirstName string `json:"firstName"`
		LastName  string `json:"lastName"`
		Email     string `json:"email"`
	}
	if !decode(w, r, &in) {
		return
	}
	if !systemName.MatchString(in.Username) || in.Version == "" {
		writeError(w, errInput)
		return
	}
	p, valid := normalizedAdminProfile(in.FirstName, in.LastName, in.Email)
	if !valid {
		invalidAdminProfile(w)
		return
	}
	ctx := r.Context()
	tx, err := app.systemAccounts.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, err)
		return
	}
	defer tx.Rollback()
	if !lockProfileOwner(w, r, tx, actor) {
		return
	}
	// Session validity depends only on security revision. Any access, password or
	// profile edit still advances the combined version checked by both editors.
	var version string
	err = tx.QueryRowContext(ctx, `UPDATE v2_identity.system_accounts
 SET first_name=$1,last_name=$2,email=$3,profile_revision=profile_revision+1
 WHERE username=$4 AND (revision+profile_revision)::text=$5
 RETURNING (revision+profile_revision)::text`, p.first, p.last, p.email, in.Username, in.Version).Scan(&version)
	var pgErr *pgconn.PgError
	if errors.Is(err, sql.ErrNoRows) {
		write(w, 409, map[string]string{"error": "Account changed. Refresh the list before editing again."})
		return
	}
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		write(w, 409, map[string]string{"error": "Email address already exists."})
		return
	}
	if err == nil {
		err = consoleAudit(ctx, tx, actor, "account.profile", "", in.Username)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, 200, map[string]any{"updated": true, "version": version})
}
