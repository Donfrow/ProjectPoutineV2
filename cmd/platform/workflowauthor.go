package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/workflow"
	"projectpoutinev2/internal/workflowauthor"
)

const workflowRequestLimit = 144 << 10

func (app *application) workflowRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/workflows/catalog", app.authorized("admin", func(w http.ResponseWriter, _ *http.Request, _ identity.Session) {
		write(w, http.StatusOK, workflow.Catalog())
	}))
	mux.HandleFunc("GET /api/admin/workflows", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		items, err := app.workflows.List(r.Context(), s.TenantID)
		workflowResult(w, http.StatusOK, map[string]any{"workflows": items}, err)
	}))
	mux.HandleFunc("POST /api/admin/workflows", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			Name  string         `json:"name"`
			Graph workflow.Graph `json:"graph"`
		}
		if !decodeBounded(w, r, &input, workflowRequestLimit) {
			return
		}
		value, err := app.workflows.Create(r.Context(), s.TenantID, s.UserID, input.Name, input.Graph)
		workflowResult(w, http.StatusCreated, value, err)
	}))
	mux.HandleFunc("POST /api/admin/workflows/preview", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, _ identity.Session) {
		var input workflow.PreviewInput
		if !decodeBounded(w, r, &input, workflowRequestLimit) {
			return
		}
		if input.Graph.Revision == "" && input.ExpectedDigest == "" {
			input.Graph.Revision = "draft"
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		result := workflow.Preview(ctx, input)
		status := http.StatusOK
		switch result.Status {
		case "invalid_graph", "invalid_input":
			status = http.StatusUnprocessableEntity
		case "revision_mismatch":
			status = http.StatusConflict
		case "canceled":
			status = http.StatusRequestTimeout
		}
		write(w, status, result)
	}))
	mux.HandleFunc("GET /api/admin/workflows/{id}", app.workflowByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		value, err := app.workflows.Get(r.Context(), s.TenantID, id)
		workflowResult(w, http.StatusOK, value, err)
	}))
	mux.HandleFunc("GET /api/admin/workflows/{id}/revisions/{number}", app.workflowByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		number, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
		if err != nil || number < 1 {
			workflowResult(w, 0, nil, workflowauthor.ErrNotFound)
			return
		}
		value, err := app.workflows.Revision(r.Context(), s.TenantID, id, number)
		workflowResult(w, http.StatusOK, value, err)
	}))
	mux.HandleFunc("POST /api/admin/workflows/{id}/save", app.workflowByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		var input struct {
			ExpectedHead int64          `json:"expectedHead"`
			Graph        workflow.Graph `json:"graph"`
		}
		if !decodeBounded(w, r, &input, workflowRequestLimit) {
			return
		}
		if input.ExpectedHead < 1 {
			workflowResult(w, 0, nil, workflowauthor.ErrInput)
			return
		}
		value, err := app.workflows.Save(r.Context(), s.TenantID, s.UserID, id, input.ExpectedHead, input.Graph)
		workflowResult(w, http.StatusOK, value, err)
	}))
	mux.HandleFunc("POST /api/admin/workflows/{id}/publish", app.workflowByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		app.publishWorkflow(w, r, s, id, false)
	}))
	mux.HandleFunc("POST /api/admin/workflows/{id}/publish-voice", app.workflowByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		app.publishWorkflow(w, r, s, id, true)
	}))
	mux.HandleFunc("GET /api/admin/workflows/{id}/runs", app.workflowByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		items, err := app.workflows.Runs(r.Context(), s.TenantID, id)
		workflowResult(w, http.StatusOK, map[string]any{"runs": items}, err)
	}))
	mux.HandleFunc("GET /api/admin/workflows/{id}/voice-runs", app.workflowByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		if app.voice == nil {
			workflowResult(w, 0, nil, workflowauthor.ErrNotFound)
			return
		}
		if _, err := app.workflows.Get(r.Context(), s.TenantID, id); err != nil {
			workflowResult(w, 0, nil, err)
			return
		}
		runs, err := app.voice.WorkflowRuns(r.Context(), s.TenantID, id)
		workflowResult(w, http.StatusOK, map[string]any{"runs": runs}, err)
	}))
	mux.HandleFunc("POST /api/admin/workflows/{id}/runs", app.workflowByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		var input struct {
			RequestID      string                     `json:"requestId"`
			ExpectedActive int64                      `json:"expectedActive"`
			Variables      map[string]json.RawMessage `json:"variables"`
		}
		if !decodeBounded(w, r, &input, workflowRequestLimit) {
			return
		}
		if !ids(input.RequestID) || input.ExpectedActive < 1 {
			workflowResult(w, 0, nil, workflowauthor.ErrInput)
			return
		}
		value, err := app.workflows.Run(r.Context(), s.TenantID, s.UserID, id, input.RequestID, input.ExpectedActive, input.Variables, app.runKey)
		workflowResult(w, http.StatusCreated, value, err)
	}))
}

func (app *application) publishWorkflow(w http.ResponseWriter, r *http.Request, s identity.Session, id string, voice bool) {
	var input struct {
		ExpectedHead   int64  `json:"expectedHead"`
		ExpectedActive *int64 `json:"expectedActive"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.ExpectedHead < 1 || input.ExpectedActive == nil || *input.ExpectedActive < 0 {
		workflowResult(w, 0, nil, workflowauthor.ErrInput)
		return
	}
	publish := app.workflows.Publish
	if voice {
		publish = app.workflows.PublishVoice
	}
	value, err := publish(r.Context(), s.TenantID, s.UserID, id, input.ExpectedHead, *input.ExpectedActive)
	workflowResult(w, http.StatusOK, value, err)
}

func (app *application) workflowByID(handle func(http.ResponseWriter, *http.Request, identity.Session, string)) http.HandlerFunc {
	return app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		id := r.PathValue("id")
		if !ids(id) {
			workflowResult(w, 0, nil, workflowauthor.ErrNotFound)
			return
		}
		handle(w, r, s, id)
	})
}

func workflowResult(w http.ResponseWriter, status int, value any, err error) {
	if err == nil {
		write(w, status, value)
		return
	}
	var invalid *workflowauthor.InvalidGraph
	switch {
	case errors.As(err, &invalid):
		write(w, http.StatusUnprocessableEntity, map[string]any{"error": invalid.Error(), "issues": invalid.Issues})
	case errors.Is(err, workflowauthor.ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, workflowauthor.ErrConflict), errors.Is(err, workflowauthor.ErrLimit):
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	case errors.Is(err, workflowauthor.ErrInput):
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	default:
		writeError(w, err)
	}
}
