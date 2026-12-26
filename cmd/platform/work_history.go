package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/routing"
)

// Reject ambiguous and malformed inputs before reading the work store.
// In particular, dropping an invalid filter could expand a search.
func workParameters(raw string, allowed ...string) (url.Values, error) {
	if len(raw) > 4096 {
		return nil, operations.ErrInput
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return nil, operations.ErrInput
	}
	for name, values := range q {
		if len(values) != 1 || !slices.Contains(allowed, name) || strings.TrimSpace(values[0]) == "" ||
			strings.ContainsAny(values[0], "\x00\r\n") || !utf8.ValidString(values[0]) {
			return nil, operations.ErrInput
		}
	}
	return q, nil
}

func (app *application) workHistoryRoutes(bind coreBinder, only string, mux *http.ServeMux) {
	bind("live-supervision", "GET /api/supervisor/work", "supervisor", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		q, err := workParameters(r.URL.RawQuery, "queueId", "agentId", "state")
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), coreBudget("live-supervision"))
		defer cancel()
		work, err := app.operations.SupervisorWork(ctx, s.TenantID, s.UserID, q.Get("queueId"), q.Get("agentId"), q.Get("state"))
		app.workspaceResult(ctx, w, r, s, work, err)
	})
	if only != "" {
		return
	}
	// The tenant Router owns immutable pickup events and completion receipts.
	// Do not give the presence-only service access to those tables.
	mux.HandleFunc("GET /api/agent/history", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		q, err := workParameters(r.URL.RawQuery, "from", "to", "zone", "queue", "channel", "disposition", "taskId", "cursor")
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		from, to, err := operations.CivilRange(q.Get("from"), q.Get("to"), q.Get("zone"))
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), coreBudget("agent-presence"))
		defer cancel()
		page, err := app.router.HandledHistory(ctx, s.TenantID, s.UserID, routing.HistoryFilter{
			From: from, To: to, TaskID: q.Get("taskId"), Queue: q.Get("queue"), Channel: q.Get("channel"),
			Disposition: q.Get("disposition"), Cursor: q.Get("cursor"),
		})
		if errors.Is(err, routing.ErrHistoryFilter) {
			err = operations.ErrInput
		}
		operationsResult(w, http.StatusOK, page, err)
	}))
}
