package main

import (
	"errors"
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

func (app *application) holdAgent(w http.ResponseWriter, r *http.Request, session identity.Session) {
	if app.voice == nil {
		writeError(w, errAccess)
		return
	}
	var input struct {
		ID        string `json:"id"`
		Revision  int64  `json:"revision"`
		RequestID string `json:"requestId"`
		Held      *bool  `json:"held"`
	}
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	if !voicewire.IsUUID(input.ID) || !voicewire.IsUUID(input.RequestID) || input.Revision < 1 || input.Held == nil {
		writeError(w, errInput)
		return
	}
	result, err := app.voice.RequestHold(r.Context(), session.TenantID, session.UserID, input.ID,
		input.Revision, input.RequestID, *input.Held)
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, http.StatusOK, result)
}

func holdClaimHandler(store *voice.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var claim voicewire.Claim
		if !voiceRequest(w, r, voicewire.HoldClaimPath, &claim) {
			return
		}
		if !claim.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		command, err := store.ClaimHold(r.Context(), claim)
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
