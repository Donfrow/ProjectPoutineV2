// Package voicewire defines the private V2 switch receipt protocol.
package voicewire

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

const (
	Version           = 1
	Path              = "/internal/voice/v1/events"
	ClaimPath         = "/internal/voice/v1/claim"
	EndClaimPath      = "/internal/voice/v1/claim-end"
	TransferClaimPath = "/internal/voice/v1/claim-transfer"
	ServerName        = "voice-ingress.projectpoutine-v2.svc.cluster.local"
	SwitchName        = "voice-switch.projectpoutine-v2.internal"
	ParkLimit         = 20 * time.Second
	StationParkLimit  = 8 * time.Second
	TransferParkLimit = 8 * time.Second
	MediaLimit        = 45 * time.Second
)

type Event struct {
	ReturnIdentity string    `json:"returnIdentity,omitempty"`
	Survey         string    `json:"survey,omitempty"`
	Version        int       `json:"version"`
	Kind           string    `json:"kind"`
	Binding        string    `json:"binding"`
	Observation    string    `json:"observation"`
	Core           string    `json:"core,omitempty"`
	Leg            string    `json:"leg,omitempty"`
	At             time.Time `json:"at"`
	Reason         string    `json:"reason,omitempty"`
	Peer           string    `json:"peer,omitempty"`
	TokenDigest    string    `json:"tokenDigest,omitempty"`
	Transfer       string    `json:"transfer,omitempty"`
	Hold           string    `json:"hold,omitempty"`
	Workflow       string    `json:"workflow,omitempty"`
}

type Claim struct {
	Version     int    `json:"version"`
	Binding     string `json:"binding"`
	Observation string `json:"observation"`
	Core        string `json:"core"`
}

func (c Claim) Valid() bool {
	return c.Version == Version && IsUUID(c.Binding) && IsUUID(c.Observation) && IsUUID(c.Core)
}

type BridgeCommand struct {
	Attempt        string     `json:"attempt"`
	Observation    string     `json:"observation"`
	Core           string     `json:"core"`
	Caller         string     `json:"caller"`
	Station        string     `json:"station"`
	Deadline       time.Time  `json:"deadline"`
	Transfer       string     `json:"transfer,omitempty"`
	NativeDeadline *time.Time `json:"nativeDeadline,omitempty"`
}

type EndCommand struct {
	Survey        bool `json:"survey,omitempty"`
	BridgeCommand `json:"bridge"`
	Request       string `json:"request"`
}

type TransferCommand struct {
	BridgeCommand `json:"bridge"`
	Request       string `json:"request"`
}

func (c TransferCommand) Valid() bool {
	return c.BridgeCommand.Valid() && c.Transfer == "" && IsUUID(c.Request)
}

func (c EndCommand) Valid() bool {
	return c.BridgeCommand.Valid() && IsUUID(c.Request)
}

func (c BridgeCommand) Valid() bool {
	return IsUUID(c.Attempt) && IsUUID(c.Observation) && IsUUID(c.Core) &&
		IsUUID(c.Caller) && IsUUID(c.Station) && c.Caller != c.Station && !c.Deadline.IsZero() &&
		(c.Transfer == "" || (IsUUID(c.Transfer) && c.NativeDeadline != nil)) &&
		(c.NativeDeadline == nil || (!c.NativeDeadline.IsZero() && !c.NativeDeadline.Before(c.Deadline)))
}

type Receipt struct {
	ID      string `json:"id"`
	Outcome string `json:"outcome"`
}

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var code = regexp.MustCompile(`^[0-9a-f]{32}$`)
var digest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func StationDigest(stationCode string) (string, bool) {
	if !code.MatchString(stationCode) {
		return "", false
	}
	sum := sha256.Sum256([]byte(stationCode))
	return hex.EncodeToString(sum[:]), true
}

func IsUUID(id string) bool {
	return id != "00000000-0000-0000-0000-000000000000" && uuid.MatchString(id)
}

func (e Event) Valid() bool {
	if e.ReturnIdentity != "" && (e.Kind != "park" || !IsUUID(e.ReturnIdentity)) {
		return false
	}
	if e.Survey != "" && (e.Kind != "end" || (e.Survey != "1" && e.Survey != "2" && e.Survey != "timeout" && e.Survey != "abandoned" && e.Survey != "failed")) {
		return false
	}
	if e.Version != Version || !IsUUID(e.Binding) || !IsUUID(e.Observation) || e.At.IsZero() {
		return false
	}
	if e.Kind == "workflow_effect" || e.Kind == "workflow_armed" {
		reasonValid := e.Kind == "workflow_armed" && e.Reason == "" ||
			e.Kind == "workflow_effect" && (e.Reason == "played" || e.Reason == "elapsed" || e.Reason == "chosen" ||
				e.Reason == "alternative" || e.Reason == "invalid" || e.Reason == "no_input")
		return IsUUID(e.Workflow) && IsUUID(e.Core) && IsUUID(e.Leg) && e.Peer == "" &&
			e.TokenDigest == "" && e.Transfer == "" && e.Hold == "" && reasonValid
	}
	if e.Workflow != "" {
		return false
	}
	if e.Kind == "held" || e.Kind == "resumed" {
		return IsUUID(e.Hold) && IsUUID(e.Core) && IsUUID(e.Leg) && IsUUID(e.Peer) &&
			e.Leg != e.Peer && e.Reason == "" && e.TokenDigest == "" && e.Transfer == ""
	}
	if e.Hold != "" {
		return false
	}
	if e.Kind == "transfer_released" || e.Kind == "transfer_bridged" {
		return IsUUID(e.Transfer) && IsUUID(e.Core) && IsUUID(e.Leg) && IsUUID(e.Peer) &&
			e.Leg != e.Peer && e.Reason == "" && e.TokenDigest == ""
	}
	if e.Transfer != "" {
		return false
	}
	switch e.Kind {
	case "open", "retire":
		return e.Core == "" && e.Leg == "" && e.Reason == "" && e.Peer == "" && e.TokenDigest == ""
	case "park", "station_end":
		return IsUUID(e.Core) && IsUUID(e.Leg) && e.Reason == "" && e.Peer == "" && e.TokenDigest == ""
	case "end":
		return IsUUID(e.Core) && IsUUID(e.Leg) && e.Peer == "" && e.TokenDigest == "" &&
			(e.Reason == "caller_hangup" || e.Reason == "switch_timeout" || e.Reason == "unknown_hangup")
	case "station":
		return IsUUID(e.Core) && IsUUID(e.Leg) && e.Reason == "" && e.Peer == "" && digest.MatchString(e.TokenDigest)
	case "bridged":
		return IsUUID(e.Core) && IsUUID(e.Leg) && IsUUID(e.Peer) && e.Leg != e.Peer && e.Reason == "" && e.TokenDigest == ""
	default:
		return false
	}
}

func (e Event) ID() string {
	identity := strings.Join([]string{"v1", e.Kind, e.Binding, e.Observation, e.Core, e.Leg}, ":")
	if e.Kind == "transfer_released" || e.Kind == "transfer_bridged" {
		identity += ":" + e.Transfer + ":" + e.Peer
	}
	if e.Kind == "held" || e.Kind == "resumed" {
		identity += ":" + e.Hold + ":" + e.Peer
	}
	if e.Kind == "workflow_effect" || e.Kind == "workflow_armed" {
		identity += ":" + e.Workflow
	}
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])
}

func (e Event) Digest() (string, error) {
	e.At = e.At.UTC()
	payload, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func (e Event) CallID() string {
	sum := sha256.Sum256([]byte(SwitchName + ":" + e.Core + ":" + e.Leg))
	sum[6] = sum[6]&0x0f | 0x80 // RFC 9562 custom UUID
	sum[8] = sum[8]&0x3f | 0x80
	id := hex.EncodeToString(sum[:16])
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}
