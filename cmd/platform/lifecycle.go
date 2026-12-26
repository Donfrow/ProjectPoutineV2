package main

import (
	"errors"
	"fmt"
	"net/http"

	"projectpoutinev2/internal/identity"
)

func lifecycleError(w http.ResponseWriter, err error) {
	var pending *identity.OpenQualityWork
	if errors.As(err, &pending) {
		write(w, 409, map[string]string{"error": fmt.Sprintf("Finish open quality work before removing this workspace. Disputes still open (%d). Coaching follow-ups still open (%d).", pending.Disputes, pending.Coaching)})
		return
	}
	if errors.Is(err, identity.ErrConflict) {
		write(w, 409, map[string]string{"error": "Check owner access, active work and revision. Reconcile pending calls and drain any transfer route for this agent."})
		return
	}
	writeError(w, err)
}

// Separate service origins and credentials. Enabled only in the isolated lab.
func (app *application) lifecycleRoutes(mux *http.ServeMux) {
	if app.system {
		mux.HandleFunc("POST /api/system/tenants/{id}/lifecycle", func(w http.ResponseWriter, r *http.Request) {
			if len(app.token) != 64 {
				writeError(w, errAccess)
				return
			}
			if !app.operatorAuthorized(w, r) {
				return
			}
			var input struct {
				Action   string `json:"action"`
				Expected *int64 `json:"expected"`
			}
			if !decode(w, r, &input) {
				return
			}
			if input.Expected == nil {
				writeError(w, errInput)
				return
			}
			out, err := app.identity.Lifecycle(r.Context(), r.PathValue("id"), input.Action, *input.Expected)
			if err != nil {
				lifecycleError(w, err)
				return
			}
			write(w, 200, out)
		})
		return
	}
	mux.HandleFunc("POST /api/admin/workspaces/{id}/remove", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			Workspace string `json:"workspace"`
		}
		if !decode(w, r, &input) {
			return
		}
		if err := app.identity.RemoveWorkspace(r.Context(), tokenFrom(r), r.PathValue("id"), input.Workspace); err != nil {
			lifecycleError(w, err)
			return
		}
		w.WriteHeader(204)
	}))
}
