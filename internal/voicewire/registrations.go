package voicewire

import (
	"regexp"
	"time"
)

const RegistrationsPath = "/internal/voice/v1/registrations"
const MaxRegistrations = 512

// OPC-6. Rows contain only switch-reported endpoints and expiration. This
// wire type deliberately cannot carry a contact, call ID, IP or credential.
type Registration struct {
	Number  string `json:"number"`
	Realm   string `json:"realm"`
	Expires int64  `json:"expires"`
}

// Registrations is a complete snapshot, never a page or incremental update.
// An explicitly empty list is evidence of absence. An omitted list is not.
type Registrations struct {
	Binding     string         `json:"binding"`
	Observation string         `json:"observation"`
	At          time.Time      `json:"at"`
	Rows        []Registration `json:"rows"`
}

var registrationRealm = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)
var registrationNumber = regexp.MustCompile(`^[0-9]{1,12}$`)
var numericAddress = regexp.MustCompile(`^([0-9]+[.]){3}[0-9]+$`)

func (s Registrations) Valid() bool {
	if !IsUUID(s.Binding) || !IsUUID(s.Observation) || s.At.IsZero() || s.Rows == nil || len(s.Rows) > MaxRegistrations {
		return false
	}
	seen := make(map[string]bool, len(s.Rows))
	for _, r := range s.Rows {
		key := r.Number + "@" + r.Realm
		if !registrationNumber.MatchString(r.Number) || len(r.Realm) > 253 || !registrationRealm.MatchString(r.Realm) || numericAddress.MatchString(r.Realm) ||
			r.Expires <= s.At.Unix() || r.Expires > 253402300799 || seen[key] {
			return false
		}
		seen[key] = true
	}
	return true
}
