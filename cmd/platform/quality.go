package main

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"strconv"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/quality"
)

func chatActor(r *http.Request, s identity.Session) quality.Actor {
	return quality.Actor{TenantID: s.TenantID, UserID: s.UserID, Role: s.Role, Fingerprint: sha256.Sum256([]byte(tokenFrom(r)))}
}

func (app *application) qualityRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/agent/quality", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		items, err := app.quality.Shared(r.Context(), chatActor(r, s))
		qualityResult(w, http.StatusOK, map[string]any{"items": items}, err)
	}))
	for role, path := range map[string]string{"agent": "/api/agent/quality/{id}", "quality": "/api/quality/evidence/{id}/feedback"} {
		handler := app.authorized(role, func(w http.ResponseWriter, r *http.Request, s identity.Session) {
			var command *quality.FeedbackCommand
			if r.Method == http.MethodPost {
				command = new(quality.FeedbackCommand)
				if !decode(w, r, command) {
					return
				}
			}
			view, err := app.quality.Feedback(r.Context(), chatActor(r, s), r.PathValue("id"), command)
			qualityResult(w, http.StatusOK, view, err)
		})
		mux.HandleFunc("GET "+path, handler)
		mux.HandleFunc("POST "+path, handler)
	}
	mux.HandleFunc("POST /api/quality/survey-review", app.authorized("quality", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var in struct {
			ID string `json:"id"`
		}
		if !decodeBounded(w, r, &in, 256) {
			return
		}
		if app.voice == nil || !ids(in.ID) {
			writeError(w, errInput)
			return
		}
		if err := app.voice.ReviewSurvey(r.Context(), s.TenantID, s.UserID, in.ID); err != nil {
			writeError(w, err)
			return
		}
		write(w, 200, map[string]bool{"reviewed": true})
	}))
	mux.HandleFunc("GET /api/quality", app.authorized("quality", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		items, err := app.quality.Queue(r.Context(), chatActor(r, s))
		out := map[string]any{"items": items}
		if err == nil && app.voice != nil {
			w.Header().Set("Cache-Control", "no-store")
			if surveys, e := app.voice.SurveyReviews(r.Context(), s.TenantID, s.UserID); e == nil {
				out["surveys"] = surveys
			} else {
				out["surveyUnavailable"] = true
			}
		}
		qualityResult(w, http.StatusOK, out, err)
	}))
	mux.HandleFunc("GET /api/quality/evidence/{id}", app.qualityByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		view, err := app.quality.Evidence(r.Context(), chatActor(r, s), id)
		qualityResult(w, http.StatusOK, view, err)
	}))
	mux.HandleFunc("POST /api/quality/evidence/{id}/evaluate", app.qualityByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		var input struct {
			ScorecardID string           `json:"scorecardId"`
			Version     int64            `json:"version"`
			Answers     map[string]*bool `json:"answers"`
		}
		if !decode(w, r, &input) {
			return
		}
		if !ids(input.ScorecardID) || input.Version < 1 || input.Answers == nil {
			qualityResult(w, 0, nil, quality.ErrInput)
			return
		}
		evaluation, err := app.quality.Evaluate(r.Context(), chatActor(r, s), id, input.ScorecardID, input.Version, input.Answers)
		qualityResult(w, http.StatusOK, evaluation, err)
	}))
	mux.HandleFunc("GET /api/quality/scorecards", app.authorized("quality", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		cards, err := app.quality.Cards(r.Context(), chatActor(r, s))
		qualityResult(w, http.StatusOK, map[string]any{"scorecards": cards}, err)
	}))
	mux.HandleFunc("POST /api/quality/scorecards", app.authorized("quality", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			Name      string             `json:"name"`
			Questions []quality.Question `json:"questions"`
		}
		if !decode(w, r, &input) {
			return
		}
		card, err := app.quality.CreateCard(r.Context(), chatActor(r, s), input.Name, input.Questions)
		qualityResult(w, http.StatusCreated, card, err)
	}))
	mux.HandleFunc("POST /api/quality/scorecards/{id}/versions", app.qualityByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		var input struct {
			ExpectedHead int64              `json:"expectedHead"`
			Questions    []quality.Question `json:"questions"`
		}
		if !decode(w, r, &input) {
			return
		}
		if input.ExpectedHead < 1 {
			qualityResult(w, 0, nil, quality.ErrInput)
			return
		}
		card, err := app.quality.AddVersion(r.Context(), chatActor(r, s), id, input.ExpectedHead, input.Questions)
		qualityResult(w, http.StatusCreated, card, err)
	}))
	mux.HandleFunc("GET /api/quality/scorecards/{id}/versions/{number}", app.qualityByID(func(w http.ResponseWriter, r *http.Request, s identity.Session, id string) {
		number, err := strconv.ParseInt(r.PathValue("number"), 10, 64)
		if err != nil || number < 1 {
			qualityResult(w, 0, nil, quality.ErrNotFound)
			return
		}
		view, err := app.quality.Version(r.Context(), chatActor(r, s), id, number)
		qualityResult(w, http.StatusOK, view, err)
	}))
}

func (app *application) qualityByID(handle func(http.ResponseWriter, *http.Request, identity.Session, string)) http.HandlerFunc {
	return app.authorized("quality", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		id := r.PathValue("id")
		if !ids(id) {
			qualityResult(w, 0, nil, quality.ErrNotFound)
			return
		}
		handle(w, r, s, id)
	})
}

func qualityResult(w http.ResponseWriter, status int, value any, err error) {
	w.Header().Set("Cache-Control", "no-store")
	switch {
	case err == nil:
		write(w, status, value)
	case errors.Is(err, quality.ErrInput):
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
	case errors.Is(err, quality.ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.Is(err, quality.ErrConflict), errors.Is(err, quality.ErrLimit):
		write(w, http.StatusConflict, map[string]string{"error": err.Error()})
	default:
		writeError(w, err)
	}
}
