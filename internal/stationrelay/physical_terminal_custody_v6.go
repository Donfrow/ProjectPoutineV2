package stationrelay

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	PhysicalTerminalCustodyV6Station   = "station_terminal"
	PhysicalTerminalCustodyV6Recipient = "recipient_terminal"
)

// PhysicalTerminalCustodyV6Pickup is an independently audited durable physical
// pickup row. It carries no permission to bridge or End.
type PhysicalTerminalCustodyV6Pickup struct {
	Anchor        voicewire.CallbackPhysicalPickupAnchor `json:"anchor"`
	InteractionID string                                 `json:"interactionId"`
	Revision      int64                                  `json:"revision"`
	EventID       string                                 `json:"eventId"`
	ProjectedAt   time.Time                              `json:"projectedAt"`
}

type PhysicalTerminalCustodyV6Anchor struct {
	V5                voicewire.CallbackPhysicalParkProofEnvelope `json:"v5"`
	BridgeGrantDigest string                                      `json:"bridgeGrantDigest"`
	Bridge            voicewire.CallbackPhysicalPickupEvidence    `json:"bridge"`
	Pickup            PhysicalTerminalCustodyV6Pickup             `json:"pickup"`
	CaptureUntil      time.Time                                   `json:"captureUntil"`
	verifiedDigest    string
}

// NewPhysicalTerminalCustodyV6Anchor consumes the exact original first bridge
// grant as lineage. The grant's executable fields are not retained.
func NewPhysicalTerminalCustodyV6Anchor(
	v5 voicewire.CallbackPhysicalParkProofEnvelope, grant voicewire.CallbackPhysicalBridgeGrantResponse,
	bridge voicewire.CallbackPhysicalPickupEvidence, pickup PhysicalTerminalCustodyV6Pickup,
	captureUntil time.Time, trustedPin string,
) (PhysicalTerminalCustodyV6Anchor, error) {
	var empty PhysicalTerminalCustodyV6Anchor
	request, valid := voicewire.NewCallbackPhysicalBridgeGrantRequest(grant.Request, v5)
	scope := v5.Proof.AdmissionScope
	if !valid || !grant.Matches(request) || !grant.OriginalDeadline.Equal(scope.OriginalDeadline) ||
		grant.SwitchCore != scope.SwitchCore || grant.AdapterBoot != scope.AdapterBoot || grant.Station != scope.Station ||
		grant.Recipient != scope.Recipient || bridge.GrantID != grant.GrantID ||
		grant.ExecuteUntil.After(v5.Proof.ObservedAt.Add(time.Second)) || !bridge.CommitAt.Before(*grant.ExecuteUntil) {
		return empty, errors.New("terminal custody does not have the original physical bridge grant")
	}
	digest, err := physicalTerminalV6Digest(grant)
	if err != nil {
		return empty, err
	}
	anchor := PhysicalTerminalCustodyV6Anchor{V5: v5, BridgeGrantDigest: digest, Bridge: bridge, Pickup: pickup,
		CaptureUntil: captureUntil}
	if !anchor.Valid(trustedPin) {
		return empty, errors.New("terminal custody could not verify the exact physical pickup lineage")
	}
	anchor.verifiedDigest, err = physicalTerminalV6Digest(anchor)
	if err != nil {
		return empty, err
	}
	return anchor, nil
}

func (anchor PhysicalTerminalCustodyV6Anchor) Valid(trustedPin string) bool {
	if !physicalTerminalV6ValidDigest(anchor.BridgeGrantDigest) || !anchor.V5.VerifyPublicKey(trustedPin) ||
		!anchor.Bridge.Valid() || anchor.Bridge.Kind != "native_bridge" ||
		anchor.Pickup.Anchor != anchor.Bridge.Anchor() || !voicewire.IsUUID(anchor.Pickup.InteractionID) ||
		!voicewire.IsUUID(anchor.Pickup.EventID) || anchor.Pickup.Revision < 3 ||
		!physicalTerminalV6Clock(anchor.Pickup.ProjectedAt) || !physicalTerminalV6Clock(anchor.CaptureUntil) {
		return false
	}
	v5, native := anchor.V5.Proof, anchor.Bridge
	scope := v5.AdmissionScope
	return native.Tenant == v5.StationPark.Tenant && native.Attempt == scope.Attempt && native.Runtime == scope.Runtime &&
		native.SwitchCore == scope.SwitchCore && native.AdapterBoot == scope.AdapterBoot && native.Station == scope.Station &&
		native.Recipient == scope.Recipient && native.Nonce == scope.Nonce && native.ProofDigest == anchor.V5.ProofDigest &&
		native.BridgeSequence > v5.RecipientPark.Sequence && !native.CommitAt.Before(v5.ObservedAt) &&
		!anchor.Pickup.ProjectedAt.Before(native.ObservedAt) && anchor.Pickup.ProjectedAt.Before(native.CommitAt.Add(2*time.Second)) &&
		anchor.Pickup.ProjectedAt.Before(scope.OriginalDeadline) &&
		anchor.CaptureUntil.After(scope.OriginalDeadline) && anchor.CaptureUntil.Sub(scope.OriginalDeadline) <= 30*time.Second &&
		anchor.CaptureUntil.Sub(anchor.Pickup.ProjectedAt) <= time.Minute
}

type PhysicalTerminalCustodyV6Receipt struct {
	AnchorDigest string                                  `json:"anchorDigest"`
	SwitchCore   string                                  `json:"switchCore"`
	Kind         string                                  `json:"kind"`
	Terminal     voicewire.CallbackPhysicalParkProofFact `json:"terminal"`
	ObservedAt   time.Time                               `json:"observedAt"`
}

type PhysicalTerminalCustodyV6Record struct {
	Receipt PhysicalTerminalCustodyV6Receipt `json:"receipt"`
	Digest  string                           `json:"digest"`
}

type PhysicalTerminalCustodyV6State struct {
	Version      int                              `json:"version"`
	Anchor       PhysicalTerminalCustodyV6Anchor  `json:"anchor"`
	AnchorDigest string                           `json:"anchorDigest"`
	Station      *PhysicalTerminalCustodyV6Record `json:"station,omitempty"`
	Recipient    *PhysicalTerminalCustodyV6Record `json:"recipient,omitempty"`
	Disputed     bool                             `json:"disputed,omitempty"`
}

func (state PhysicalTerminalCustodyV6State) Valid(trustedPin string) bool {
	digest, err := physicalTerminalV6Digest(state.Anchor)
	return state.Version == 6 && err == nil && state.AnchorDigest == digest && state.Anchor.Valid(trustedPin) &&
		state.validRecord(state.Station, PhysicalTerminalCustodyV6Station) &&
		state.validRecord(state.Recipient, PhysicalTerminalCustodyV6Recipient) &&
		(!state.Disputed || state.Station != nil || state.Recipient != nil) &&
		(state.Station == nil || state.Recipient == nil ||
			state.Station.Receipt.Terminal.Sequence != state.Recipient.Receipt.Terminal.Sequence)
}

func (state PhysicalTerminalCustodyV6State) Complete(trustedPin string) bool {
	return !state.Disputed && state.Station != nil && state.Recipient != nil && state.Valid(trustedPin)
}

func (state PhysicalTerminalCustodyV6State) validRecord(record *PhysicalTerminalCustodyV6Record, kind string) bool {
	if record == nil {
		return true
	}
	digest, err := physicalTerminalV6Digest(record.Receipt)
	return err == nil && digest == record.Digest && record.Receipt.Kind == kind && state.accepts(record.Receipt)
}

func (state PhysicalTerminalCustodyV6State) accepts(receipt PhysicalTerminalCustodyV6Receipt) bool {
	native := state.Anchor.Bridge
	if receipt.AnchorDigest != state.AnchorDigest || receipt.SwitchCore != native.SwitchCore ||
		receipt.Terminal.Sequence <= native.BridgeSequence || !physicalTerminalV6Clock(receipt.Terminal.RawAt) ||
		!physicalTerminalV6Clock(receipt.ObservedAt) || receipt.ObservedAt.Before(receipt.Terminal.RawAt) ||
		receipt.ObservedAt.Before(state.Anchor.Pickup.ProjectedAt) || !receipt.ObservedAt.Before(state.Anchor.CaptureUntil) {
		return false
	}
	switch receipt.Kind {
	case PhysicalTerminalCustodyV6Station:
		return receipt.Terminal.Leg == native.Station
	case PhysicalTerminalCustodyV6Recipient:
		return receipt.Terminal.Leg == native.Recipient
	default:
		return false
	}
}

func physicalTerminalV6Clock(at time.Time) bool {
	return at.UnixMicro() > 0 && at.Year() <= 9999 && at == at.UTC().Truncate(time.Microsecond)
}

func physicalTerminalV6Digest(value any) (string, error) {
	body, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

func physicalTerminalV6ValidDigest(value string) bool {
	body, err := hex.DecodeString(value)
	return err == nil && len(body) == sha256.Size && hex.EncodeToString(body) == value &&
		value != "0000000000000000000000000000000000000000000000000000000000000000"
}
