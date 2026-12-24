package main

import (
	"crypto/sha256"
	"net/http"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/voicewire"
)

func (app *application) monitorRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/media-grants", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var in struct {
			User  string `json:"user"`
			Queue string `json:"queue"`
			Mode  string `json:"mode"`
			Allow *bool  `json:"allow"`
		}
		if !decodeBounded(w, r, &in, 512) {
			return
		}
		if app.voice == nil || !ids(in.User, in.Queue) || in.Allow == nil {
			writeError(w, errInput)
			return
		}
		if err := app.voice.MediaGrant(r.Context(), s.TenantID, s.UserID, in.User, in.Queue, in.Mode, *in.Allow); err != nil {
			writeError(w, err)
			return
		}
		write(w, 200, map[string]bool{"changed": true})
	}))
	mux.HandleFunc("GET /api/supervisor/media", app.authorized("supervisor", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		w.Header().Set("Cache-Control", "no-store")
		if app.voice == nil {
			writeError(w, errAccess)
			return
		}
		choices, err := app.voice.MonitorChoices(r.Context(), s.TenantID, s.UserID)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, 200, map[string]any{"choices": choices})
	}))
	mux.HandleFunc("POST /api/supervisor/media", app.authorized("supervisor", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var in struct {
			Attempt string `json:"attempt"`
			Mode    string `json:"mode"`
			Code    string `json:"code"`
		}
		if !decodeBounded(w, r, &in, 512) {
			return
		}
		digest, valid := voicewire.StationDigest(in.Code)
		if app.voice == nil || !voicewire.IsUUID(in.Attempt) || (in.Mode != "stop" && !valid) {
			writeError(w, errInput)
			return
		}
		if err := app.voice.Monitor(r.Context(), s.TenantID, s.UserID, in.Attempt, in.Mode, digest, sha256.Sum256([]byte(tokenFrom(r)))); err != nil {
			writeError(w, err)
			return
		}
		write(w, 200, map[string]bool{"requested": true})
	}))
}
func (app *application) monitorIngress(w http.ResponseWriter, r *http.Request) {
	var q voicewire.Claim
	if !voiceRequest(w, r, voicewire.MonitorPath, &q) {
		return
	}
	if !q.Valid() {
		w.WriteHeader(400)
		return
	}
	cmd, err := app.voice.MonitorClaim(r.Context(), q)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if !cmd.Valid() {
		w.WriteHeader(204)
		return
	}
	write(w, 200, cmd)
}
