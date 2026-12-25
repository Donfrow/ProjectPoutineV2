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

// Preview and catalog never need a workflow database login. Use the same
// validation rules, limits and response contract in either deployment.
func workflowPreviewRoutes(bind coreBinder) {
	bind("workflow-preview", "GET /api/admin/workflows/catalog", "admin", func(w http.ResponseWriter, _ *http.Request, _ identity.Session) {
		write(w, http.StatusOK, workflow.Catalog())
	})
	bind("workflow-preview", "POST /api/admin/workflows/preview", "admin", func(w http.ResponseWriter, r *http.Request, _ identity.Session) {
		var input struct {
			Graph           workflow.Graph             `json:"graph"`
			Variables       map[string]json.RawMessage `json:"variables"`
			ExpectedDigest  string                     `json:"expectedDigest"`
			BookedCallbacks bool                       `json:"bookedCallbacks"`
		}
		if !decodeBounded(w, r, &input, workflowRequestLimit) {
			return
		}
		if input.Graph.Revision == "" && input.ExpectedDigest == "" {
			input.Graph.Revision = "draft"
		}
		// An alert is evaluated only by its worker with trusted facts. The
		// editor may validate its shape without simulating a firing.
		if input.Graph.Channel == "digital" && input.Graph.Role == "callbackAlert" {
			if input.BookedCallbacks {
				workflowResult(w, 0, nil, workflowauthor.ErrInput)
				return
			}
			if issues := workflow.ValidateCallbackAlert(input.Graph); len(issues) > 0 {
				write(w, http.StatusUnprocessableEntity, workflow.PreviewResult{Status: "invalid_graph", Issues: issues})
				return
			}
			digest, err := workflow.Digest(input.Graph)
			if err != nil {
				workflowResult(w, 0, nil, workflowauthor.ErrInput)
				return
			}
			if input.ExpectedDigest != "" && input.ExpectedDigest != digest {
				write(w, http.StatusConflict, workflow.PreviewResult{Status: "revision_mismatch"})
				return
			}
			write(w, http.StatusOK, workflow.PreviewResult{Status: "alert_validated", Digest: digest, Revision: input.Graph.Revision})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		var result workflow.PreviewResult
		preview := workflow.PreviewInput{Graph: input.Graph, Variables: input.Variables, ExpectedDigest: input.ExpectedDigest}
		if input.BookedCallbacks {
			result = previewBookedVoice(ctx, preview, time.Now().UTC())
		} else {
			result = workflow.Preview(ctx, preview)
		}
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
	})
}

func (app *application) workflowRoutes(mux *http.ServeMux) {
	if !app.core.uses("workflow-preview") {
		workflowPreviewRoutes(func(_ string, pattern, role string, run signedHandler) {
			mux.HandleFunc(pattern, app.authorized(role, run))
		})
	}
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

// Simulate only the positive path. No caller-supplied effect receipts, binding
// credentials, or route-specific customer data enter the Admin preview.
func previewBookedVoice(ctx context.Context, input workflow.PreviewInput, now time.Time) workflow.PreviewResult {
	input.VoiceReceivedAt = &now
	input.VoiceOutcomes = make(map[string]workflow.VoiceOutcome)
	policy := workflow.CallbackBookingPreviewPolicy{Now: now, BusinessZone: time.UTC}
	for n := 0; n <= workflow.MaxVoiceEffectsPerPath; n++ {
		result := workflow.PreviewCallbackBooking(ctx, input, policy)
		effect := result.PendingVoiceEffect
		if result.Status != workflow.VoiceEffectPending || effect == nil {
			return result
		}
		switch effect.Kind {
		case workflow.VoiceAudio:
			input.VoiceOutcomes[effect.NodeID] = workflow.VoicePlayed
		case workflow.VoiceMusicOnHold:
			input.VoiceOutcomes[effect.NodeID] = workflow.VoiceElapsed
		case workflow.VoiceMenu:
			input.VoiceOutcomes[effect.NodeID] = workflow.VoiceChosen
		default:
			return workflow.PreviewResult{Status: "invalid_graph"}
		}
	}
	return workflow.PreviewResult{Status: "invalid_graph"}
}

func (app *application) publishWorkflow(w http.ResponseWriter, r *http.Request, s identity.Session, id string, voice bool) {
	var input struct {
		CallbackAlert   bool   `json:"callbackAlert"`
		BookedCallbacks bool   `json:"bookedCallbacks"`
		ExpectedHead    int64  `json:"expectedHead"`
		ExpectedActive  *int64 `json:"expectedActive"`
	}
	if !decode(w, r, &input) {
		return
	}
	if input.ExpectedHead < 1 || input.ExpectedActive == nil || *input.ExpectedActive < 0 || (input.BookedCallbacks && !voice) || (input.CallbackAlert && voice) {
		workflowResult(w, 0, nil, workflowauthor.ErrInput)
		return
	}
	publish := app.workflows.Publish
	if input.CallbackAlert {
		publish = app.workflows.PublishCallbackAlert
	} else if input.BookedCallbacks {
		publish = app.workflows.PublishBookedVoice
	} else if voice {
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
