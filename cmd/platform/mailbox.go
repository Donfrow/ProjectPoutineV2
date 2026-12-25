package main

import (
	"errors"
	"net/http"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/mailbox"
	"projectpoutinev2/internal/routing"
)

func (app *application) mailboxRoutes(mux *http.ServeMux) {
	const route = "/api/agent/email/{task}"
	mux.HandleFunc("GET "+route, app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		box := app.tenantMailbox(r.Context(), s.TenantID)
		if box == nil {
			writeError(w, routing.ErrNotFound)
			return
		}
		messages, err := box.Read(r.Context(), s.TenantID, s.UserID, r.PathValue("task"))
		if err != nil {
			write(w, 404, map[string]string{"error": "Email unavailable."})
			return
		}
		for _, c := range app.connectors {
			if c.box == box && !c.smtp {
				for i := range messages {
					messages[i].ReceiveOnly = true
				}
			}
		}
		write(w, 200, messages)
	}))
	mux.HandleFunc("GET "+route+"/replies/{request}", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		w.Header().Set("Cache-Control", "no-store")
		box := app.tenantMailbox(r.Context(), s.TenantID)
		if box != nil {
			id, status, err := box.LookupReply(r.Context(), s.TenantID, s.UserID, r.PathValue("task"), r.PathValue("request"))
			if err == nil {
				write(w, 200, map[string]string{"messageId": id, "status": status})
				return
			}
		}
		writeError(w, routing.ErrNotFound)
	}))
	mux.HandleFunc("POST "+route+"/replies", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input struct {
			RequestID string `json:"requestId"`
			Text      string `json:"text"`
			Subject   string `json:"subject"`
		}
		if !decodeBounded(w, r, &input, 20000) {
			return
		}
		current := func() bool {
			now, err := app.identity.Session(r.Context(), tokenFrom(r))
			return err == nil && now == s
		}
		box := app.tenantMailbox(r.Context(), s.TenantID)
		if box == nil {
			writeError(w, routing.ErrNotFound)
			return
		}
		reply, err := box.Send(r.Context(), s.TenantID, s.UserID, r.PathValue("task"), input.RequestID, input.Text, input.Subject, current)
		if err != nil {
			status, msg := 404, "Email unavailable."
			switch {
			case errors.Is(err, mailbox.Conflict):
				status, msg = 409, "Check previous delivery before sending again."
			case errors.Is(err, mailbox.Invalid):
				status, msg = 422, "Check the message and subject."
			case errors.Is(err, mailbox.Disabled):
				status, msg = 409, err.Error()
			}
			write(w, status, map[string]string{"error": msg})
			return
		}
		write(w, 200, map[string]string{"messageId": reply.MessageID, "status": reply.Status})
	}))
}
