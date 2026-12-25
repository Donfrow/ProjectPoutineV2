package main

import (
	"errors"
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

type transferInput struct {
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
	Queue     string `json:"queueId"`
	RequestID string `json:"requestId"`
}

func (app *application) transferAction(action string) func(http.ResponseWriter, *http.Request, identity.Session) {
	return func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		if app.voice == nil {
			writeError(w, errAccess)
			return
		}
		var input transferInput
		if !decodeBounded(w, r, &input, 1024) {
			return
		}
		if !voicewire.IsUUID(input.ID) {
			writeError(w, errInput)
			return
		}
		var result any
		var err error
		switch action {
		case "status":
			result, err = app.voice.TransferStatus(r.Context(), s.TenantID, s.UserID, input.ID)
		case "targets":
			if input.Revision < 1 {
				writeError(w, errInput)
				return
			}
			result, err = app.voice.TransferTarget(r.Context(), s.TenantID, s.UserID, input.ID, input.Revision)
		case "request":
			if input.Revision < 1 || !voicewire.IsUUID(input.Queue) || !voicewire.IsUUID(input.RequestID) {
				writeError(w, errInput)
				return
			}
			result, err = app.voice.RequestTransfer(r.Context(), s.TenantID, s.UserID, input.ID, input.Revision, input.Queue, input.RequestID)
		}
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, result)
	}
}

func (app *application) writeAgentTransferSnapshot(w http.ResponseWriter, r *http.Request, s identity.Session, snapshot routing.AgentSnapshot) {
	out := struct {
		routing.AgentSnapshot
		Tools           bool                      `json:"tools,omitempty"`
		AssignmentTools bool                      `json:"assignmentTools,omitempty"`
		CanTransfer     bool                      `json:"voiceCanTransfer,omitempty"`
		Transfer        *voice.TransferStatus     `json:"voiceTransfer,omitempty"`
		Hold            *voice.HoldStatus         `json:"voiceHold,omitempty"`
		CallbackWrap    *callbackPhysicalWrapView `json:"callbackWrap,omitempty"`
	}{AgentSnapshot: snapshot}
	if app.callbackPhysicalCompletionAvailable(s.TenantID) && snapshot.CallbackReserved && snapshot.Work == nil {
		wrap, err := app.readCallbackPhysicalWrap(r, s)
		if err != nil {
			writeError(w, err)
			return
		}
		if wrap != nil && app.callbackCallLaterEnabled {
			wrap.CallLater = app.readCallbackCallLaterOptions(r, s, wrap)
		}
		out.CallbackWrap = wrap
		w.Header().Set("Cache-Control", "no-store")
	}
	item := snapshot.Work
	out.AssignmentTools = len(snapshot.Assignments) > 0 && app.hasTools(s.TenantID)
	out.Tools = app.hasTools(s.TenantID) && item != nil && (item.State == "active" || item.State == "wrap_up") && item.Channel == ""
	if app.voice != nil && item != nil && item.Channel == "voice" && item.State == "active" && !item.VoiceEndPending {
		status, err := app.voice.TransferStatus(r.Context(), s.TenantID, s.UserID, item.ID)
		if err == nil {
			out.Transfer = &status
		} else if errors.Is(err, routing.ErrNotFound) {
			_, err = app.voice.TransferTarget(r.Context(), s.TenantID, s.UserID, item.ID, item.Revision)
			out.CanTransfer = err == nil
		}
		if hold, err := app.voice.HoldStatus(r.Context(), s.TenantID, s.UserID, item.ID, item.Revision); err == nil {
			out.Hold = &hold
		}
		item.VoiceSurvey = app.voice.SurveyAvailable(r.Context(), s.TenantID, s.UserID, item.ID)
	}
	write(w, http.StatusOK, out)
}

func transferClaimHandler(store *voice.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var claim voicewire.Claim
		if !voiceRequest(w, r, voicewire.TransferClaimPath, &claim) {
			return
		}
		if !claim.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		command, err := store.ClaimTransfer(r.Context(), claim)
		switch {
		case errors.Is(err, voice.ErrUnknownBinding):
			w.WriteHeader(http.StatusNotFound)
		case err != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		case command.Request == "":
			w.WriteHeader(http.StatusNoContent)
		default:
			write(w, http.StatusOK, command)
		}
	}
}
