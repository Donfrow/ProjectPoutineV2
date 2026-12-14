package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const browserHeartbeat = 5 * time.Second

type browserRendezvous struct {
	mu      sync.Mutex
	current *browserAttempt
}

type browserAttempt struct {
	request, tenant, agent, interaction, binding string
	revision                                     int64
	session, offerHash, answerHash               [32]byte
	offer, code, digest, answer                  string
	parkDeadline, lastSeen                       time.Time
	claimed                                      bool
	recoverUntil                                 time.Time
	recoverRevision                              int64
	recovery                                     *browserRecovery
	nativeDeadline                               *time.Time
}

func (hub *browserRendezvous) currentAt(now time.Time) *browserAttempt {
	a := hub.current
	if a != nil && !a.validAt(now) {
		hub.current = nil
		return nil
	}
	return a
}

func (a *browserAttempt) validAt(now time.Time) bool {
	if a.recoverUntil.IsZero() {
		return now.Sub(a.lastSeen) <= browserHeartbeat
	}
	if a.recovery != nil && a.recovery.attached {
		return now.Sub(a.recovery.lastSeen) <= browserHeartbeat
	}
	return now.Before(a.recoverUntil)
}

func (hub *browserRendezvous) sweep(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			hub.mu.Lock()
			hub.currentAt(now)
			hub.mu.Unlock()
		}
	}
}

type browserStartInput struct {
	ID        string `json:"id"`
	Revision  int64  `json:"revision"`
	RequestID string `json:"requestId"`
	SDP       string `json:"sdp"`
}

func readBrowserStart(w http.ResponseWriter, r *http.Request) (browserStartInput, bool) {
	var input browserStartInput
	if !decodeBounded(w, r, &input, 16<<10) {
		return input, false
	}
	if !ids(input.ID) || !voicewire.IsUUID(input.RequestID) || input.Revision < 1 || !voicewire.BrowserSDP(input.SDP, false) {
		writeError(w, errInput)
		return input, false
	}
	return input, true
}

func (app *application) browserStart(w http.ResponseWriter, r *http.Request, owner identity.Session) {
	if app.voice == nil {
		writeError(w, errAccess)
		return
	}
	input, ok := readBrowserStart(w, r)
	if !ok {
		return
	}
	fingerprint := sha256.Sum256([]byte(tokenFrom(r)))
	offerHash := sha256.Sum256([]byte(input.SDP))
	app.browser.mu.Lock()
	defer app.browser.mu.Unlock()

	now := time.Now()
	if a := app.browser.currentAt(now); a != nil {
		if _, err := app.browserGrant(r.Context(), a); err == nil {
			if a.tenant != owner.TenantID || a.agent != owner.UserID {
				writeError(w, routing.ErrNotFound)
				return
			}
			if !a.recoverUntil.IsZero() || a.request != input.RequestID || a.interaction != input.ID || a.revision != input.Revision ||
				a.session != fingerprint || a.offerHash != offerHash {
				writeError(w, routing.ErrConflict)
				return
			}
			a.lastSeen = now
			writeBrowserStart(w, a.request, a.parkDeadline)
			return
		} else if !errors.Is(err, routing.ErrNotFound) {
			writeError(w, err)
			return
		}
		app.browser.current = nil
	}

	// This code stays in memory until the one-shot claim. An exact browser
	// retry after a platform restart generates a different digest and cannot
	// reattach to an existing, already committed reservation.
	var random [16]byte
	_, _ = rand.Read(random[:])
	code := hex.EncodeToString(random[:])
	digest, _ := voicewire.StationDigest(code)
	a := &browserAttempt{
		request: input.RequestID, tenant: owner.TenantID, agent: owner.UserID, interaction: input.ID,
		revision: input.Revision, session: fingerprint, offerHash: offerHash,
		offer: input.SDP, code: code, digest: digest, lastSeen: now,
	}
	binding, deadline, nativeDeadline, err := app.voice.AnswerBrowser(r.Context(), a.tenant, a.agent, a.interaction, a.revision, a.digest, a.session)
	if err != nil {
		writeError(w, err)
		return
	}
	a.binding, a.parkDeadline = binding, deadline
	a.nativeDeadline = nativeDeadline
	app.browser.current = a
	writeBrowserStart(w, a.request, a.parkDeadline)
}

func writeBrowserStart(w http.ResponseWriter, request string, deadline time.Time) {
	write(w, http.StatusOK, struct {
		RequestID string    `json:"requestId"`
		Deadline  time.Time `json:"deadline"`
	}{request, deadline})
}

func (app *application) browserGrant(ctx context.Context, a *browserAttempt) (time.Time, error) {
	binding, deadline, err := app.voice.BrowserGrant(ctx, a.tenant, a.agent, a.interaction, a.digest, a.session)
	if err != nil {
		return time.Time{}, err
	}
	if binding != a.binding {
		return time.Time{}, routing.ErrNotFound
	}
	if deadline.After(a.parkDeadline) {
		a.answer = ""
	}
	return deadline, nil
}

func (app *application) browserPoll(w http.ResponseWriter, r *http.Request, owner identity.Session) {
	if app.voice == nil {
		writeError(w, errAccess)
		return
	}
	var input struct {
		RequestID string `json:"requestId"`
	}
	if !decodeBounded(w, r, &input, 1024) {
		return
	}
	if !voicewire.IsUUID(input.RequestID) {
		writeError(w, errInput)
		return
	}
	app.browser.mu.Lock()
	defer app.browser.mu.Unlock()
	now := time.Now()
	a := app.browser.currentAt(now)
	if a == nil || a.tenant != owner.TenantID || a.agent != owner.UserID ||
		a.session != sha256.Sum256([]byte(tokenFrom(r))) {
		writeError(w, routing.ErrNotFound)
		return
	}
	if !a.recoverUntil.IsZero() {
		app.pollBrowserRecovery(w, r, a, input.RequestID, now)
		return
	}
	if a.request != input.RequestID {
		writeError(w, routing.ErrNotFound)
		return
	}
	if _, err := app.browserGrant(r.Context(), a); err != nil {
		writeError(w, err)
		return
	}
	a.lastSeen = now
	write(w, http.StatusOK, struct {
		SDP string `json:"sdp,omitempty"`
	}{a.answer})
}

func (app *application) browserSidecar(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var input voicewire.BrowserMessage
		if !voiceRequest(w, r, path, &input) {
			return
		}
		claim := path == voicewire.BrowserClaimPath
		result := path == voicewire.BrowserResultPath
		if !voicewire.IsUUID(input.Binding) ||
			(claim && input.RequestID != "") || (!claim && !voicewire.IsUUID(input.RequestID)) ||
			(result && !voicewire.BrowserSDP(input.Answer, true)) || (!result && input.Answer != "") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		app.browser.mu.Lock()
		defer app.browser.mu.Unlock()
		a := app.browser.currentAt(time.Now())
		if claim && (a == nil || a.binding != input.Binding || a.claimed) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if a == nil || a.binding != input.Binding || (!claim && !a.acceptsSidecar(path, input.RequestID)) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if _, err := app.browserGrant(ctx, a); err != nil {
			if errors.Is(err, routing.ErrNotFound) {
				app.browser.current = nil
				w.WriteHeader(http.StatusNotFound)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return
		}
		switch path {
		case voicewire.BrowserClaimPath:
			offer := voicewire.BrowserOffer{RequestID: a.request, Offer: a.offer, StationCode: a.code, Deadline: a.parkDeadline, NativeDeadline: a.nativeDeadline}
			a.claimed = true
			a.offer, a.code = "", ""
			write(w, http.StatusOK, offer)
		case voicewire.BrowserResultPath:
			digest := sha256.Sum256([]byte(input.Answer))
			if a.answerHash != ([32]byte{}) {
				if a.answerHash != digest {
					w.WriteHeader(http.StatusConflict)
					return
				}
			} else {
				a.answerHash, a.answer = digest, input.Answer
			}
			w.WriteHeader(http.StatusNoContent)
		case voicewire.BrowserLeasePath:
			if a.answerHash == ([32]byte{}) {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if a.recovery != nil && input.RequestID == a.recovery.request {
				// The adapter renews this lease only after installing the peer on the station.
				a.recovery.installed = true
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func (a *browserAttempt) acceptsSidecar(path, request string) bool {
	if a.recoverUntil.IsZero() {
		return a.claimed && a.request == request
	}
	return path == voicewire.BrowserLeasePath && a.recovery != nil && a.recovery.attached && a.recovery.request == request
}
