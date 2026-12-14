package workflow

import (
	"bytes"
	"encoding/json"
	"slices"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const (
	VoiceEffectPending     = "voice_effect_pending"
	VoiceAudio             = "audio"
	VoiceMusicOnHold       = "musicOnHold"
	VoiceMenu              = "menu"
	VoiceVoicemail         = "voicemail"
	VoicemailPlanned       = "voicemail_planned"
	MaxVoiceEffectsPerPath = 16
)

type VoiceOutcome string

const (
	VoicePlayed      VoiceOutcome = "played"
	VoiceElapsed     VoiceOutcome = "elapsed"
	VoiceChosen      VoiceOutcome = "chosen"
	VoiceAlternative VoiceOutcome = "alternative"
	VoiceInvalid     VoiceOutcome = "invalid"
	VoiceNoInput     VoiceOutcome = "no_input"
	VoiceRecorded    VoiceOutcome = "recorded"
)

type VoiceEffect struct {
	NodeID          string
	Kind            string
	Digit           string
	TwoChoices      bool
	QueueID         string
	CallbackQueueID string
	Delay           time.Duration
	Capture         time.Duration
	Timeout         time.Duration
}

func isVoiceEffect(kind string) bool {
	return kind == VoiceAudio || kind == VoiceMusicOnHold || kind == VoiceMenu || kind == VoiceVoicemail
}

func parseVoiceEffect(node Node) (VoiceEffect, string) {
	effect := VoiceEffect{NodeID: node.ID, Kind: node.Kind}
	switch node.Kind {
	case VoiceAudio:
		config := bytes.TrimSpace(node.Config)
		if len(config) == 0 || config[0] != '{' || !wirejson.Decode(config, &struct{}{}) {
			return VoiceEffect{}, "Use {} for the fixed local Audio prompt."
		}
		effect.Timeout = 3 * time.Second
	case VoiceMusicOnHold:
		var config struct {
			Seconds int `json:"seconds"`
		}
		if !wirejson.Decode(node.Config, &config) || config.Seconds != 2 {
			return VoiceEffect{}, "Set seconds to 2 for local Music on Hold."
		}
		effect.Delay = 2 * time.Second
		effect.Timeout = 4 * time.Second
	case VoiceMenu:
		var config map[string]json.RawMessage
		var digit string
		var digits []string
		if !wirejson.Decode(node.Config, &config) || len(config) != 1 {
			return VoiceEffect{}, "Use digit 1 or the ordered digits 1 and 2 for the local Menu."
		}
		switch {
		case json.Unmarshal(config["digit"], &digit) == nil && digit == "1":
		case json.Unmarshal(config["digits"], &digits) == nil && slices.Equal(digits, []string{"1", "2"}):
			effect.TwoChoices = true
		default:
			return VoiceEffect{}, "Use digit 1 or the ordered digits 1 and 2 for the local Menu."
		}
		effect.Digit = "1"
		effect.Timeout = 5 * time.Second
	case VoiceVoicemail:
		queue, problem := parseFixedQueue(node)
		if problem != "" {
			return VoiceEffect{}, problem
		}
		effect.QueueID = queue
		effect.Capture = 3 * time.Second
		effect.Timeout = 6 * time.Second
	}
	return effect, ""
}

func voiceEffectIssue(node Node, hasNonCuePredecessor bool) *Issue {
	effect, problem := parseVoiceEffect(node)
	if problem != "" {
		return &Issue{Code: "unsupported_voice_config", Field: "config", NodeID: node.ID, Message: problem}
	}
	if effect.Kind == VoiceAudio && node.Exits["error"] != "" {
		return &Issue{Code: "unsupported_voice_exits", Field: "exits", NodeID: node.ID,
			Message: "Connect only Next for the fixed local Audio prompt. Missing playback proof ends the voice workflow."}
	}
	if effect.Kind == VoiceMusicOnHold && node.Exits["error"] != "" {
		return &Issue{Code: "unsupported_voice_exits", Field: "exits", NodeID: node.ID,
			Message: "Connect only Next for local Music on Hold. Missing playback proof ends the voice workflow."}
	}
	if effect.Kind == VoiceMenu {
		exitCount, required := 3, "Connect exactly digit:1, noInput and error for the local Menu."
		if effect.TwoChoices {
			exitCount, required = 4, "Connect exactly digit:1, digit:2, noInput and error for the local Menu."
		}
		if len(node.Exits) != exitCount || node.Exits["digit:1"] == "" ||
			(effect.TwoChoices && node.Exits["digit:2"] == "") || node.Exits["noInput"] == "" || node.Exits["error"] == "" {
			return &Issue{Code: "unsupported_voice_exits", Field: "exits", NodeID: node.ID, Message: required}
		}
	}
	if effect.Kind == VoiceVoicemail {
		if len(node.Exits) > 0 {
			return &Issue{Code: "unsupported_voice_exits", Field: "exits", NodeID: node.ID,
				Message: "Local Voicemail is terminal and has no outgoing exits."}
		}
		if hasNonCuePredecessor {
			return &Issue{Code: "voicemail_audio_required", Field: "exits", NodeID: node.ID,
				Message: "Connect each path into Voicemail directly from a fixed Audio cue."}
		}
	}
	return nil
}

func (effect VoiceEffect) exit(outcome VoiceOutcome) string {
	switch effect.Kind {
	case VoiceAudio:
		if outcome == VoicePlayed {
			return "next"
		}
	case VoiceMusicOnHold:
		if outcome == VoiceElapsed {
			return "next"
		}
	case VoiceMenu:
		switch outcome {
		case VoiceChosen:
			return "digit:" + effect.Digit
		case VoiceAlternative:
			if effect.TwoChoices {
				return "digit:2"
			}
		case VoiceNoInput:
			return "noInput"
		case VoiceInvalid:
			return "error"
		}
	}
	return ""
}
