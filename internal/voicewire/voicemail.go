package voicewire

import "time"

const (
	VoicemailUploadPath = "/internal/voice/v1/voicemail"
	MinVoicemailPCMU    = 8000
	MaxVoicemailPCMU    = 24000
)

type VoicemailUpload struct {
	Binding     string    `json:"binding"`
	Observation string    `json:"observation"`
	Core        string    `json:"core"`
	Caller      string    `json:"caller"`
	Operation   string    `json:"operation"`
	At          time.Time `json:"at"`
	PCMU        []byte    `json:"pcmu"`
}

func (v VoicemailUpload) Valid() bool {
	return IsUUID(v.Binding) && IsUUID(v.Observation) && IsUUID(v.Core) && IsUUID(v.Caller) && IsUUID(v.Operation) &&
		!v.At.IsZero() && len(v.PCMU) >= MinVoicemailPCMU && len(v.PCMU) <= MaxVoicemailPCMU
}
