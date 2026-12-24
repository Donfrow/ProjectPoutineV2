package main

import (
	"bytes"
	"net/http"
	"projectpoutinev2/internal/identity"
	rec "projectpoutinev2/internal/recordingevidence"
	"time"
)

func (app *application) recordingIngress(mux *http.ServeMux) {
	mux.HandleFunc("POST "+rec.NativePath, func(w http.ResponseWriter, r *http.Request) {
		var report rec.NativeReport
		if !voiceRequest(w, r, rec.NativePath, &report) {
			return
		}
		d, err := app.voice.RecordingReport(r.Context(), report)
		clear(report.In)
		clear(report.Out)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		write(w, 200, d)
	})
}
func (app *application) recordingRoutes(mux *http.ServeMux) {
	if app.voice == nil {
		return
	}
	mux.HandleFunc("POST /api/agent/recording", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var in struct {
			ID       string `json:"ID"`
			Action   string `json:"Action"`
			Revision int64  `json:"Revision"`
		}
		if !decodeBounded(w, r, &in, 512) {
			return
		}
		if !ids(in.ID) {
			writeError(w, errInput)
			return
		}
		d, err := app.voice.RecordingControl(r.Context(), s.TenantID, s.UserID, in.ID, in.Action, in.Revision)
		if err != nil {
			writeError(w, errAccess)
			return
		}
		write(w, 200, d)
	}))
	mux.HandleFunc("POST /api/admin/recording-grants", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var in struct {
			Reviewer string `json:"Reviewer"`
			Queue    string `json:"Queue"`
			Allow    *bool  `json:"Allow"`
		}
		if !decodeBounded(w, r, &in, 512) {
			return
		}
		if !ids(in.Reviewer, in.Queue) || in.Allow == nil {
			writeError(w, errInput)
			return
		}
		if err := app.voice.RecordingGrant(r.Context(), s.TenantID, s.UserID, in.Reviewer, in.Queue, *in.Allow); err != nil {
			writeError(w, errAccess)
			return
		}
		w.WriteHeader(204)
	}))
	mux.HandleFunc("GET /api/quality/recordings", app.authorized("quality", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		w.Header().Set("Cache-Control", "no-store")
		items, err := app.voice.Recordings(r.Context(), s.TenantID, s.UserID)
		if err != nil {
			writeError(w, errAccess)
			return
		}
		write(w, 200, items)
	}))
	mux.HandleFunc("GET /api/quality/recordings/{id}", app.authorized("quality", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		if !ids(id) {
			writeError(w, errInput)
			return
		}
		wav, err := app.voice.PlayRecording(r.Context(), s.TenantID, s.UserID, id)
		if err != nil {
			writeError(w, errAccess)
			return
		}
		defer clear(wav)
		w.Header().Set("Content-Type", "audio/wav")
		http.ServeContent(w, r, "segment.wav", time.Time{}, bytes.NewReader(wav))
	}))
}
