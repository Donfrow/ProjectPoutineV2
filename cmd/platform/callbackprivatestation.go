package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const privateStationEnv = "V2_CALLBACK_PRIVATE_STATION"
const privatePlanPath = voicewire.PrivateStationPlanPath

// Only the pinned executor can fetch this plan. The adapter verifies the
// capability during the local handoff. A lost handoff expires with the attempt.
type privateStationPlan struct {
	Browser     voicewire.CallbackBrowserLinkScope `json:"browser"`
	Station     callbackStationServiceClaim        `json:"station"`
	Core        string                             `json:"core"`
	Observation string                             `json:"observation"`
	Binding     string                             `json:"binding"`
	Queue       string                             `json:"queue"`
	Capability  string                             `json:"capability"`
	Deadline    time.Time                          `json:"deadline"`
}

func (link *callbackBrowserLinkService) preparePrivateStation(ctx context.Context, tx *sql.Tx, slot *callbackBrowserLinkSlot) error {
	var secret [32]byte
	rand.Read(secret[:])
	plan := &privateStationPlan{Capability: hex.EncodeToString(secret[:])}
	digest := sha256.Sum256([]byte(plan.Capability))
	i := slot.intent
	if err := tx.QueryRowContext(ctx, "SELECT core,observation FROM v2_voice.prepare_private_station($1,$2,$3,$4,$5,$6,$7,$8,$9)",
		i.Tenant, i.Attempt, link.activation.runtime, i.Agent, i.Session[:], i.Request, digest[:], link.activation.leaf[:], link.privateClaim[:]).Scan(&plan.Core, &plan.Observation); err != nil || !voicewire.IsUUID(plan.Core) || !voicewire.IsUUID(plan.Observation) {
		return errors.New("private station unavailable for this browser request")
	}
	slot.privatePlan = plan
	slot.privateDigest = hex.EncodeToString(digest[:])
	return nil
}

type privatePlanRequest struct {
	Tenant  string `json:"tenant"`
	Runtime string `json:"runtime"`
}

func (service *callbackStationService) privatePlan(w http.ResponseWriter, r *http.Request, pin [32]byte) {
	link := service.browserLink
	if link == nil || service.activation == nil || pin == ([32]byte{}) || pin != link.privateClaim || pin != service.activation.claimLeaf {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var req privatePlanRequest
	if readCallbackStationServiceRequest(w, r, privatePlanPath, &req) == nil {
		return
	}
	if !service.activation.allowsScope(req.Tenant, req.Runtime) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	slot := link.currentSlot()
	if slot == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	p := slot.takePrivatePlan(req)
	if p == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	write(w, http.StatusOK, p)
}
func (slot *callbackBrowserLinkSlot) takePrivatePlan(req privatePlanRequest) *privateStationPlan {
	slot.mu.Lock()
	defer slot.mu.Unlock()
	if slot.readyUntil.IsZero() || !slot.readyUntil.After(time.Now()) || slot.proof == ([32]byte{}) || slot.closed.Load() || slot.privatePlan == nil || slot.scope.Tenant != req.Tenant || slot.scope.Runtime != req.Runtime ||
		!slot.intent.Cutoff.After(time.Now()) || slot.station.Attempt != slot.scope.Attempt || slot.station.Tenant != req.Tenant || slot.station.Runtime != req.Runtime || slot.intent.Attempt != slot.scope.Attempt || !slot.scope.Valid() || !slot.station.valid() {
		return nil
	}
	p := slot.privatePlan
	slot.privatePlan = nil
	p.Browser, p.Station, p.Binding, p.Queue, p.Deadline = slot.scope, slot.station, slot.intent.Binding, slot.intent.Queue, slot.intent.Cutoff
	return p
}

func (link *callbackBrowserLinkService) privateBrowserPlan(w http.ResponseWriter, r *http.Request, pin [32]byte) {
	if link.privateClaim == ([32]byte{}) || link.activation == nil || pin != link.activation.leaf {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var req voicewire.PrivatePlanRequest
	if readCallbackStationServiceRequest(w, r, voicewire.PrivateBrowserPlanPath, &req) == nil {
		return
	}
	if req.Tenant != link.tenant || req.Runtime != link.activation.runtime {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	slot := link.currentSlot()
	if slot == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	slot.mu.Lock()
	if slot.closed.Load() || slot.privateDigest == "" || slot.scope.Tenant != req.Tenant || slot.scope.Runtime != req.Runtime || slot.adapter.Leaf != pin || !slot.intent.Cutoff.After(time.Now()) {
		slot.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	p := voicewire.PrivateBrowserPlan{Browser: slot.scope, Digest: slot.privateDigest, Deadline: slot.intent.Cutoff}
	slot.privateDigest = ""
	slot.mu.Unlock()
	write(w, http.StatusOK, p)
}
