package workflow

import (
	"encoding/json"
)

const (
	VoiceCallback   = "callback"
	CallbackPlanned = "callback_planned"
)

// callbackConfirmation identifies the single native input that can reach a
// Callback. It is also used to mark the pending Menu before its outcome exists.
func callbackConfirmation(nodes []Node, callbackID string) (string, bool) {
	menuID := ""
	for _, node := range nodes {
		for exit, target := range node.Exits {
			if target != callbackID {
				continue
			}
			if menuID != "" || node.Kind != VoiceMenu || exit != "digit:1" {
				return "", false
			}
			effect, problem := parseVoiceEffect(node)
			if problem != "" || effect.TwoChoices {
				return "", false
			}
			menuID = node.ID
		}
	}
	return menuID, menuID != ""
}

func callbackNodeIssue(node Node, nodes []Node, bookingPreview bool) *Issue {
	queue, problem := parseFixedQueue(node)
	if bookingPreview {
		if config, ok := parseCallbackBooking(node); ok {
			queue, problem = config.QueueID, ""
		} else {
			problem = "Set queueId and an ordinary callAtVariable for the booked callback preview."
		}
	}
	if problem != "" {
		return &Issue{Code: "unsupported_voice_config", NodeID: node.ID, Field: "config", Message: problem}
	}
	menuID, confirmed := callbackConfirmation(nodes, node.ID)
	if !confirmed {
		return &Issue{Code: "callback_confirmation_required", NodeID: node.ID, Field: "exits",
			Message: "Connect Callback only to digit:1 from a one-choice local Menu."}
	}
	for _, target := range nodes {
		if target.Kind == VoiceVoicemail {
			return &Issue{Code: "callback_voicemail_mixed", NodeID: node.ID, Field: "kind",
				Message: "Publish Callback and Voicemail in separate local voice workflows."}
		}
	}
	if len(node.Exits) == 1 && node.Exits["failure"] != "" {
		fallback := node.Exits["failure"]
		for _, target := range nodes {
			if target.ID == menuID && (target.Exits["noInput"] != fallback || target.Exits["error"] != fallback) {
				return &Issue{Code: "callback_failure_enqueue_required", NodeID: node.ID, Field: "exits",
					Message: "Connect Menu No input, Menu Error and Callback Failure to the same Enqueue."}
			}
		}
		for _, target := range nodes {
			if target.ID == fallback && target.Kind == "enqueue" {
				if fallbackQueue, issue := parseEnqueue(target); issue == "" && fallbackQueue == queue {
					return nil
				}
			}
		}
	}
	return &Issue{Code: "callback_failure_enqueue_required", NodeID: node.ID, Field: "exits",
		Message: "Connect only Failure to an Enqueue for the same fixed queue."}
}

// EncodeCallbackVariables enforces the storage boundary even if callers
// supply richer secure objects than the workflow preview produces.
func EncodeCallbackVariables(vars map[string]json.RawMessage) ([]byte, error) {
	if len(vars) > maxVariables {
		return nil, errAlert
	}
	out := make(map[string]json.RawMessage, len(vars))
	for k, v := range vars {
		if !writableVariable(k) {
			return nil, errAlert
		}
		if _, ok := primitive(v); ok {
			out[k] = v
			continue
		}
		var m struct {
			Kind   string `json:"kind"`
			Secure bool   `json:"secure"`
		}
		if json.Unmarshal(v, &m) != nil || !m.Secure || !identifier.MatchString(m.Kind) {
			return nil, errAlert
		}
		out[k], _ = json.Marshal(m)
	}
	return json.Marshal(out)
}

// The current live runtime accepts primitive values. A trusted caller may
// identify secure names by kind. Only markers for those names are retained.
func snapshotCallbackVariables(variables map[string]any, secure map[string]string) map[string]json.RawMessage {
	values := make(map[string]json.RawMessage, len(variables)+len(secure))
	for name, value := range variables {
		if _, isSecure := secure[name]; !isSecure {
			values[name], _ = json.Marshal(value)
		}
	}
	for name, kind := range secure {
		values[name], _ = json.Marshal(struct {
			Kind   string `json:"kind"`
			Secure bool   `json:"secure"`
		}{Kind: kind, Secure: true})
	}
	return values
}
