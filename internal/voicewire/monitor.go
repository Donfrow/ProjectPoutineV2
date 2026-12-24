package voicewire

const MonitorPath = "/internal/voice/v1/monitor"

type MonitorCommand struct {
	BridgeCommand `json:"bridge"`
	Observer string `json:"observer"`
	Mode     string `json:"mode"`
	Start    bool   `json:"start"`
}

func (m MonitorCommand) Valid() bool {
	return m.BridgeCommand.Valid() && IsUUID(m.Observer) && m.Observer != m.Station && m.Observer != m.Caller &&
		(m.Mode == "listen" || m.Mode == "coach" || m.Mode == "barge")
}
