package recordingevidence

import "projectpoutinev2/internal/voicewire"

const (
	NativePath  = "/internal/voice/v1/recordings"
	NativeLimit = 46 * 8000
)

// NativeReport is submitted only over the switch-authenticated listener.
// The platform resolves the tenant and queue from the original bridge.
type NativeReport struct {
	Claim    voicewire.Claim `json:"claim"`
	Attempt  string          `json:"attempt"`
	Caller   string          `json:"caller"`
	Station  string          `json:"station"`
	State    string          `json:"state"`
	Revision int64           `json:"revision"`
	In       []byte          `json:"in,omitempty"`
	Out      []byte          `json:"out,omitempty"`
}

type NativeCommand struct {
	Mode     string `json:"mode"`
	Revision int64  `json:"revision"`
}

func (r NativeReport) Valid() bool {
	if !r.Claim.Valid() || !voicewire.IsUUID(r.Attempt) || !voicewire.IsUUID(r.Caller) || !voicewire.IsUUID(r.Station) || r.Caller == r.Station || r.Revision < 0 {
		return false
	}
	switch r.State {
	case "final":
		n, m := len(r.In), len(r.Out)
		return r.Revision > 0 && n >= 800 && m >= 800 && n <= NativeLimit && m <= NativeLimit && n-m <= 640 && m-n <= 640
	case "idle", "recording", "paused", "failed":
		return len(r.In) == 0 && len(r.Out) == 0 && (r.State == "idle") == (r.Revision == 0)
	}
	return false
}
