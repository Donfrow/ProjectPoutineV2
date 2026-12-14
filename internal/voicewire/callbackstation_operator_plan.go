package voicewire

import (
	"bytes"
	"encoding/json"
	"errors"

	"projectpoutinev2/internal/wirejson"
)

const (
	CallbackStationOperatorPlanMaxBytes = 4096
	CallbackStationOperatorPlanDomain   = "callback-station-operator-plan-v1\n"
)

// CallbackStationOperatorPlan identifies the offered interaction and the
// authorities the installed operator will stage before the agent reserves it.
type CallbackStationOperatorPlan struct {
	Tenant             string `json:"tenant"`
	Binding            string `json:"binding"`
	Queue              string `json:"queue"`
	Observation        string `json:"observation"`
	Generation         string `json:"generation"`
	VoicePod           string `json:"voicePod"`
	SwitchCore         string `json:"switchCore"`
	AdapterBoot        string `json:"adapterBoot"`
	LauncherLeaf       string `json:"launcherLeaf"`
	AdapterLeaf        string `json:"adapterLeaf"`
	ClaimLeaf          string `json:"claimLeaf"`
	WitnessLeaf        string `json:"witnessLeaf"`
	Interaction        string `json:"interaction"`
	Agent              string `json:"agent"`
	SessionFingerprint string `json:"sessionFingerprint"`
	ReserveRequest     string `json:"reserveRequest"`
	PrepareRequest     string `json:"prepareRequest"`
	Runtime            string `json:"runtime"`
	NativeRequest      string `json:"nativeRequest"`
	AdapterGrant       string `json:"adapterGrant"`
	TokenDigest        string `json:"tokenDigest"`
	OfferRevision      int64  `json:"offerRevision"`
}

func DecodeCallbackStationOperatorPlan(raw []byte) (CallbackStationOperatorPlan, error) {
	invalid := errors.New("invalid callback Station operator plan")
	var plan CallbackStationOperatorPlan
	if len(raw) > CallbackStationOperatorPlanMaxBytes || !wirejson.Decode(raw, &plan) ||
		plan.OfferRevision < 1 || plan.OfferRevision > 9007199254740991 {
		return CallbackStationOperatorPlan{}, invalid
	}
	canonical, err := json.Marshal(plan)
	if err != nil || !bytes.Equal(canonical, raw) {
		return CallbackStationOperatorPlan{}, invalid
	}
	for _, id := range []string{plan.Tenant, plan.Binding, plan.Queue, plan.Observation, plan.Generation, plan.VoicePod,
		plan.SwitchCore, plan.AdapterBoot, plan.Interaction, plan.Agent, plan.ReserveRequest,
		plan.PrepareRequest, plan.Runtime, plan.NativeRequest, plan.AdapterGrant} {
		if !IsUUID(id) {
			return CallbackStationOperatorPlan{}, invalid
		}
	}
	if !uniqueStationPlanFields(plan.ReserveRequest, plan.PrepareRequest, plan.NativeRequest, plan.AdapterGrant) {
		return CallbackStationOperatorPlan{}, invalid
	}
	digests := []string{plan.LauncherLeaf, plan.AdapterLeaf, plan.ClaimLeaf, plan.WitnessLeaf, plan.SessionFingerprint, plan.TokenDigest}
	for _, digest := range digests {
		if !validCallbackPrivatePin(digest) {
			return CallbackStationOperatorPlan{}, invalid
		}
	}
	if !uniqueStationPlanFields(digests...) {
		return CallbackStationOperatorPlan{}, invalid
	}
	return plan, nil
}

func uniqueStationPlanFields(fields ...string) bool {
	seen := make(map[string]struct{}, len(fields))
	for _, field := range fields {
		if _, exists := seen[field]; exists {
			return false
		}
		seen[field] = struct{}{}
	}
	return true
}
