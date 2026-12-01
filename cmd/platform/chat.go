package main

import (
	"context"
	"errors"
	"net/http"

	"projectpoutinev2/internal/chat"
	"projectpoutinev2/internal/identity"
)

const visitorCookie = "__Host-poutinev2-chat"

type chatMessage struct {
	MessageID string `json:"messageId"`
	Text      string `json:"text"`
}

func (app *application) chatRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /chat", serveAsset("chat.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /assets/chat.js", serveAsset("chat.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("POST /api/admin/chat/invites", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			QueueID string `json:"queueId"`
		}
		if !decode(w, r, &input) {
			return
		}
		if !ids(input.QueueID) {
			chatResult(w, 0, nil, chat.ErrNotFound)
			return
		}
		value, err := app.chats.Invite(r.Context(), s.TenantID, input.QueueID)
		chatResult(w, http.StatusCreated, value, err)
	}))
	mux.HandleFunc("POST /api/chat/start", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			InviteToken string `json:"inviteToken"`
			Proof       string `json:"proof"`
			MessageID   string `json:"messageId"`
			Text        string `json:"text"`
		}
		if !decode(w, r, &input) {
			return
		}
		view, token, err := app.chats.Start(r.Context(), input.InviteToken, input.Proof, input.MessageID, input.Text)
		if err == nil {
			http.SetCookie(w, &http.Cookie{Name: visitorCookie, Value: token, Path: "/", MaxAge: 8 * 60 * 60,
				HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
		}
		chatResult(w, http.StatusCreated, view, err)
	})
	mux.HandleFunc("GET /api/chat", func(w http.ResponseWriter, r *http.Request) {
		view, err := app.chats.ReadGuest(r.Context(), visitorFrom(r))
		chatResult(w, http.StatusOK, view, err)
	})
	type displayedThread struct {
		ExpectedThreadID string `json:"expectedThreadId"`
	}
	mux.HandleFunc("POST /api/chat/leave", func(w http.ResponseWriter, r *http.Request) {
		var input displayedThread
		if !decode(w, r, &input) {
			return
		}
		if input.ExpectedThreadID != "" && !ids(input.ExpectedThreadID) {
			chatResult(w, 0, nil, chat.ErrInput)
			return
		}
		view, err := app.chats.Leave(r.Context(), visitorFrom(r), input.ExpectedThreadID)
		chatResult(w, http.StatusOK, view, err)
	})
	mux.HandleFunc("POST /api/chat/end", func(w http.ResponseWriter, r *http.Request) {
		var input displayedThread
		if !decode(w, r, &input) {
			return
		}
		if !ids(input.ExpectedThreadID) {
			chatResult(w, 0, nil, chat.ErrInput)
			return
		}
		view, err := app.chats.End(r.Context(), visitorFrom(r), input.ExpectedThreadID)
		chatResult(w, http.StatusOK, view, err)
	})
	mux.HandleFunc("POST /api/chat/messages", func(w http.ResponseWriter, r *http.Request) {
		var input chatMessage
		if !decode(w, r, &input) {
			return
		}
		view, err := app.chats.SendGuest(r.Context(), visitorFrom(r), input.MessageID, input.Text)
		chatResult(w, http.StatusOK, view, err)
	})
	mux.HandleFunc("GET /api/agent/chat/{interactionId}", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		interaction := r.PathValue("interactionId")
		if !ids(interaction) {
			chatResult(w, 0, nil, chat.ErrNotFound)
			return
		}
		view, err := app.chats.ReadAgent(r.Context(), s.TenantID, s.UserID, interaction)
		chatResult(w, http.StatusOK, view, err)
	}))
	mux.HandleFunc("POST /api/agent/chat/{interactionId}/messages", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		interaction := r.PathValue("interactionId")
		if !ids(interaction) {
			chatResult(w, 0, nil, chat.ErrNotFound)
			return
		}
		var input chatMessage
		if !decode(w, r, &input) {
			return
		}
		view, err := app.chats.SendAgent(r.Context(), s.TenantID, s.UserID, interaction, input.MessageID, input.Text)
		chatResult(w, http.StatusOK, view, err)
	}))
}

func visitorFrom(r *http.Request) string {
	if cookie, err := r.Cookie(visitorCookie); err == nil {
		return cookie.Value
	}
	return ""
}

func (app *application) enqueueInteraction(ctx context.Context, tenant, queue, externalID, subject string) (string, error) {
	item, err := app.router.Enqueue(ctx, tenant, queue, externalID, subject)
	return item.ID, err
}

func chatResult(w http.ResponseWriter, status int, value any, err error) {
	switch {
	case err == nil:
		write(w, status, value)
	case errors.Is(err, chat.ErrUnauthenticated):
		write(w, http.StatusUnauthorized, map[string]string{"error": "a valid chat session is required"})
	case errors.Is(err, chat.ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": "this chat or queue is unavailable"})
	case errors.Is(err, chat.ErrConflict):
		write(w, http.StatusConflict, map[string]string{"error": "this chat request conflicts with its current state"})
	case errors.Is(err, chat.ErrInput):
		write(w, http.StatusUnprocessableEntity, map[string]string{"error": "check the invitation or message"})
	case errors.Is(err, chat.ErrLimit):
		write(w, http.StatusTooManyRequests, map[string]string{"error": "this chat has reached its local limit"})
	default:
		writeError(w, err)
	}
}
