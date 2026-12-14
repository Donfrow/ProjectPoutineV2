package main

import (
	"errors"
	"net/http"

	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

func workflowEffectClaimHandler(store *voice.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var claim voicewire.Claim
		if !voiceRequest(w, r, voicewire.WorkflowClaimPath, &claim) {
			return
		}
		if !claim.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		command, err := store.ClaimWorkflowEffect(r.Context(), claim)
		switch {
		case errors.Is(err, voice.ErrUnknownBinding):
			w.WriteHeader(http.StatusNotFound)
		case err != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		case command.Operation == "":
			w.WriteHeader(http.StatusNoContent)
		default:
			write(w, http.StatusOK, command)
		}
	}
}
