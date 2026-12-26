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

// MixedVoice reports whether a publication needs the separate, explicitly
// enabled local route. Inspect all branches, even those a caller never visits.
func MixedVoice(graph Graph) bool {
	var callback, voicemail bool
	for _, node := range graph.Nodes {
		callback = callback || node.Kind == VoiceCallback
		voicemail = voicemail || node.Kind == VoiceVoicemail
	}
	return callback && voicemail
}

// WF-4, CB-1. The one-key confirmation Menu reserves a queue position.
// Neither an invalid input nor a denied conversion may divert that position
// to a second destination. Ordinary callbackNodeIssue and voiceEffectIssue
// still require the dedicated confirmation and an Audio cue before capture.
func mixedVoiceIssue(graph Graph, booking bool) *Issue {
	var callbacks, mailboxes int
	var fallback, queue string
	for _, n := range graph.Nodes {
		switch n.Kind {
		case VoiceCallback:
			callbacks++
			fallback = n.Exits["failure"]
		case VoiceVoicemail:
			mailboxes++
		}
	}
	if booking || callbacks != 1 || mailboxes != 1 {
		return &Issue{Code: "mixed_voice_targets", Field: "nodes",
			Message: "Use one immediate Callback and one Voicemail. Publish scheduled callbacks separately."}
	}
	for _, n := range graph.Nodes {
		switch n.Kind {
		case "enqueue", VoiceCallback, VoiceVoicemail:
			target, problem := parseFixedQueue(n)
			if problem != "" || queue != "" && target != queue {
				return &Issue{Code: "mixed_voice_queue", NodeID: n.ID, Field: "config.queueId",
					Message: "Use the same fixed queue for every Enqueue, Callback and Voicemail."}
			}
			queue = target
		case VoiceMenu:
			if n.Exits["noInput"] != fallback || n.Exits["error"] != fallback {
				return &Issue{Code: "callback_voicemail_mixed", NodeID: n.ID, Field: "exits",
					Message: "Connect every Menu No input and Invalid key to the same Enqueue as Callback Failure."}
			}
		}
	}
	return nil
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
