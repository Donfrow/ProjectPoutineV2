package main

import (
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/reportwire"
)

// ServeMux redirects paths containing dot segments or duplicate separators.
// Never redirect an ambiguous request to a URL that consumes a ticket.
func exportRedirect(r *http.Request) bool {
	p := r.URL.Path
	if !strings.Contains(p, "exports") {
		return false
	}
	// ServeMux cleans the escaped path before unescaping individual segments.
	escaped := r.URL.EscapedPath()
	clean := path.Clean(escaped)
	if clean == escaped {
		return false
	}
	target, err := url.PathUnescape(clean)
	return err != nil || target == reportwire.Path || strings.HasPrefix(target, reportwire.Path+"/")
}

// Embedded mode retains the original process-local lifetime. Never switch
// stores in response to an error, including an ambiguous claim result.
type reportSnapshot struct {
	tenant, user string
	owner        [32]byte
	expiry       time.Time
	data         []byte
}

type localExports struct {
	sync.Mutex
	rows map[[32]byte]reportSnapshot
}

func (m *localExports) put(s identity.Session, owner, digest [32]byte, data []byte) error {
	m.Lock()
	defer m.Unlock()
	now, sameTenant := time.Now(), 0
	for key, v := range m.rows {
		if !now.Before(v.expiry) || v.owner == owner {
			delete(m.rows, key)
		} else if v.tenant == s.TenantID {
			sameTenant++
		}
	}
	if len(m.rows) >= 64 || sameTenant >= 8 {
		return errExportCapacity
	}
	m.rows[digest] = reportSnapshot{s.TenantID, s.UserID, owner, now.Add(time.Minute), data}
	return nil
}

func (m *localExports) take(s identity.Session, owner, digest [32]byte) ([]byte, error) {
	m.Lock()
	defer m.Unlock()
	v, ok := m.rows[digest]
	if !ok || v.tenant != s.TenantID || v.user != s.UserID || v.owner != owner || !time.Now().Before(v.expiry) {
		return nil, operations.ErrNotFound
	}
	delete(m.rows, digest)
	return v.data, nil
}

func (app *application) reportRoutes(bind coreBinder, private bool) {
	var local *localExports
	if !private && !app.core.uses("report-exports") {
		local = &localExports{rows: make(map[[32]byte]reportSnapshot)}
	}
	bind("report-exports", "POST /api/reporting/exports", "reporting", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			From     string `json:"from"`
			To       string `json:"to"`
			Zone     string `json:"zone"`
			Daily    bool   `json:"daily"`
			TenantID string `json:"tenantId"`
			UserID   string `json:"userId"`
		}
		if !decode(w, r, &input) {
			return
		}
		// A sign-in in a second tab can replace the shared browser cookie.
		// The session remains the sole source of authority for both identities.
		if input.TenantID != "" && input.TenantID != s.TenantID || input.UserID != "" && input.UserID != s.UserID {
			writeError(w, identity.ErrSession)
			return
		}
		report, err := app.operations.ReportDates(r.Context(), s.TenantID, input.From, input.To, input.Zone)
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		render := report.CSV
		if input.Daily {
			render = report.DailyCSV
		}
		data, err := render(input.Zone)
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		id := rand.Text()
		digest := sha256.Sum256([]byte(id))
		owner := sha256.Sum256([]byte(tokenFrom(r)))
		if local != nil {
			err = local.put(s, owner, digest, data)
		} else {
			err = issueExport(r.Context(), app.coreDB, s, owner, digest, data)
		}
		if errors.Is(err, errExportCapacity) {
			w.Header().Set("Retry-After", "60")
			write(w, http.StatusTooManyRequests, map[string]string{"error": "Report capacity reached. Try again in one minute."})
			return
		}
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		slog.Info("report created", "tenant", s.TenantID, "actor", s.UserID)
		w.Header().Set("Cache-Control", "no-store")
		write(w, http.StatusCreated, map[string]string{"id": id})
	})
	bind("report-exports", "GET /api/reporting/exports/{id}", "reporting", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		owner := sha256.Sum256([]byte(tokenFrom(r)))
		digest := sha256.Sum256([]byte(r.PathValue("id")))
		var data []byte
		var err error
		if local != nil {
			data, err = local.take(s, owner, digest)
		} else {
			data, err = claimExport(r.Context(), app.coreDB, s, owner, digest)
		}
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		slog.Info("report claimed", "tenant", s.TenantID, "actor", s.UserID)
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Disposition", reportwire.Disposition)
		w.Header().Set("Content-Type", reportwire.ContentType)
		_, _ = w.Write(data)
	})
}
