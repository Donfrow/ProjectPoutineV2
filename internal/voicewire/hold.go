package voicewire

const HoldClaimPath = "/internal/voice/v1/claim-hold"

type HoldCommand struct {
	BridgeCommand `json:"bridge"`
	Request       string `json:"request"`
	Held          bool   `json:"held"`
}

func (c HoldCommand) Valid() bool {
	return c.BridgeCommand.Valid() && IsUUID(c.Request)
}
