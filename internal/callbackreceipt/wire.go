//go:build callbackstationqa

// Package callbackreceipt defines the disposable protected receipt protocol.
package callbackreceipt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const MaxBodyBytes = 2048

type Scope struct {
	Tenant      string    `json:"tenant"`
	Binding     string    `json:"binding"`
	Observation string    `json:"observation"`
	Runtime     string    `json:"runtime"`
	AdapterBoot string    `json:"adapterBoot"`
	SwitchCore  string    `json:"switchCore"`
	Attempt     string    `json:"attempt"`
	Station     string    `json:"station"`
	Recipient   string    `json:"recipient"`
	TokenDigest string    `json:"tokenDigest"`
	Deadline    time.Time `json:"deadline"`
	// ParkAt is the signed station Answer commitment UTC paired with the
	// authenticated native Park sequence. The Park event's cached UTC is unused.
	ParkAt       time.Time `json:"parkAt"`
	ParkSequence uint64    `json:"parkSequence"`
}

type Receipt struct {
	Scope    Scope     `json:"scope"`
	Kind     string    `json:"kind"`
	Leg      string    `json:"leg"`
	Peer     string    `json:"peer,omitempty"`
	Sequence uint64    `json:"sequence"`
	At       time.Time `json:"at"`
	// TimerUTCMicros is the fresh signed native timer commitment for no-answer.
	// At still carries the original, potentially cached terminal event UTC.
	TimerUTCMicros int64 `json:"timerUtcMicros,omitempty"`
}

// Only an exact stored or replayed result can acknowledge a pending fact.
type Ack struct {
	Boot     string `json:"boot"`
	Sequence uint64 `json:"sequence"`
	Digest   string `json:"digest"`
	Outcome  string `json:"outcome"`
}

func callbackReceiptTime(at time.Time) time.Time {
	return at.UTC().Truncate(time.Microsecond)
}

func validCallbackReceiptTime(at time.Time) bool {
	return at.UnixMicro() > 0 && at.Year() <= 9999 && at == callbackReceiptTime(at)
}

func validCallbackReceiptDigest(value string) bool {
	if len(value) != sha256.Size*2 || strings.Trim(value, "0") == "" {
		return false
	}
	return strings.IndexFunc(value, func(c rune) bool {
		return (c < '0' || c > '9') && (c < 'a' || c > 'f')
	}) < 0
}

func (s Scope) Canonical() Scope {
	s.Deadline, s.ParkAt = callbackReceiptTime(s.Deadline), callbackReceiptTime(s.ParkAt)
	return s
}

func (s Scope) Valid() bool {
	return voicewire.IsUUID(s.Tenant) && voicewire.IsUUID(s.Binding) && voicewire.IsUUID(s.Observation) && voicewire.IsUUID(s.Runtime) &&
		voicewire.IsUUID(s.AdapterBoot) && voicewire.IsUUID(s.SwitchCore) && voicewire.IsUUID(s.Attempt) &&
		voicewire.IsUUID(s.Station) && voicewire.IsUUID(s.Recipient) && s.Station != s.Recipient &&
		s.Station != s.Attempt && s.Recipient != s.Attempt && validCallbackReceiptDigest(s.TokenDigest) &&
		s.ParkSequence > 0 && s.ParkSequence <= math.MaxInt64 && validCallbackReceiptTime(s.ParkAt) &&
		validCallbackReceiptTime(s.Deadline) && s.ParkAt.Before(s.Deadline)
}

func (r Receipt) Canonical() Receipt {
	r.Scope, r.At = r.Scope.Canonical(), callbackReceiptTime(r.At)
	return r
}

func (r Receipt) Digest() string {
	data, err := r.CanonicalBody()
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (r Receipt) Valid() bool {
	scope := r.Scope
	if !scope.Valid() || r.Sequence <= scope.ParkSequence || r.Sequence > math.MaxInt64 || !validCallbackReceiptTime(r.At) {
		return false
	}
	if r.Kind != "recipient_no_answer" && r.TimerUTCMicros != 0 {
		return false
	}
	switch r.Kind {
	case "bridge":
		return r.Leg == scope.Station && r.Peer == scope.Recipient && !r.At.Before(scope.ParkAt) && r.At.Before(scope.Deadline)
	case "station_terminal":
		return r.Leg == scope.Station && r.Peer == ""
	case "recipient_terminal":
		return r.Leg == scope.Recipient && r.Peer == ""
	case "recipient_no_answer":
		return r.Leg == scope.Recipient && r.Peer == "" && r.TimerUTCMicros > 0 &&
			r.TimerUTCMicros >= scope.ParkAt.UnixMicro() && r.TimerUTCMicros < scope.Deadline.UnixMicro()
	default:
		return false
	}
}

// CanonicalBody preserves the original hash input for legacy receipt kinds.
func (r Receipt) CanonicalBody() ([]byte, error) {
	return json.Marshal(r.Canonical())
}

func (a Ack) Valid() bool {
	return voicewire.IsUUID(a.Boot) && a.Sequence > 0 && a.Sequence <= math.MaxInt64 &&
		validCallbackReceiptDigest(a.Digest) && (a.Outcome == "stored" || a.Outcome == "replayed")
}

func (a Ack) Matches(r Receipt) bool {
	return a.Valid() && a.Boot == r.Scope.SwitchCore && a.Sequence == r.Sequence && a.Digest == r.Digest()
}
