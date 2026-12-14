package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
)

type browserRecovery struct {
	request, offer, answer string
	offerHash, answerHash  [32]byte
	lastSeen               time.Time
	claimed, attached      bool
	installed              bool
}

func (app *application) recoveryGrant(ctx context.Context, a *browserAttempt) (voice.BrowserRecoveryGrant, error) {
	grant, err := app.voice.BrowserRecovery(ctx, a.tenant, a.agent, a.interaction, a.digest, a.session)
	if err != nil {
		return grant, err
	}
	if grant.Binding != a.binding {
		return voice.BrowserRecoveryGrant{}, routing.ErrNotFound
	}
	return grant, nil
}

func (a *browserAttempt) ownedBy(owner identity.Session, token, interaction string) bool {
	return a != nil && a.tenant == owner.TenantID && a.agent == owner.UserID && a.interaction == interaction &&
		a.session == sha256.Sum256([]byte(token))
}

func (app *application) browserRecoveryStatus(w http.ResponseWriter, r *http.Request, owner identity.Session) {
	if app.voice == nil {
		writeError(w, errAccess)
		return
	}
	var input struct {
		ID       string `json:"id"`
		Revision int64  `json:"revision"`
	}
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	if !ids(input.ID) || input.Revision < 1 {
		writeError(w, errInput)
		return
	}
	app.browser.mu.Lock()
	defer app.browser.mu.Unlock()
	a := app.browser.currentAt(time.Now())
	if !a.ownedBy(owner, tokenFrom(r), input.ID) || a.recoverUntil.IsZero() || a.recovery != nil {
		writeError(w, routing.ErrNotFound)
		return
	}
	grant, err := app.recoveryGrant(r.Context(), a)
	if err != nil {
		writeError(w, err)
		return
	}
	if grant.Ending || grant.Revision != a.recoverRevision || input.Revision != a.recoverRevision ||
		!time.Now().Before(a.recoverUntil) {
		writeError(w, routing.ErrNotFound)
		return
	}
	write(w, http.StatusOK, voicewire.BrowserRecoveryDeadline{Deadline: a.recoverUntil})
}

func (app *application) browserRecover(w http.ResponseWriter, r *http.Request, owner identity.Session) {
	if app.voice == nil {
		writeError(w, errAccess)
		return
	}
	input, ok := readBrowserStart(w, r)
	if !ok {
		return
	}
	app.browser.mu.Lock()
	defer app.browser.mu.Unlock()
	a := app.browser.currentAt(time.Now())
	if !a.ownedBy(owner, tokenFrom(r), input.ID) {
		writeError(w, routing.ErrNotFound)
		return
	}
	if a.recoverUntil.IsZero() || input.RequestID == a.request {
		writeError(w, routing.ErrConflict)
		return
	}
	grant, err := app.recoveryGrant(r.Context(), a)
	if err != nil {
		writeError(w, err)
		return
	}
	now := time.Now()
	if grant.Ending || grant.Revision != a.recoverRevision || input.Revision != a.recoverRevision || !now.Before(a.recoverUntil) {
		writeError(w, routing.ErrConflict)
		return
	}
	hash := sha256.Sum256([]byte(input.SDP))
	if a.recovery == nil {
		a.recovery = &browserRecovery{request: input.RequestID, offer: input.SDP, offerHash: hash, lastSeen: now}
	} else if a.recovery.request != input.RequestID || a.recovery.offerHash != hash {
		writeError(w, routing.ErrConflict)
		return
	}
	// Only a scoped Poll renews the installed peer. Retries never reset grace.
	writeBrowserStart(w, a.recovery.request, a.recoverUntil)
}

func (app *application) pollBrowserRecovery(w http.ResponseWriter, r *http.Request, a *browserAttempt, request string, now time.Time) {
	candidate := a.recovery
	if candidate == nil || candidate.request != request {
		writeError(w, routing.ErrNotFound)
		return
	}
	grant, err := app.recoveryGrant(r.Context(), a)
	if err != nil {
		writeError(w, err)
		return
	}
	// A pending candidate cannot attach after End. Keep the transferred peer's
	// heartbeat live until the switch terminates the already established pair.
	if !a.validAt(time.Now()) || (grant.Ending && !candidate.attached) ||
		(!grant.Ending && grant.Revision != a.recoverRevision) {
		writeError(w, routing.ErrNotFound)
		return
	}
	candidate.lastSeen = now
	write(w, http.StatusOK, struct {
		SDP      string `json:"sdp,omitempty"`
		Attached bool   `json:"attached,omitempty"`
	}{candidate.answer, candidate.installed})
}

func (app *application) browserRecoverySidecar(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input voicewire.BrowserRecoveryMessage
		if !voiceRequest(w, r, path, &input) {
			return
		}
		claim := path == voicewire.BrowserRecoveryClaimPath
		lost := path == voicewire.BrowserRecoveryLostPath
		result := path == voicewire.BrowserRecoveryResultPath
		if !voicewire.IsUUID(input.Binding) || !voicewire.IsUUID(input.StationID) ||
			((lost || claim) && input.RequestID != "") || (!(lost || claim) && !voicewire.IsUUID(input.RequestID)) ||
			(result && !voicewire.BrowserSDP(input.Answer, true)) || (!result && input.Answer != "") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		app.browser.mu.Lock()
		defer app.browser.mu.Unlock()
		a := app.browser.currentAt(time.Now())
		if a == nil || !a.claimed || a.binding != input.Binding || a.request != input.StationID ||
			(!lost && a.recoverUntil.IsZero()) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		grant, err := app.recoveryGrant(ctx, a)
		if errors.Is(err, routing.ErrNotFound) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		now := time.Now()
		if !a.validAt(now) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if grant.Ending {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if lost {
			if a.recoverUntil.IsZero() {
				a.recoverRevision = grant.Revision
				a.recoverUntil = now.Add(voicewire.BrowserRecoveryLimit)
				if grant.Deadline.Before(a.recoverUntil) {
					a.recoverUntil = grant.Deadline
				}
				a.answer = ""
			}
			if grant.Revision != a.recoverRevision || (a.recovery != nil && a.recovery.attached) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			write(w, http.StatusOK, voicewire.BrowserRecoveryDeadline{Deadline: a.recoverUntil})
			return
		}
		if grant.Revision != a.recoverRevision || !now.Before(a.recoverUntil) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		candidate := a.recovery
		if claim {
			if candidate == nil || candidate.claimed {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			offer := voicewire.BrowserRecoveryOffer{RequestID: candidate.request, Offer: candidate.offer, Deadline: a.recoverUntil}
			candidate.claimed, candidate.offer = true, ""
			write(w, http.StatusOK, offer)
			return
		}
		if candidate == nil || !candidate.claimed || candidate.request != input.RequestID {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if result {
			hash := sha256.Sum256([]byte(input.Answer))
			if candidate.answerHash == ([32]byte{}) {
				candidate.answerHash, candidate.answer = hash, input.Answer
			} else if candidate.answerHash != hash {
				w.WriteHeader(http.StatusConflict)
				return
			}
		} else {
			if candidate.answerHash == ([32]byte{}) || now.Sub(candidate.lastSeen) > browserHeartbeat {
				w.WriteHeader(http.StatusConflict)
				return
			}
			candidate.attached, candidate.answer = true, ""
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
