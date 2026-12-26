package main

import (
	"context"
	"errors"
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
)

func (app *application) operationsRoutes(mux *http.ServeMux) {
	app.monitorRoutes(mux)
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
}

// REP-2, ACD-26. A session may expire or be revoked while a reader waits
// for a lock. Recheck after releasing the read snapshot, before any rows
// cross the service boundary. The original request budget still applies.
func (app *application) workspaceResult(ctx context.Context, w http.ResponseWriter, r *http.Request, viewer identity.Session, value any, err error) {
	if err == nil {
		var active identity.Session
		active, err = app.identity.Session(ctx, tokenFrom(r))
		if err == nil && (active.TenantID != viewer.TenantID || active.UserID != viewer.UserID || active.Role != viewer.Role) {
			err = identity.ErrSession
		}
	}
	operationsResult(w, http.StatusOK, value, err)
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
