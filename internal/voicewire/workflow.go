package voicewire

import "time"

const WorkflowClaimPath = "/internal/voice/v1/claim-workflow"

const WorkflowCallbackRelease = "callback_release"

type WorkflowCommand struct {
	Operation      string    `json:"operation"`
	Observation    string    `json:"observation"`
	Core           string    `json:"core"`
	Caller         string    `json:"caller"`
	Kind           string    `json:"kind"`
	Deadline       time.Time `json:"deadline"`
	TwoChoices     bool      `json:"twoChoices,omitempty"`
	PriorOperation string    `json:"priorOperation,omitempty"`
}

func (c WorkflowCommand) Valid() bool {
	if !IsUUID(c.Operation) || !IsUUID(c.Observation) || !IsUUID(c.Core) || !IsUUID(c.Caller) || c.Deadline.IsZero() {
		return false
	}
	if c.Kind == WorkflowCallbackRelease {
		return !c.TwoChoices && IsUUID(c.PriorOperation) && c.PriorOperation != c.Operation
	}
	return c.PriorOperation == "" &&
		(c.Kind == "audio" || c.Kind == "musicOnHold" || c.Kind == "menu" || c.Kind == "voicemail") &&
		(!c.TwoChoices || c.Kind == "menu")
}
