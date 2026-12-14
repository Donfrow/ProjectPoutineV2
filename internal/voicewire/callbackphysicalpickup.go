package voicewire

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/netip"
	"time"
)

const (
	CallbackPhysicalPickupNativeName    = "callback-physical-pickup-native.projectpoutine-v2.internal"
	CallbackPhysicalPickupStationName   = "callback-physical-pickup-station-media.projectpoutine-v2.internal"
	CallbackPhysicalPickupRecipientName = "callback-physical-pickup-recipient-media.projectpoutine-v2.internal"
	CallbackPhysicalPickupProjectName   = "callback-physical-pickup-project.projectpoutine-v2.internal"
	CallbackPhysicalPickupEvidencePath  = "/internal/voice/v1/callback-recipient/physical-pickup/evidence"
	CallbackPhysicalPickupProjectPath   = "/internal/voice/v1/callback-recipient/physical-pickup/project"
)

var errPhysicalPickupUnacknowledged = errors.New("physical callback pickup did not receive an exact acknowledgment")

type CallbackPhysicalPickupAnchor struct {
	Tenant         string    `json:"tenant"`
	Attempt        string    `json:"attempt"`
	Runtime        string    `json:"runtime"`
	SwitchCore     string    `json:"switchCore"`
	AdapterBoot    string    `json:"adapterBoot"`
	Station        string    `json:"station"`
	Recipient      string    `json:"recipient"`
	GrantID        string    `json:"grantId"`
	Nonce          string    `json:"nonce"`
	ProofDigest    string    `json:"proofDigest"`
	BridgeSequence int64     `json:"bridgeSequence"`
	CommitAt       time.Time `json:"commitAt"`
}

func (anchor CallbackPhysicalPickupAnchor) Valid() bool {
	for _, id := range []string{anchor.Tenant, anchor.Attempt, anchor.Runtime, anchor.SwitchCore, anchor.AdapterBoot,
		anchor.Station, anchor.Recipient, anchor.GrantID, anchor.Nonce} {
		if !IsUUID(id) {
			return false
		}
	}
	_, valid := callbackCustodyDigest(anchor.ProofDigest)
	return valid && anchor.Station != anchor.Recipient && anchor.Station != anchor.Attempt && anchor.Recipient != anchor.Attempt &&
		anchor.BridgeSequence > 0 && validPrivateCallbackStationClock(anchor.CommitAt)
}

type CallbackPhysicalPickupEvidence struct {
	Tenant         string    `json:"tenant"`
	Attempt        string    `json:"attempt"`
	Runtime        string    `json:"runtime"`
	SwitchCore     string    `json:"switchCore"`
	AdapterBoot    string    `json:"adapterBoot"`
	Station        string    `json:"station"`
	Recipient      string    `json:"recipient"`
	GrantID        string    `json:"grantId"`
	Nonce          string    `json:"nonce"`
	ProofDigest    string    `json:"proofDigest"`
	Kind           string    `json:"kind"`
	SourceID       string    `json:"sourceId"`
	BridgeSequence int64     `json:"bridgeSequence"`
	CommitAt       time.Time `json:"commitAt"`
	FirstSequence  int64     `json:"firstSequence"`
	LastSequence   int64     `json:"lastSequence"`
	Packets        int64     `json:"packets"`
	FirstRawAt     time.Time `json:"firstRawAt"`
	LastRawAt      time.Time `json:"lastRawAt"`
	ObservedAt     time.Time `json:"observedAt"`
}

func (proof CallbackPhysicalPickupEvidence) Anchor() CallbackPhysicalPickupAnchor {
	return CallbackPhysicalPickupAnchor{Tenant: proof.Tenant, Attempt: proof.Attempt, Runtime: proof.Runtime, SwitchCore: proof.SwitchCore,
		AdapterBoot: proof.AdapterBoot, Station: proof.Station, Recipient: proof.Recipient, GrantID: proof.GrantID, Nonce: proof.Nonce,
		ProofDigest: proof.ProofDigest, BridgeSequence: proof.BridgeSequence, CommitAt: proof.CommitAt}
}

func (proof CallbackPhysicalPickupEvidence) Purpose() string {
	switch proof.Kind {
	case "native_bridge":
		return CallbackPhysicalPickupNativeName
	case "station_media":
		return CallbackPhysicalPickupStationName
	case "recipient_media":
		return CallbackPhysicalPickupRecipientName
	default:
		return ""
	}
}

func (proof CallbackPhysicalPickupEvidence) Valid() bool {
	if !proof.Anchor().Valid() || !IsUUID(proof.SourceID) || proof.Purpose() == "" ||
		!validPrivateCallbackStationClock(proof.FirstRawAt) || !validPrivateCallbackStationClock(proof.LastRawAt) ||
		!validPrivateCallbackStationClock(proof.ObservedAt) || proof.ObservedAt.Before(proof.CommitAt) ||
		proof.LastRawAt.Before(proof.FirstRawAt) || proof.ObservedAt.Before(proof.LastRawAt) ||
		!proof.ObservedAt.Before(proof.CommitAt.Add(2*time.Second)) {
		return false
	}
	if proof.Kind == "native_bridge" {
		return proof.FirstSequence == proof.BridgeSequence && proof.LastSequence == proof.BridgeSequence && proof.Packets == 0 &&
			proof.FirstRawAt.Equal(proof.LastRawAt)
	}
	return !proof.FirstRawAt.Before(proof.CommitAt) && proof.FirstSequence >= 0 && proof.LastSequence > proof.FirstSequence &&
		proof.Packets >= 12 && proof.Packets <= 128 &&
		proof.LastSequence-proof.FirstSequence >= proof.Packets-1 && proof.LastRawAt.After(proof.FirstRawAt)
}

type CallbackPhysicalPickupEvidenceAck struct {
	Outcome    string     `json:"outcome"`
	Digest     string     `json:"digest"`
	RecordedAt *time.Time `json:"recordedAt"`
}

// CallbackPhysicalPickupNativeProofBundle carries the first committed native
// observation to the private controller that publishes the media anchor.
type CallbackPhysicalPickupNativeProofBundle struct {
	Proof CallbackPhysicalPickupEvidence    `json:"proof"`
	Ack   CallbackPhysicalPickupEvidenceAck `json:"ack"`
}

func (bundle CallbackPhysicalPickupNativeProofBundle) Valid() bool {
	proof, ack := bundle.Proof, bundle.Ack
	if proof.Kind != "native_bridge" || !proof.Valid() || ack.Outcome != "stored" || ack.RecordedAt == nil ||
		!validPrivateCallbackStationClock(*ack.RecordedAt) || ack.RecordedAt.Before(proof.ObservedAt) ||
		!ack.RecordedAt.Before(proof.CommitAt.Add(2*time.Second)) {
		return false
	}
	body, err := json.Marshal(proof)
	digest := sha256.Sum256(body)
	return err == nil && ack.Digest == hex.EncodeToString(digest[:])
}

func SubmitCallbackPhysicalPickupEvidence(ctx context.Context, client *http.Client, proof CallbackPhysicalPickupEvidence) (CallbackPhysicalPickupEvidenceAck, error) {
	var response CallbackPhysicalPickupEvidenceAck
	if !proof.Valid() {
		return response, errPhysicalPickupUnacknowledged
	}
	body, err := postCallbackEligibility(ctx, client, proof.Purpose(), CallbackPhysicalPickupEvidencePath, proof, &response)
	digest := sha256.Sum256(body)
	if err != nil || (response.Outcome != "stored" && response.Outcome != "replayed") || response.Digest != hex.EncodeToString(digest[:]) ||
		response.RecordedAt == nil || !validPrivateCallbackStationClock(*response.RecordedAt) || response.RecordedAt.Before(proof.ObservedAt) {
		return CallbackPhysicalPickupEvidenceAck{}, errPhysicalPickupUnacknowledged
	}
	return response, nil
}

type CallbackPhysicalPickupRequest struct {
	Tenant  string `json:"tenant"`
	Attempt string `json:"attempt"`
	Runtime string `json:"runtime"`
	GrantID string `json:"grantId"`
}

func (input CallbackPhysicalPickupRequest) Valid() bool {
	return IsUUID(input.Tenant) && IsUUID(input.Attempt) && IsUUID(input.Runtime) && IsUUID(input.GrantID)
}

type CallbackPhysicalPickupResult struct {
	Outcome string `json:"outcome"`
}

// CallbackPhysicalPickupProjectPlan pins one attempt to its native bridge
// anchor. The receiver independently verifies all three committed observations.
type CallbackPhysicalPickupProjectPlan struct {
	Anchor           CallbackPhysicalPickupAnchor `json:"anchor"`
	OriginalDeadline time.Time                    `json:"originalDeadline"`
	Endpoint         string                       `json:"endpoint"`
	ServerSHA256     string                       `json:"serverSha256"`
	ClientSHA256     string                       `json:"clientSha256"`
}

func (plan CallbackPhysicalPickupProjectPlan) cutoff() time.Time {
	mediaCutoff := plan.Anchor.CommitAt.Add(2 * time.Second)
	if plan.OriginalDeadline.Before(mediaCutoff) {
		return plan.OriginalDeadline
	}
	return mediaCutoff
}

func (plan CallbackPhysicalPickupProjectPlan) Valid(now time.Time) bool {
	endpoint, err := netip.ParseAddrPort(plan.Endpoint)
	return err == nil && endpoint.Addr().Is4() && endpoint.Addr().IsPrivate() && endpoint.Port() == 9443 &&
		endpoint.String() == plan.Endpoint && plan.Anchor.Valid() && validCallbackPrivatePin(plan.ServerSHA256) &&
		validCallbackPrivatePin(plan.ClientSHA256) && plan.ServerSHA256 != plan.ClientSHA256 &&
		validPrivateCallbackStationClock(plan.OriginalDeadline) && !plan.Anchor.CommitAt.After(now) && plan.cutoff().After(now)
}

// CallbackPhysicalPickupProjectClient exposes only projection of its pinned plan.
type CallbackPhysicalPickupProjectClient struct {
	client *http.Client
	plan   CallbackPhysicalPickupProjectPlan
}

func NewCallbackPhysicalPickupProjectClient(identity tls.Certificate, roots *x509.CertPool,
	plan CallbackPhysicalPickupProjectPlan) (*CallbackPhysicalPickupProjectClient, error) {
	return newCallbackPhysicalPickupProjectClient(identity, roots, plan, plan.Endpoint)
}

func newCallbackPhysicalPickupProjectClient(identity tls.Certificate, roots *x509.CertPool,
	plan CallbackPhysicalPickupProjectPlan, address string) (*CallbackPhysicalPickupProjectClient, error) {
	if !plan.Valid(time.Now()) {
		return nil, errPhysicalPickupUnacknowledged
	}
	transport, err := newPinnedCallbackPrivateTransport(identity, roots, address, CallbackPhysicalPickupProjectName,
		plan.ClientSHA256, plan.ServerSHA256, []string{CallbackPhysicalPickupProjectPath})
	if err != nil {
		return nil, err
	}
	return &CallbackPhysicalPickupProjectClient{client: newCallbackStationHTTPClient(transport), plan: plan}, nil
}

// Project issues one exact projection request without
// retrying an ambiguous outcome or allowing another callback private transport.
func (projector *CallbackPhysicalPickupProjectClient) Project(ctx context.Context) (string, error) {
	now := time.Now()
	if projector == nil || projector.client == nil || ctx.Err() != nil || !projector.plan.Valid(now) {
		return "", errPhysicalPickupUnacknowledged
	}
	cutoff := projector.plan.cutoff()
	ctx, cancel := context.WithDeadline(ctx, now.Add(cutoff.Sub(now)))
	defer cancel()
	anchor := projector.plan.Anchor
	request := CallbackPhysicalPickupRequest{Tenant: anchor.Tenant, Attempt: anchor.Attempt, Runtime: anchor.Runtime, GrantID: anchor.GrantID}
	var response CallbackPhysicalPickupResult
	if _, err := postCallbackEligibility(ctx, projector.client, CallbackPhysicalPickupProjectName, CallbackPhysicalPickupProjectPath, request, &response); err != nil ||
		(response.Outcome != "stored" && response.Outcome != "replayed") || ctx.Err() != nil || !time.Now().Before(cutoff) {
		return "", errPhysicalPickupUnacknowledged
	}
	return response.Outcome, nil
}
