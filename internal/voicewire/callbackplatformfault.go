package voicewire

import "time"

const (
	CallbackPlatformFaultReportName = "callback-platform-fault-report.projectpoutine-v2.internal"
	CallbackPlatformFaultApplyName  = "callback-platform-fault-apply.projectpoutine-v2.internal"
	CallbackPlatformFaultReportPath = "/internal/voice/v1/callback-platform-fault/report"
	CallbackPlatformFaultApplyPath  = "/internal/voice/v1/callback-platform-fault/apply"
)

type CallbackPlatformFaultReport struct {
	Tenant      string    `json:"tenant"`
	Attempt     string    `json:"attempt"`
	Interaction string    `json:"interaction"`
	Revision    int64     `json:"revision"`
	Request     string    `json:"request"`
	Stage       string    `json:"stage"`
	ObservedAt  time.Time `json:"observedAt"`
}

func (input CallbackPlatformFaultReport) Valid() bool {
	switch input.Stage {
	case "trunk_lookup_failed", "telephony_link_unavailable_before_forward", "origination_rejected_before_forward":
	default:
		return false
	}
	return IsUUID(input.Tenant) && IsUUID(input.Attempt) && IsUUID(input.Interaction) && IsUUID(input.Request) &&
		input.Revision > 0 && input.Revision < 1<<63-1 && validPrivateCallbackStationClock(input.ObservedAt)
}

type CallbackPlatformFaultReceipt struct {
	Outcome    string     `json:"outcome"`
	Digest     string     `json:"digest"`
	RecordedAt *time.Time `json:"recordedAt"`
}

type CallbackPlatformFaultApply struct {
	Tenant  string `json:"tenant"`
	Attempt string `json:"attempt"`
	Digest  string `json:"digest"`
}

func (input CallbackPlatformFaultApply) DigestBytes() ([32]byte, bool) {
	digest, valid := callbackCustodyDigest(input.Digest)
	return digest, valid && IsUUID(input.Tenant) && IsUUID(input.Attempt)
}

type CallbackPlatformFaultOutcome struct {
	Outcome    string     `json:"outcome"`
	FaultCount int64      `json:"platformFaultCount"`
	State      string     `json:"state"`
	Revision   int64      `json:"revision"`
	DueAt      *time.Time `json:"dueAt,omitempty"`
	OccurredAt *time.Time `json:"occurredAt"`
}

func (response CallbackPlatformFaultOutcome) Valid() bool {
	if (response.Outcome != "stored" && response.Outcome != "replayed") || response.FaultCount <= 0 || response.Revision <= 0 ||
		response.OccurredAt == nil || !validPrivateCallbackStationClock(*response.OccurredAt) {
		return false
	}
	switch response.State {
	case "callback_deferred":
		return response.DueAt != nil && validPrivateCallbackStationClock(*response.DueAt) && response.DueAt.After(*response.OccurredAt)
	case "callback_platform_exhausted":
		return response.DueAt == nil
	default:
		return false
	}
}
