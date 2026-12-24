package main

import (
	"crypto/rand"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
)

type reportSnapshot struct {
	tenant, user string
	owner        [32]byte
	expiry       time.Time
	data         []byte
}

// Reporting is tenant-wide. Snapshots are session-bound, single use, and
// intentionally unavailable after process restart or a changed reporting role.
func (app *application) reportRoutes(mux *http.ServeMux) {
	var mu sync.Mutex
	snapshots := map[string]reportSnapshot{}
	mux.HandleFunc("POST /api/reporting/exports", app.authorized("reporting", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			From string `json:"from"`
			To   string `json:"to"`
			Zone string `json:"zone"`
		}
		if !decode(w, r, &input) {
			return
		}
		report, err := app.operations.ReportDates(r.Context(), s.TenantID, input.From, input.To, input.Zone)
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		data, err := report.CSV(input.Zone)
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		id := rand.Text()
		owner := sha256.Sum256([]byte(tokenFrom(r)))
		now := time.Now()
		mu.Lock()
		for key, v := range snapshots {
			if !now.Before(v.expiry) || v.owner == owner {
				delete(snapshots, key)
			}
		}
		if len(snapshots) >= 64 {
			mu.Unlock()
			http.Error(w, "Report capacity reached", 429)
			return
		}
		snapshots[id] = reportSnapshot{s.TenantID, s.UserID, owner, now.Add(time.Minute), data}
		mu.Unlock()
		slog.Info("report created", "tenant", s.TenantID, "actor", s.UserID, "rows", 1+len(report.Queues))
		w.Header().Set("Cache-Control", "no-store")
		write(w, http.StatusCreated, map[string]string{"id": id})
	}))
	mux.HandleFunc("GET /api/reporting/exports/{id}", app.authorized("reporting", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		id := r.PathValue("id")
		mu.Lock()
		v, ok := snapshots[id]
		if !ok || v.tenant != s.TenantID || v.user != s.UserID || v.owner != sha256.Sum256([]byte(tokenFrom(r))) || !time.Now().Before(v.expiry) {
			mu.Unlock()
			operationsResult(w, 0, nil, operations.ErrNotFound)
			return
		}
		delete(snapshots, id)
		mu.Unlock()
		slog.Info("report downloaded", "tenant", s.TenantID, "actor", s.UserID)
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Content-Disposition", `attachment; filename="queue-report.csv"`)
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Write(v.data)
	}))
}
