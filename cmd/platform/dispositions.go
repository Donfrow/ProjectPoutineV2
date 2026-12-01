package main

import (
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

func (app *application) dispositionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/dispositions", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		codes, err := app.router.Dispositions(r.Context(), s.TenantID)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, map[string]any{"dispositions": codes})
	}))
	type newDisposition struct {
		ID    string `json:"id"`
		Label string `json:"label"`
	}
	mux.HandleFunc("POST /api/admin/dispositions", mutation(app, "admin", http.StatusCreated, func(r *http.Request, s identity.Session, input newDisposition) (any, error) {
		return app.router.CreateDisposition(r.Context(), s.TenantID, input.ID, input.Label)
	}))
	app.dispositionGroupRoutes(mux)

	type completion struct {
		ID            string `json:"id"`
		Revision      int64  `json:"revision"`
		RequestID     string `json:"requestId"`
		DispositionID string `json:"dispositionId"`
	}
	mux.HandleFunc("POST /api/agent/complete", mutation(app, "agent", http.StatusOK, func(r *http.Request, s identity.Session, input completion) (any, error) {
		if !ids(input.ID) {
			return nil, routing.ErrNotFound
		}
		if input.Revision < 1 {
			return nil, errInput
		}
		if input.RequestID == "" && input.DispositionID == "" {
			return app.router.Transition(r.Context(), s.TenantID, s.UserID, input.ID, "complete", input.Revision)
		}
		if !ids(input.RequestID) {
			return nil, errInput
		}
		return app.router.Complete(r.Context(), s.TenantID, s.UserID, input.ID, input.Revision, input.RequestID, input.DispositionID)
	}))
}

func (app *application) dispositionGroupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/disposition-groups", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		groups, err := app.router.DispositionGroups(r.Context(), s.TenantID)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, map[string]any{"groups": groups})
	}))
	type newGroup struct {
		Name      string   `json:"name"`
		MemberIDs []string `json:"memberIds"`
	}
	mux.HandleFunc("POST /api/admin/disposition-groups", mutation(app, "admin", http.StatusCreated, func(r *http.Request, s identity.Session, input newGroup) (any, error) {
		return app.router.CreateDispositionGroup(r.Context(), s.TenantID, input.Name, input.MemberIDs)
	}))

	const queueGroups = "/api/admin/queues/{queueId}/disposition-groups"
	mux.HandleFunc("GET "+queueGroups, app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		queueID := r.PathValue("queueId")
		if !ids(queueID) {
			writeError(w, routing.ErrNotFound)
			return
		}
		groups, err := app.router.QueueDispositionGroups(r.Context(), s.TenantID, queueID)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, map[string]any{"groupIds": groups})
	}))
	type groupAssignment struct {
		ExpectedGroupIDs []string `json:"expectedGroupIds"`
		GroupIDs         []string `json:"groupIds"`
	}
	mux.HandleFunc("POST "+queueGroups, mutation(app, "admin", http.StatusOK, func(r *http.Request, s identity.Session, input groupAssignment) (any, error) {
		queueID := r.PathValue("queueId")
		if !ids(queueID) {
			return nil, routing.ErrNotFound
		}
		groups, err := app.router.SetQueueDispositionGroups(r.Context(), s.TenantID, queueID, input.ExpectedGroupIDs, input.GroupIDs)
		return map[string]any{"groupIds": groups}, err
	}))
}
