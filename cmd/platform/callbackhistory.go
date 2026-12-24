package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"time"
)

func (app *application) callbackHistoryRoutes(mux *http.ServeMux) {
	if app.system || app.operations == nil || app.routingDB == nil {
		return
	}
	mux.HandleFunc("GET /api/supervisor/callback-events/{eventId}", app.authorized("supervisor", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			http.NotFound(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		v, err := history.ReadDeferredCallback(ctx, app.routingDB, app.operations, s.TenantID, s.UserID, r.PathValue("eventId"))
		if errors.Is(err, sql.ErrNoRows) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		write(w, http.StatusOK, v)
	}))
}
