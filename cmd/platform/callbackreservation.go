package main

import (
	"crypto/sha256"
	"database/sql"
	"net/http"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

func (app *application) reserveAgentCallback(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		InteractionID string `json:"interactionId"`
		Revision      int64  `json:"revision"`
		RequestID     string `json:"requestId"`
	}
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	if !voicewire.IsUUID(input.InteractionID) || input.Revision < 1 || !voicewire.IsUUID(input.RequestID) {
		writeError(w, errInput)
		return
	}
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	reservation, err := app.router.ReserveCallback(r.Context(), session.TenantID, session.UserID,
		input.InteractionID, input.RequestID, input.Revision, fingerprint)
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, http.StatusOK, reservation)
}

func (app *application) agentCallbackReservation(w http.ResponseWriter, r *http.Request, session identity.Session) {
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	reservation, err := app.router.CallbackReservation(r.Context(), session.TenantID, session.UserID, fingerprint)
	if err != nil {
		writeError(w, err)
		return
	}
	type browserView struct {
		Revision     int64  `json:"revision"`
		RequestID    string `json:"requestId,omitempty"`
		Active       bool   `json:"active,omitempty"`
		EndSupported bool   `json:"endSupported,omitempty"`
	}
	type reservationView struct {
		*routing.CallbackReservation
		PlatformFault bool                      `json:"platformFault,omitempty"`
		CallLater     *callbackCallLaterOptions `json:"callLater,omitempty"`
		Browser       *browserView              `json:"browser,omitempty"`
	}
	var view *reservationView
	if reservation != nil {
		view = &reservationView{CallbackReservation: reservation}
		if store := app.callbackBrowserRouter(session.TenantID); app.callbackBrowserPendingAvailable() && store != nil {
			metadata, err := store.CallbackBrowserMetadata(r.Context(), session.TenantID, session.UserID, reservation.AttemptID, fingerprint)
			if err != nil {
				writeError(w, err)
				return
			}
			link := app.callbackBrowserLink
			active := link.activeFor(session.TenantID)
			if metadata == nil && active {
				metadata = link.activeReservation(r.Context(), session.TenantID, session.UserID, fingerprint, reservation)
			}
			if binding := app.callbackBrowserBinding; binding != nil && metadata != nil && metadata.RequestID != "" &&
				!binding.hasProof(session.TenantID, session.UserID, fingerprint, routing.CallbackBrowserIntent{
					AttemptID: reservation.AttemptID, InteractionID: reservation.InteractionID,
					RequestID: metadata.RequestID, Revision: metadata.Revision, Deadline: reservation.Deadline,
				}) {
				metadata = nil
			}
			if metadata != nil {
				view.Browser = &browserView{Revision: metadata.Revision, RequestID: metadata.RequestID, Active: active}
				if active {
					w.Header().Set("Cache-Control", "no-store")
				}
			}
		}
	}
	if view == nil && app.callbackBrowserPendingAvailable() {
		connected, metadata, endSupported := app.callbackBrowserLink.physicalOwnerReservation(r.Context(), session.TenantID,
			session.UserID, fingerprint, app.callbackPhysicalConnectedEndEnabled)
		if connected != nil && metadata != nil {
			w.Header().Set("Cache-Control", "no-store")
			view = &reservationView{CallbackReservation: connected, Browser: &browserView{Revision: metadata.Revision,
				RequestID: metadata.RequestID, Active: true, EndSupported: endSupported && app.callbackPhysicalEndAvailable(session.TenantID)}}
			if view.Browser.EndSupported && app.callbackCallLaterEnabled && app.privateCallbackFor(session.TenantID) {
				view.CallLater = app.readCallbackCallLaterOptions(r, session, &callbackPhysicalWrapView{AttemptID: connected.AttemptID, InteractionID: connected.InteractionID, Revision: metadata.Revision + 1})
			}
		}
	}
	if view != nil && app.privateCallbackFor(session.TenantID) && app.callbackCallLaterEnabled {
		fault, err := routing.InTenant(r.Context(), app.routingDB, session.TenantID, func(tx *sql.Tx) (bool, error) {
			var flagged bool
			err := tx.QueryRowContext(r.Context(), `SELECT coalesce((SELECT reason_kind='system' AND reason_label='Platform fault'
 FROM v2_routing.callback_pauses WHERE tenant_id=$1 AND interaction_id=$2 ORDER BY revision DESC LIMIT 1),false)`,
				session.TenantID, view.InteractionID).Scan(&flagged)
			return flagged, err
		})
		if err != nil {
			writeError(w, err)
			return
		}
		view.PlatformFault = fault
	}
	write(w, http.StatusOK, struct {
		Reservation *reservationView `json:"reservation"`
	}{Reservation: view})
}

func (app *application) cancelAgentCallback(w http.ResponseWriter, r *http.Request, session identity.Session) {
	var input struct {
		AttemptID string `json:"attemptId"`
	}
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	if !voicewire.IsUUID(input.AttemptID) {
		writeError(w, errInput)
		return
	}
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	reservation, err := app.router.CancelCallback(r.Context(), session.TenantID, session.UserID, input.AttemptID, fingerprint)
	if err != nil {
		writeError(w, err)
		return
	}
	if app.callbackBrowserLink != nil {
		app.stopCallbackBrowserLink(fingerprint, input.AttemptID)
	}
	write(w, http.StatusOK, reservation)
}
