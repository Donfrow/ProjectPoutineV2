package voicemailreturn

import (
	"projectpoutinev2/internal/voicewire"
	"time"
)

const Path = "/internal/voice/v1/voicemail-return"

// Exchange is restricted to switch mTLS. An empty attempt requests a new
// single-use permit. Status reports never return a second dial permit.
type Exchange struct {
	Binding      string `json:"binding"`
	Observation  string `json:"observation"`
	Attempt      string `json:"attempt,omitempty"`
	RecipientLeg string `json:"recipientLeg,omitempty"`
	Station      string `json:"station,omitempty"`
	Result       string `json:"result,omitempty"`
}
type Permit struct {
	Attempt      string    `json:"attempt"`
	Recipient    string    `json:"recipient"`
	RecipientLeg string    `json:"recipientLeg"`
	Station      string    `json:"station,omitempty"`
	State        string    `json:"state"`
	Deadline     time.Time `json:"deadline"`
}

func (e Exchange) Valid() bool {
	if !voicewire.IsUUID(e.Binding) || !voicewire.IsUUID(e.Observation) {
		return false
	}
	if e.Attempt == "" {
		return e.RecipientLeg == "" && e.Station == "" && e.Result == ""
	}
	if !voicewire.IsUUID(e.Attempt) || !voicewire.IsUUID(e.RecipientLeg) || e.Attempt == e.RecipientLeg {
		return false
	}
	switch e.Result {
	case "waiting", "poll", "no_answer":
		return e.Station == ""
	case "connected":
		return voicewire.IsUUID(e.Station) && e.Station != e.RecipientLeg
	case "unknown", "drained":
		return e.Station == "" || voicewire.IsUUID(e.Station) && e.Station != e.RecipientLeg
	}
	return false
}
func (p Permit) ValidDial(now time.Time) bool {
	return p.State == "dialing" && p.Station == "" && voicewire.IsUUID(p.Attempt) && voicewire.IsUUID(p.Recipient) &&
		voicewire.IsUUID(p.RecipientLeg) && p.Attempt != p.RecipientLeg && p.Deadline.After(now) && !p.Deadline.After(now.Add(5*time.Second))
}
