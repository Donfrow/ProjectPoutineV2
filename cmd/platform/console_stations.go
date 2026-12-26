package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const stationPageSize = 50

type consoleStation struct {
	StationID             string `json:"stationId"`
	UserID                string `json:"userId"`
	DisplayName           string `json:"displayName"`
	Email                 string `json:"email"`
	ExtensionID           string `json:"extensionId"`
	Extension             string `json:"extension"`
	Realm                 string `json:"realm"`
	Registration          string `json:"registration"`
	ObservedAt            string `json:"observedAt"`
	RegistrationExpiresAt string `json:"registrationExpiresAt"`
	LeaseGeneration       string `json:"leaseGeneration"`
	LeaseExpiresAt        string `json:"leaseExpiresAt"`
	CanRelease            bool   `json:"canRelease"`
}

type stationPage struct {
	Items []consoleStation `json:"items"`
	Next  string           `json:"next"`
	AsOf  time.Time        `json:"asOf"`
}

type stationFilter struct {
	tenant, search, registration, after string
}

// The cursor only identifies a position within one query. Authorization and
// tenant scoping are checked afresh for each request.
func (f stationFilter) cursor(key string) string {
	scope := sha256.Sum256([]byte(f.tenant + "\x00" + f.search + "\x00" + f.registration))
	return base64.RawURLEncoding.EncodeToString(append(scope[:], key...))
}

func parseStationFilter(tenant, raw string) (stationFilter, bool) {
	f := stationFilter{tenant: tenant}
	if len(raw) > 2048 {
		return f, false
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return f, false
	}
	for k, v := range q {
		if len(v) != 1 || (k != "q" && k != "registration" && k != "after") {
			return f, false
		}
	}
	term := q.Get("q")
	if !utf8.ValidString(term) || utf8.RuneCountInString(term) > 120 || strings.IndexFunc(term, unicode.IsControl) >= 0 {
		return f, false
	}
	f.search = strings.TrimSpace(term)
	f.registration = q.Get("registration")
	switch f.registration {
	case "", "registered", "unregistered", "unknown":
	default:
		return f, false
	}
	if q.Has("after") {
		p, err := base64.RawURLEncoding.DecodeString(q.Get("after"))
		if err != nil || len(p) != sha256.Size+37 {
			return f, false
		}
		f.after = string(p[sha256.Size:])
		if (f.after[0] != 's' && f.after[0] != 'e') || !uuidPattern.MatchString(f.after[1:]) || q.Get("after") != f.cursor(f.after) {
			return f, false
		}
	}
	return f, true
}

func stationTime(t sql.NullTime) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Format(time.RFC3339Nano)
}

func listConsoleStations(ctx context.Context, tx *sql.Tx, f stationFilter) (stationPage, error) {
	page := stationPage{Items: make([]consoleStation, 0, stationPageSize)}
	rows, err := tx.QueryContext(ctx, `SELECT row_key,coalesce(station_id::text,''),coalesce(user_id::text,''),coalesce(display_name,''),
 coalesce(email,''),coalesce(extension_id::text,''),coalesce(extension,''),coalesce(realm,''),proof,seen,expires,
 coalesce(lease_generation::text,''),lease_expires,can_release
 FROM v2_identity.console_station_page($1,$2,$3,$4) ORDER BY row_key`, f.tenant, f.search, f.registration, f.after)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	var last string
	for rows.Next() {
		if len(page.Items) == stationPageSize {
			page.Next = f.cursor(last)
			break
		}
		var item consoleStation
		var seen, expires, lease sql.NullTime
		if err = rows.Scan(&last, &item.StationID, &item.UserID, &item.DisplayName, &item.Email, &item.ExtensionID, &item.Extension, &item.Realm,
			&item.Registration, &seen, &expires, &item.LeaseGeneration, &lease, &item.CanRelease); err != nil {
			return page, err
		}
		item.ObservedAt = stationTime(seen)
		item.RegistrationExpiresAt = stationTime(expires)
		item.LeaseExpiresAt = stationTime(lease)
		page.Items = append(page.Items, item)
	}
	if err = rows.Close(); err != nil {
		return page, err
	}
	return page, rows.Err()
}

func (page *stationPage) expire() {
	for i := range page.Items {
		item := &page.Items[i]
		if deadline, _ := time.Parse(time.RFC3339Nano, item.RegistrationExpiresAt); !deadline.After(page.AsOf) {
			item.Registration = "unknown"
		}
		if deadline, _ := time.Parse(time.RFC3339Nano, item.LeaseExpiresAt); !deadline.After(page.AsOf) {
			item.LeaseGeneration = ""
			item.LeaseExpiresAt = ""
			item.CanRelease = false
		}
	}
}

type stationRelease struct {
	Generation string `json:"generation"`
	Reason     string `json:"reason"`
}

func (app *application) consoleStations(w http.ResponseWriter, r *http.Request) {
	if len(r.CookiesNamed(systemCookie)) > 1 || len(r.Header.Values("Authorization")) != 0 ||
		len(r.Header.Values("Origin")) > 1 || len(r.Header.Values("Content-Type")) > 1 {
		writeError(w, errAccess)
		return
	}
	actor, ok := app.requireSystemAccount(w, r, false)
	if !ok {
		return
	}
	if !consoleAllowed(actor.Role, "telephony") {
		writeError(w, errAccess)
		return
	}
	tenant, station := r.PathValue("tenant"), r.PathValue("station")
	release := r.Method == http.MethodPost
	f, valid := parseStationFilter(tenant, r.URL.RawQuery)
	if r.URL.RawPath != "" || r.URL.ForceQuery || !uuidPattern.MatchString(tenant) || !valid ||
		(release && (!uuidPattern.MatchString(station) || r.URL.RawQuery != "")) || (!release && r.ContentLength != 0) {
		write(w, 400, map[string]string{"error": "Check the tenant, station and filters."})
		return
	}
	var input stationRelease
	if release {
		if !decodeBounded(w, r, &input, 512) {
			return
		}
		if !uuidPattern.MatchString(input.Generation) || (input.Reason != "stuck" && input.Reason != "security") {
			write(w, 400, map[string]string{"error": "Select a current lease and a reason for release."})
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	s := &app.systemAccounts
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		writeError(w, err)
		return
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `SELECT set_config('app.current_tenant',$1,true),set_config('lock_timeout','2s',true)`, tenant); err != nil {
		writeError(w, err)
		return
	}
	var page stationPage
	var released bool
	if release {
		// The database checks operator access after the tenant lock, compares the
		// lease generation, checks work and appends the audit event atomically.
		err = tx.QueryRowContext(ctx, `SELECT v2_identity.console_release_phone($1,$2,$3,$4,$5,$6)`,
			tenant, station, input.Generation, actor.Username, actor.revision, input.Reason).Scan(&released)
	} else {
		page, err = listConsoleStations(ctx, tx, f)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	// No data or mutation may leave the transaction after a role change,
	// password reset, sign-out or session expiry during a database wait.
	var active bool
	err = tx.QueryRowContext(ctx, `SELECT true FROM v2_identity.system_accounts WHERE username=$1 AND revision=$2 AND enabled
  AND NOT must_change AND access_role IN ('owner','telephony') FOR SHARE`, actor.Username, actor.revision).Scan(&active)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, errAccess)
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	if !release {
		err = tx.QueryRowContext(ctx, `SELECT clock_timestamp() FROM v2_identity.tenants WHERE id=$1`, tenant).Scan(&page.AsOf)
		if errors.Is(err, sql.ErrNoRows) {
			write(w, 404, map[string]string{"error": "Tenant unavailable."})
			return
		}
		if err != nil {
			writeError(w, err)
			return
		}
		page.AsOf = page.AsOf.UTC()
		page.expire()
	}
	cookie, _ := r.Cookie(systemCookie)
	s.mu.Lock()
	session, ok := s.sessions[cookie.Value]
	valid = ok && session.Username == actor.Username && session.revision == actor.revision && time.Now().Before(session.expires)
	if valid {
		err = tx.Commit()
	}
	s.mu.Unlock()
	if !valid {
		write(w, 401, map[string]string{"error": "System Admin sign-in required"})
		return
	}
	if err != nil {
		writeError(w, err)
		return
	}
	if !release {
		write(w, 200, page)
		return
	}
	if !released {
		write(w, 409, map[string]string{"error": "Release blocked. Refresh the lease and check tenant status, assigned work and pending calls."})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
