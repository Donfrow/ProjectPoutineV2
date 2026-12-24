package main

import (
	"crypto/sha256"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const (
	callbackBrowserPendingEnv = "VOICE_CALLBACK_BROWSER_PENDING_ENABLED"
	callbackBrowserPath       = "/api/agent/voice/callback/browser/"
)

func configuredCallbackBrowserPending(value string, voiceEnabled bool) (bool, error) {
	switch value {
	case "", "false":
		return false, nil
	case "true":
		if !voiceEnabled {
			return false, errors.New("callback browser pending requires private voice ingress")
		}
		return true, nil
	default:
		return false, errors.New("invalid callback browser pending configuration")
	}
}

func (app *application) callbackBrowserPendingAvailable() bool {
	return !app.system && app.callbackBrowserPendingEnabled && app.voice != nil && app.router != nil
}

func (app *application) callbackBrowserPendingRoutes(mux *http.ServeMux) {
	if app.callbackBrowserPendingAvailable() {
		mux.HandleFunc("POST "+callbackBrowserPath+"start", app.authorized("agent", app.startCallbackBrowser))
		mux.HandleFunc("POST "+callbackBrowserPath+"poll", app.authorized("agent", app.pollCallbackBrowser))
	}
}

type callbackBrowserStartInput struct {
	AttemptID     string `json:"attemptId"`
	InteractionID string `json:"interactionId"`
	Revision      int64  `json:"revision"`
	RequestID     string `json:"requestId"`
	SDP           string `json:"sdp"`
}

type callbackBrowserPollResponse struct {
	routing.CallbackBrowserIntent
	ExtendedPrivate  bool       `json:"extendedPrivate,omitempty"`
	PrivateStation   bool       `json:"privateStation,omitempty"`
	Answer           string     `json:"answer,omitempty"`
	ReadyUntil       *time.Time `json:"readyUntil,omitempty"`
	Connected        bool       `json:"connected,omitempty"`
	EndSupported     bool       `json:"endSupported,omitempty"`
	ConnectedUntil   *time.Time `json:"connectedUntil,omitempty"`
	ConnectedLeaseID string     `json:"connectedLeaseId,omitempty"`
	ConnectedMedia   bool       `json:"connectedMedia,omitempty"`
}

func validCallbackBrowserRequest(input routing.CallbackBrowserRequest) bool {
	return voicewire.IsUUID(input.AttemptID) && voicewire.IsUUID(input.InteractionID) &&
		voicewire.IsUUID(input.RequestID) && input.Revision > 0
}

func (app *application) startCallbackBrowser(w http.ResponseWriter, r *http.Request, owner identity.Session) {
	var input callbackBrowserStartInput
	if !decodeBounded(w, r, &input, 16<<10) {
		return
	}
	scope := routing.CallbackBrowserRequest{
		AttemptID: input.AttemptID, InteractionID: input.InteractionID, Revision: input.Revision, RequestID: input.RequestID,
	}
	if !validCallbackBrowserRequest(scope) || !voicewire.BrowserSDP(input.SDP, false) {
		writeError(w, errInput)
		return
	}
	digest := sha256.Sum256([]byte(input.SDP))
	session := sha256.Sum256([]byte(tokenFrom(r)))
	store := app.callbackBrowserRouter(owner.TenantID)
	if store == nil {
		writeError(w, routing.ErrNotFound)
		return
	}
	var receipt routing.CallbackBrowserIntent
	var err error
	if binding := app.callbackBrowserBinding; binding != nil {
		receipt, err = binding.start(r.Context(), owner.TenantID, owner.UserID, session, scope, digest, input.SDP)
	} else {
		receipt, err = store.StartCallbackBrowser(r.Context(), owner.TenantID, owner.UserID, scope, digest, session)
	}
	if err != nil {
		if errors.Is(err, errCallbackBindUnconfirmed) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		writeError(w, err)
		return
	}
	if app.callbackBrowserLink != nil && app.callbackBrowserBinding == nil {
		if err := app.callbackBrowserLink.publish(r.Context(), owner.TenantID, owner.UserID, session, receipt, digest, input.SDP); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	write(w, http.StatusOK, receipt)
}

func (app *application) pollCallbackBrowser(w http.ResponseWriter, r *http.Request, owner identity.Session) {
	var scope routing.CallbackBrowserRequest
	if !decodeBounded(w, r, &scope, 1024) {
		return
	}
	if !validCallbackBrowserRequest(scope) {
		writeError(w, errInput)
		return
	}
	session := sha256.Sum256([]byte(tokenFrom(r)))
	store := app.callbackBrowserRouter(owner.TenantID)
	if store == nil {
		writeError(w, routing.ErrNotFound)
		return
	}
	link := app.callbackBrowserLink
	if result, exact, err := link.activePhysicalOwnerSignal(r.Context(), owner.TenantID, owner.UserID, session, scope); exact {
		w.Header().Set("Cache-Control", "no-store")
		if err != nil {
			callbackBrowserLinkFailure(w, err)
			return
		}
		result.PrivateStation = app.privateCallbackFor(owner.TenantID)
		result.ExtendedPrivate = result.PrivateStation && link.connectedV2() && result.ConnectedUntil != nil
		result.EndSupported = result.Connected && app.callbackPhysicalEndAvailable(owner.TenantID) &&
			(result.ConnectedUntil == nil || app.callbackPhysicalConnectedEndEnabled ||
				(result.ReadyUntil != nil && result.ReadyUntil.After(time.Now())))
		write(w, http.StatusOK, result)
		return
	}
	receipt, err := store.PollCallbackBrowser(r.Context(), owner.TenantID, owner.UserID, scope, session)
	if err != nil {
		if errors.Is(err, routing.ErrNotFound) && link.activeFor(owner.TenantID) && !link.physicalPickup {
			if result, ok := link.activeOwnerSignal(r.Context(), owner.TenantID, owner.UserID, session, scope, true); ok {
				w.Header().Set("Cache-Control", "no-store")
				write(w, http.StatusOK, result)
				return
			}
		}
		writeError(w, err)
		return
	}
	if binding := app.callbackBrowserBinding; binding != nil && !binding.hasProof(owner.TenantID, owner.UserID, session, receipt) {
		writeError(w, routing.ErrNotFound)
		return
	}
	if link.activeFor(owner.TenantID) {
		if result, ok := link.activeOwnerSignal(r.Context(), owner.TenantID, owner.UserID, session, scope, false); ok &&
			result.Deadline.Equal(receipt.Deadline) {
			result.PrivateStation = app.privateCallbackFor(owner.TenantID)
			w.Header().Set("Cache-Control", "no-store")
			write(w, http.StatusOK, result)
			return
		}
	} else if link != nil {
		answer := link.answer(r.Context(), owner.TenantID, owner.UserID, session, receipt)
		if answer != "" {
			w.Header().Set("Cache-Control", "no-store")
			write(w, http.StatusOK, callbackBrowserPollResponse{CallbackBrowserIntent: receipt, Answer: answer})
			return
		}
	}
	write(w, http.StatusOK, receipt)
}
