package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"strings"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/reportwire"
	"projectpoutinev2/internal/routing"
)

type coreBinder func(mode, pattern, role string, handler signedHandler)

// The tenant gateway registers the selected catalogue. Each private server
// registers only its own operations. Both use the same authorization checks.
func (app *application) coreRoutes(mux *http.ServeMux, only string) {
	bind := func(mode, pattern, role string, handler signedHandler) {
		if only != "" && only != mode {
			return
		}
		remote := app.core.uses(mode)
		if _, privateOnly := privateServices[mode]; privateOnly && only == "" && !remote {
			return
		}
		if remote {
			handler = func(w http.ResponseWriter, r *http.Request, _ identity.Session) {
				forwardCore(w, r, mode, app.core.transport)
			}
		}
		authorized := app.authorized(role, handler)
		if only == "" && !remote && mode != "report-exports" {
			mux.HandleFunc(pattern, authorized)
			return
		}
		method, _, _ := strings.Cut(pattern, " ")
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != method {
				w.Header().Set("Allow", method)
				write(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
				return
			}
			if method == http.MethodPost && len(r.Header.Values("Origin")) != 1 {
				writeError(w, errAccess)
				return
			}
			if len(r.CookiesNamed(sessionCookie)) != 1 {
				writeError(w, identity.ErrSession)
				return
			}
			if r.URL.EscapedPath() != r.URL.Path || mode == "report-exports" && !reportwire.ValidRequest(r) {
				writeError(w, routing.ErrNotFound)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), coreBudget(mode))
			defer cancel()
			// A context timeout by itself cannot interrupt a stalled upload.
			if deadline, ok := ctx.Deadline(); ok && method == http.MethodPost {
				_ = http.NewResponseController(w).SetReadDeadline(deadline)
			}
			authorized(w, r.WithContext(ctx))
		})
	}
	if only == "" {
		mux.HandleFunc("GET /api/admin/services", app.authorized("admin", func(w http.ResponseWriter, _ *http.Request, _ identity.Session) {
			enabled := make(map[string]bool)
			if app.workflowResources {
				enabled["rehearsals"] = true
			}
			if app.core.uses("task-initiator") {
				enabled["campaigns"], enabled["priority"] = true, true
			}
			for mode := range privateServices {
				if app.core.uses(mode) {
					enabled[mode] = true
				}
			}
			write(w, http.StatusOK, enabled)
		}))
	}
	for _, svc := range privateServices {
		svc.routes(app, bind)
	}
	if only == "workflow-preview" || app.core.uses("workflow-preview") {
		workflowPreviewRoutes(bind)
	}
	if only == "directory" || app.core.uses("directory") || only == "" && app.directory != nil {
		app.directoryRoutes(bind)
	}
	if only == "" || only == "report-exports" {
		app.reportRoutes(bind, only != "")
	}
	app.analysisRoutes(bind)
	app.recordsRoutes(bind)
	app.workHistoryRoutes(bind, only, mux)
	if only == "task-initiator" || app.core.uses("task-initiator") {
		app.campaignRoutes(bind)
		app.priorityRoutes(bind)
	}
	type positionInput struct {
		TaskID string `json:"taskId"`
	}
	bind("queue-position", "POST /api/agent/position", "agent", jsonMutation(http.StatusOK, func(r *http.Request, s identity.Session, input positionInput) (any, error) {
		return app.router.AgentPosition(r.Context(), s.TenantID, s.UserID, input.TaskID, sha256.Sum256([]byte(tokenFrom(r))))
	}))
	bind("admin-history", "GET /api/admin/history", "admin", app.adminHistory)
	type intakeInput struct {
		QueueID    string `json:"queueId"`
		ExternalID string `json:"externalId"`
		Subject    string `json:"subject"`
	}
	bind("task-initiator", "POST /api/admin/interactions", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input intakeInput
		if !decode(w, r, &input) {
			return
		}
		externalID, subject := strings.TrimSpace(input.ExternalID), strings.TrimSpace(input.Subject)
		if !ids(input.QueueID) {
			writeError(w, routing.ErrNotFound)
			return
		}
		reservedID := strings.ToLower(externalID)
		if externalID == "" || strings.HasPrefix(reservedID, "campaign:") || strings.HasPrefix(reservedID, "chat:") || strings.HasPrefix(reservedID, "sms:") ||
			strings.HasPrefix(reservedID, "voice:") || strings.HasPrefix(reservedID, "whatsapp:") || strings.HasPrefix(reservedID, "customapi:") || len(externalID) > 120 || subject == "" || len(subject) > 200 {
			writeError(w, errInput)
			return
		}
		receipt, err := app.router.CreateTask(r.Context(), s.TenantID, input.QueueID, externalID, subject)
		if err != nil {
			writeError(w, err)
			return
		}
		status := http.StatusCreated
		if receipt.State == "received" {
			status = http.StatusAccepted
		}
		w.Header().Set("Location", "/api/admin/intake/"+receipt.ID)
		write(w, status, receipt)
	})
	bind("task-initiator", "GET /api/admin/intake/{id}", "admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		receipt, err := app.router.Intake(r.Context(), s.TenantID, r.PathValue("id"))
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, receipt)
	})
	type availability struct {
		Available *bool `json:"available"`
	}
	bind("agent-presence", "POST /api/agent/availability", "agent", jsonMutation(http.StatusOK, func(r *http.Request, s identity.Session, input availability) (any, error) {
		if input.Available == nil {
			return nil, errInput
		}
		return app.router.SetPresence(r.Context(), s.TenantID, s.UserID, sha256.Sum256([]byte(tokenFrom(r))), *input.Available)
	}))
	type heartbeat struct {
		Generation string `json:"generation"`
	}
	bind("agent-presence", "POST /api/agent/presence", "agent", jsonMutation(http.StatusOK, func(r *http.Request, s identity.Session, input heartbeat) (any, error) {
		if !ids(input.Generation) {
			return nil, errInput
		}
		return app.router.Heartbeat(r.Context(), s.TenantID, s.UserID, sha256.Sum256([]byte(tokenFrom(r))), input.Generation)
	}))
	bind("live-supervision", "GET /api/supervisor", "supervisor", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		result, err := app.operations.Supervisor(r.Context(), s.TenantID, s.UserID)
		if err == nil && app.callbackLifecycleDB != nil {
			write(w, http.StatusOK, struct {
				operations.SupervisorSnapshot
				CallbackLifecycle bool `json:"callbackLifecycle"`
			}{SupervisorSnapshot: result, CallbackLifecycle: true})
			return
		}
		operationsResult(w, http.StatusOK, result, err)
	})
	bind("reporting", "GET /api/reporting", "reporting", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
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
	})
}
