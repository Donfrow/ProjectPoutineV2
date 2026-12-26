package main

import (
	"errors"
	"net/http"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

// Mounted exclusively beneath voiceRoleHandler on the private switch listener.
func registrationHandler(store *voice.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var snapshot voicewire.Registrations
		if !voiceRequest(w, r, voicewire.RegistrationsPath, &snapshot) {
			return
		}
		if !snapshot.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if store == nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		err := store.ObserveRegistrations(r.Context(), snapshot)
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, routing.ErrConflict), errors.Is(err, voice.ErrUnknownBinding):
			w.WriteHeader(http.StatusConflict)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}
}
