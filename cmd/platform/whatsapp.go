package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/whatsapp"
)

// CH-3 DCH-7 DCH-11. The connector supplies the exact thread and recipient.
// No browser-supplied phone, provider, tenant, routing identity or sender.
func (app *application) whatsAppReplies(w http.ResponseWriter, r *http.Request, s identity.Session) {
	w.Header().Set("Cache-Control", "private, no-store")
	link := r.PathValue("task")
	if !ids(link) || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.EscapedPath() != r.URL.Path || len(r.CookiesNamed(sessionCookie)) != 1 || r.Method != http.MethodGet && r.Method != http.MethodPost {
		writeError(w, routing.ErrNotFound)
		return
	}
	var request *whatsapp.Request
	var expected int64
	if r.Method == http.MethodPost {
		if len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != app.origin {
			writeError(w, errAccess)
			return
		}
		var data struct {
			Revision  int64  `json:"revision"`
			RequestID string `json:"requestId"`
			Text      string `json:"text"`
		}
		if !decodeBounded(w, r, &data, 32<<10) {
			return
		}
		if data.Revision < 1 || !ids(data.RequestID) || !utf8.ValidString(data.Text) || utf8.RuneCountInString(data.Text) > 4096 || strings.TrimSpace(data.Text) == "" {
			writeError(w, errInput)
			return
		}
		expected = data.Revision
		request = &whatsapp.Request{Kind: "text", ID: data.RequestID, Text: data.Text}
	}
	ctx := r.Context()
	if app.routingDB == nil {
		writeError(w, errConnector)
		return
	}
	for _, c := range app.connectors {
		f, ok := c.inbox.(*whatsapp.Fixture)
		if !ok || c.tenant != s.TenantID || !c.enabled(ctx, app) {
			continue
		}
		fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
		guard := func(task string, run func(whatsapp.Assignment) error) error {
			_, err := routing.InTenant(ctx, app.routingDB, s.TenantID, func(tx *sql.Tx) (bool, error) {
				var state, owner string
				var revision int64
				err := tx.QueryRowContext(ctx, `SELECT state,coalesce(assigned_agent_id::text,''),revision
     FROM v2_routing.interactions WHERE tenant_id=$1 AND queue_id=$2 AND id=$3 AND external_id=$4
      AND subject='Local WhatsApp' AND work_kind='standard' AND voice_deadline IS NULL FOR UPDATE`,
					s.TenantID, c.queue, link, "whatsapp:"+task).Scan(&state, &owner, &revision)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return false, err
				}
				if err != nil || owner != s.UserID || state != "active" && state != "wrap_up" || expected != 0 && expected != revision {
					slog.Warn("WhatsApp assignment denied", "tenant", s.TenantID, "task", link, "actor", s.UserID, "assigned", owner)
					return false, routing.ErrNotFound
				}
				if err = routing.RequireAgentSession(ctx, tx, s.TenantID, s.UserID, fingerprint); err != nil {
					return false, err
				}
				actor := whatsapp.Access{Tenant: c.tenant, Connection: c.connection, Task: task, User: s.UserID, Session: hex.EncodeToString(fingerprint[:]), Generation: strconv.FormatInt(revision, 10)}
				return true, run(whatsapp.Assignment{Access: actor, State: state})
			})
			return err
		}
		view, err := f.Delivery(ctx, link, guard, c.whatsAppSender, request)
		switch {
		case err == nil:
			write(w, http.StatusOK, view)
		case errors.Is(err, whatsapp.ErrThrottle):
			w.Header().Set("Retry-After", "6")
			write(w, 429, map[string]string{"error": "Replies are temporarily limited. Wait for the status to refresh."})
		case errors.Is(err, whatsapp.ErrConflict), errors.Is(err, whatsapp.ErrWindow):
			write(w, 409, map[string]string{"error": "This reply is unavailable. Check the conversation and delivery status."})
		case errors.Is(err, whatsapp.ErrUnavailable):
			writeError(w, routing.ErrNotFound)
		default:
			writeError(w, err)
		}
		return
	}
	writeError(w, routing.ErrNotFound)
}
