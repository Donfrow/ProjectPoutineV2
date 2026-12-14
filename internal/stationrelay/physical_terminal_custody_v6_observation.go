package stationrelay

import (
	"time"

	"projectpoutinev2/internal/voicewire"
)

// PhysicalTerminalCustodyV6Audit is published only after the exact P11
// projection commits. The original observer independently qualifies the bridge.
type PhysicalTerminalCustodyV6Audit struct {
	Grant        voicewire.CallbackPhysicalBridgeGrantResponse `json:"grant"`
	Bridge       voicewire.CallbackPhysicalPickupEvidence      `json:"bridge"`
	Pickup       PhysicalTerminalCustodyV6Pickup               `json:"pickup"`
	CaptureUntil time.Time                                     `json:"captureUntil"`
}

type PhysicalTerminalCustodyV6BridgeFact struct {
	SwitchCore string    `json:"switchCore"`
	Station    string    `json:"station"`
	Recipient  string    `json:"recipient"`
	GrantID    string    `json:"grantId"`
	Sequence   int64     `json:"sequence"`
	RawAt      time.Time `json:"rawAt"`
	CommitAt   time.Time `json:"commitAt"`
	ObservedAt time.Time `json:"observedAt"`
}

func (fact PhysicalTerminalCustodyV6BridgeFact) Matches(proof voicewire.CallbackPhysicalPickupEvidence) bool {
	return proof.Valid() && proof.Kind == "native_bridge" && fact.SwitchCore == proof.SwitchCore &&
		fact.Station == proof.Station && fact.Recipient == proof.Recipient && fact.GrantID == proof.GrantID &&
		fact.Sequence == proof.BridgeSequence && fact.RawAt.Equal(proof.FirstRawAt) &&
		fact.CommitAt.Equal(proof.CommitAt) && physicalTerminalV6Clock(fact.ObservedAt) &&
		!fact.ObservedAt.Before(fact.RawAt) && !fact.ObservedAt.Before(fact.CommitAt)
}
