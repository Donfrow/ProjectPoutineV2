package workflow

import (
	"regexp"

	"projectpoutinev2/internal/wirejson"
)

const EnqueuePlanned = "enqueue_planned"

var fixedQueueUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

type fixedQueueConfig struct {
	QueueID string `json:"queueId"`
}

type QueueTarget struct {
	NodeID  string
	QueueID string
	Kind    string
}

func standardVoice(graph Graph) bool {
	return graph.Channel == "voice" && graph.Role == "standard"
}

func parseFixedQueue(node Node) (string, string) {
	var config fixedQueueConfig
	if !wirejson.Decode(node.Config, &config) || !fixedQueueUUID.MatchString(config.QueueID) ||
		config.QueueID == "00000000-0000-0000-0000-000000000000" {
		return "", "Set queueId to a fixed, nonzero lowercase queue UUID."
	}
	return config.QueueID, ""
}

func parseEnqueue(node Node) (string, string) {
	if len(node.BasicTreatment) != 0 {
		return "", "Remove in-queue treatment from this fixed Enqueue."
	}
	return parseFixedQueue(node)
}

// VoiceQueueTargets lists the fixed destinations of a validated standard voice
// graph, including branches that a particular run does not reach.
func VoiceQueueTargets(graph Graph) []QueueTarget {
	var targets []QueueTarget
	if !standardVoice(graph) {
		return targets
	}
	for _, node := range graph.Nodes {
		switch node.Kind {
		case "enqueue", VoiceVoicemail, VoiceCallback:
			if queue, problem := parseFixedQueue(node); problem == "" {
				targets = append(targets, QueueTarget{NodeID: node.ID, QueueID: queue, Kind: node.Kind})
			} else if booking, ok := parseCallbackBooking(node); ok && node.Kind == VoiceCallback {
				targets = append(targets, QueueTarget{NodeID: node.ID, QueueID: booking.QueueID, Kind: node.Kind})
			}
		}
	}
	return targets
}
