package main

import (
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
)

func (app *application) operationsRoutes(mux *http.ServeMux) {
	app.monitorRoutes(mux)
	app.reportRoutes(mux)
	mux.HandleFunc("GET /api/admin/operations", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		ctx := r.Context()
		people, err := app.identity.Staff(ctx, s.TenantID)
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		configuration, err := app.router.Admin(ctx, s.TenantID)
		if err != nil {
			operationsResult(w, 0, nil, err)
			return
		}
		scopes, err := app.operations.Scopes(ctx, s.TenantID)
		operationsResult(w, http.StatusOK, map[string]any{"people": people, "queues": configuration.Queues, "scopes": scopes}, err)
	}))
	mux.HandleFunc("POST /api/admin/operations/users", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			Role        string `json:"role"`
			Email       string `json:"email"`
			DisplayName string `json:"displayName"`
			Password    string `json:"password"`
		}
		if !decode(w, r, &input) || !app.acquireHash(w) {
			return
		}
		defer func() { <-app.hashSlots }()
		user, err := app.identity.CreateStaff(r.Context(), s.TenantID,
			identity.AccountInput{Email: input.Email, DisplayName: input.DisplayName, Password: input.Password}, input.Role)
		operationsResult(w, http.StatusCreated, user, err)
	}))
	mux.HandleFunc("POST /api/admin/operations/scopes", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			SupervisorID string   `json:"supervisorId"`
			QueueIDs     []string `json:"queueIds"`
		}
		if !decode(w, r, &input) {
			return
		}
		if input.QueueIDs == nil || len(input.QueueIDs) > 100 {
			operationsResult(w, 0, nil, operations.ErrInput)
			return
		}
		if !ids(input.SupervisorID) || !ids(input.QueueIDs...) {
			operationsResult(w, 0, nil, operations.ErrNotFound)
			return
		}
		scope, err := app.operations.ReplaceScopes(r.Context(), s.TenantID, input.SupervisorID, input.QueueIDs)
		operationsResult(w, http.StatusOK, scope, err)
	}))
	mux.HandleFunc("GET /api/supervisor", app.authorized("supervisor", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		result, err := app.operations.Supervisor(r.Context(), s.TenantID, s.UserID)
		if err == nil && app.callbackLifecycleDB != nil {
			write(w, http.StatusOK, struct {
				operations.SupervisorSnapshot
				CallbackLifecycle bool `json:"callbackLifecycle"`
			}{SupervisorSnapshot: result, CallbackLifecycle: true})
			return
		}
		operationsResult(w, http.StatusOK, result, err)
	}))
	mux.HandleFunc("GET /api/reporting", app.authorized("reporting", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		query := r.URL.Query()
		if len(query) != 2+len(query["zone"]) || len(query["zone"]) > 1 || len(query["from"]) != 1 || len(query["to"]) != 1 {
			operationsResult(w, 0, nil, operations.ErrInput)
			return
		}
		var result operations.Report
		var err error
		if query.Has("zone") {
			result, err = app.operations.ReportDates(r.Context(), s.TenantID, query.Get("from"), query.Get("to"), query.Get("zone"))
		} else {
			from, fromErr := time.Parse(time.RFC3339, query.Get("from"))
			to, toErr := time.Parse(time.RFC3339, query.Get("to"))
			if fromErr != nil || toErr != nil {
				operationsResult(w, 0, nil, operations.ErrInput)
				return
			}
			result, err = app.operations.Report(r.Context(), s.TenantID, from.UTC(), to.UTC())
		}
		if err == nil && app.callbackLifecycleDB != nil {
			write(w, http.StatusOK, struct {
				operations.Report
				CallbackLifecycle bool `json:"callbackLifecycle"`
			}{Report: result, CallbackLifecycle: true})
			return
		}
		operationsResult(w, http.StatusOK, result, err)
	}))
}

func operationsResult(w http.ResponseWriter, status int, value any, err error) {
	switch {
	case err == nil:
		write(w, status, value)
	case errors.Is(err, operations.ErrInput):
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case errors.Is(err, operations.ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	default:
		writeError(w, err)
	}
}
