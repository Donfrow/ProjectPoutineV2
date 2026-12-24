package main

import (
	"crypto/sha256"
	"net/http"
	"projectpoutinev2/internal/identity"
	vm "projectpoutinev2/internal/voicemailreturn"
	"projectpoutinev2/internal/voicewire"
)

func (app *application) privateReturnRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+vm.Path, func(w http.ResponseWriter, r *http.Request) {
		var e vm.Exchange
		if !voiceRequest(w, r, vm.Path, &e) {
			return
		}
		if !e.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		p, err := app.voice.ReturnExchange(r.Context(), e)
		if err != nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if p.Attempt == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		write(w, http.StatusOK, p)
	})
}
func (app *application) returnRoutes(mux *http.ServeMux) {
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" /api/agent/voicemail/{id}/return", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
			w.Header().Set("Cache-Control", "no-store")
			if app.voice == nil || r.URL.RawQuery != "" || !ids(r.PathValue("id")) {
				writeError(w, errAccess)
				return
			}
			var input struct {
				Revision    int64  `json:"revision"`
				StationCode string `json:"stationCode"`
			}
			var digest string
			if r.Method == "POST" {
				if !decodeBounded(w, r, &input, 512) {
					return
				}
				var ok bool
				digest, ok = voicewire.StationDigest(input.StationCode)
				if !ok || input.Revision < 1 {
					writeError(w, errInput)
					return
				}
			}
			fp := sha256.Sum256([]byte(tokenFrom(r)))
			state, err := app.voice.ReturnVoicemail(r.Context(), s.TenantID, s.UserID, r.PathValue("id"), input.Revision, fp[:], digest)
			if err != nil {
				writeError(w, err)
				return
			}
			write(w, http.StatusOK, map[string]string{"state": state})
		}))
	}
}
