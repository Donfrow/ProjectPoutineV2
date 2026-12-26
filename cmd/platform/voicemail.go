package main

import (
	"bytes"
	"errors"
	"net/http"
	"strings"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

func (app *application) voicemailRoutes(mux *http.ServeMux) {
	app.returnRoutes(mux)
	for _, role := range []string{"agent", "quality"} {
		mux.HandleFunc("GET /api/"+role+"/voicemail/{id}/audio", app.authorized(role, app.voicemailAudio))
	}
	mux.HandleFunc("GET /api/quality/voicemails", app.authorized("quality", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		if app.voice == nil {
			writeError(w, errAccess)
			return
		}
		items, err := app.voice.VoicemailReviews(r.Context(), s.TenantID, s.UserID)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, map[string]any{"items": items})
	}))
	mux.HandleFunc("GET /api/admin/voicemail/quality-queues", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		if app.voice == nil {
			writeError(w, errAccess)
			return
		}
		cursor, hasCursor := strings.CutPrefix(r.URL.RawQuery, "cursor=")
		if r.URL.ForceQuery || (r.URL.RawQuery != "" && (!hasCursor || cursor == "")) {
			writeError(w, errInput)
			return
		}
		grants, err := app.voice.PlaybackGrantPage(r.Context(), s.TenantID, s.UserID, cursor)
		if errors.Is(err, voice.ErrPlaybackCursor) {
			writeError(w, errInput)
			return
		}
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, grants)
	}))
	mux.HandleFunc("POST /api/admin/voicemail/quality-queues", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		if app.voice == nil {
			writeError(w, errAccess)
			return
		}
		var input struct {
			ReviewerID string `json:"reviewerId"`
			QueueID    string `json:"queueId"`
			Allow      *bool  `json:"allow"`
		}
		if !decodeBounded(w, r, &input, 1024) {
			return
		}
		if !ids(input.ReviewerID, input.QueueID) || input.Allow == nil {
			writeError(w, errInput)
			return
		}
		if err := app.voice.SetVoicemailGrant(r.Context(), s.TenantID, s.UserID, input.ReviewerID, input.QueueID, *input.Allow); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/admin/voicemail/{id}/purge", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		if app.voice == nil {
			writeError(w, errAccess)
			return
		}
		var input struct{}
		if !decodeBounded(w, r, &input, 64) {
			return
		}
		id := r.PathValue("id")
		if !ids(id) {
			writeError(w, errInput)
			return
		}
		if err := app.voice.PurgeVoicemail(r.Context(), s.TenantID, s.UserID, id); err != nil {
			writeError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}

func (app *application) voicemailAudio(w http.ResponseWriter, r *http.Request, s identity.Session) {
	w.Header().Set("Cache-Control", "private, no-store")
	if app.voice == nil {
		writeError(w, errAccess)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery || !ids(r.PathValue("id")) {
		writeError(w, errInput)
		return
	}
	data, err := app.voice.VoicemailAudio(r.Context(), s.TenantID, s.UserID, s.Role, r.PathValue("id"))
	if err != nil {
		writeError(w, err)
		return
	}
	defer clear(data)
	if values := r.Header.Values("Range"); len(values) > 1 || strings.Contains(r.Header.Get("Range"), ",") {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	http.ServeContent(w, r, "voicemail.wav", time.Time{}, bytes.NewReader(data))
}

func voicemailUploadHandler(store *voice.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var upload voicewire.VoicemailUpload
		if !voiceRequest(w, r, voicewire.VoicemailUploadPath, &upload) {
			return
		}
		defer clear(upload.PCMU)
		if !upload.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		outcome, err := store.ReceiveVoicemail(r.Context(), upload)
		switch {
		case errors.Is(err, voice.ErrUnknownBinding):
			w.WriteHeader(http.StatusNotFound)
		case err != nil:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			write(w, http.StatusOK, map[string]string{"outcome": outcome})
		}
	}
}
