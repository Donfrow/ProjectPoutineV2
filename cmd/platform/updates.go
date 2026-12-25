package main

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

func (app *application) workspaceSession(s identity.Session) any {
	return struct {
		identity.Session
		Updates bool `json:"workspaceUpdates,omitempty"`
	}{s, app.updatesEnabled && (s.Role == "agent" || s.Role == "supervisor")}
}

type workspaceTicket struct {
	Ticket   string `json:"ticket"`
	TenantID string `json:"tenantId"`
	UserID   string `json:"userId"`
}

// updateRoutes is only mounted on the public tenant gateway. The browser
// passes the one-use secret in the request body, never in a URL or cookie.
func (app *application) updateRoutes(mux *http.ServeMux) {
	for _, role := range []string{"agent", "supervisor"} {
		path := "/api/" + role
		bind := func(action string, handler signedHandler) {
			endpoint := path + "/updates/" + action
			authorized := app.authorized(role, handler)
			mux.HandleFunc("POST "+endpoint, func(w http.ResponseWriter, r *http.Request) {
				if !app.updatesEnabled || r.URL.EscapedPath() != endpoint || r.URL.RawQuery != "" {
					writeError(w, routing.ErrNotFound)
					return
				}
				if len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != app.origin {
					writeError(w, errAccess)
					return
				}
				if len(r.CookiesNamed(sessionCookie)) != 1 {
					writeError(w, identity.ErrSession)
					return
				}
				_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(3 * time.Second))
				authorized(w, r)
			})
		}
		validTarget := func(w http.ResponseWriter, voice string) bool {
			if voice != "" && (role != "agent" || !ids(voice)) {
				writeError(w, errInput)
				return false
			}
			return true
		}
		bind("ticket", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
			var in struct {
				VoiceID string `json:"voiceId"`
			}
			if !decodeBounded(w, r, &in, 512) || !validTarget(w, in.VoiceID) {
				return
			}
			ticket, err := app.identity.IssueUpdate(r.Context(), s, tokenFrom(r), in.VoiceID)
			if err != nil {
				updateError(w, err)
				return
			}
			write(w, http.StatusOK, workspaceTicket{ticket, s.TenantID, s.UserID})
		})
		bind("redeem", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
			var in struct {
				Ticket  string `json:"ticket"`
				VoiceID string `json:"voiceId"`
			}
			if !decodeBounded(w, r, &in, 512) || !validTarget(w, in.VoiceID) {
				return
			}
			token := tokenFrom(r)
			if err := app.identity.RedeemUpdate(r.Context(), s, token, in.VoiceID, in.Ticket); err != nil {
				updateError(w, err)
				return
			}

			// Re-enter the normal GET handler for a fresh authorization and
			// snapshot, including the mTLS hop for split Live Supervision.
			target := &url.URL{Path: path}
			if in.VoiceID != "" {
				target.RawQuery = url.Values{"voiceId": {in.VoiceID}}.Encode()
			}
			snapshot := (&http.Request{Method: http.MethodGet, URL: target, RequestURI: target.RequestURI(),
				Host: r.Host, Header: make(http.Header), Body: http.NoBody}).WithContext(r.Context())
			snapshot.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
			mux.ServeHTTP(w, snapshot)
		})
	}
}

func updateError(w http.ResponseWriter, err error) {
	if errors.Is(err, identity.ErrTicket) {
		err = errAccess
	}
	writeError(w, err)
}
