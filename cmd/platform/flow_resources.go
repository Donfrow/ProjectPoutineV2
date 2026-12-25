package main

import (
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/workflowauthor"
)

func (app *application) flowRoutes(mux *http.ServeMux) {
	register := func(method, path string, handle http.HandlerFunc) {
		mux.HandleFunc(method+" "+path, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != method || r.URL.EscapedPath() != r.URL.Path || r.URL.RawQuery != "" ||
				(method == http.MethodPost && len(r.Header.Values("Origin")) != 1) {
				writeError(w, errAccess)
				return
			}
			if len(r.CookiesNamed(sessionCookie)) != 1 {
				writeError(w, identity.ErrSession)
				return
			}
			handle(w, r)
		})
	}
	register("GET", "/api/admin/rehearsals", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		library, err := app.workflows.Rehearsals(r.Context(), s.TenantID, s.UserID)
		workflowResult(w, 200, library, err)
	}))
	const base = "/api/admin/workflows/{id}/rehearsals"
	bind := func(method, tail string) {
		register(method, base+tail, app.workflowByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
			request := r.PathValue("request")
			var start *workflowauthor.RehearsalInput
			var step *workflowauthor.RehearsalStep
			if tail == "" {
				start = &workflowauthor.RehearsalInput{}
				if !decode(w, r, start) {
					return
				}
				request = start.RequestID
			} else if method == "POST" {
				step = &workflowauthor.RehearsalStep{}
				if !decode(w, r, step) {
					return
				}
			}
			prompt := tail == "/{request}/prompt"
			run, err := app.workflows.Rehearse(r.Context(), s.TenantID, s.UserID, id, request, start, step, prompt)
			if prompt && err == nil {
				if !validMediaWave(run.Audio) {
					workflowResult(w, 0, nil, workflowauthor.ErrConflict)
					return
				}
				write(w, 200, map[string]any{"audio": run.Audio, "sha256": run.PromptDigest})
				return
			}
			workflowResult(w, 200, run, err)
		}))
	}
	bind("POST", "")
	bind("GET", "/{request}")
	bind("POST", "/{request}/advance")
	bind("GET", "/{request}/prompt")
}
