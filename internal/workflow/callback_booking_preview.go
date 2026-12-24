package workflow

import (
	"context"
	"regexp"
	"strings"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const CallbackBookingPreviewed = "callback_booking_previewed"

// CallbackBookingPreviewPolicy supplies a trusted preview clock and resolved
// zones. Workflow values provide the date-time text only.
type CallbackBookingPreviewPolicy struct {
	Now          time.Time
	CustomerZone *time.Location
	BusinessZone *time.Location
}

type callbackBookingConfig struct {
	QueueID        string `json:"queueId"`
	CallAtVariable string `json:"callAtVariable"`
}

var callbackBookingTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,6})?(?:Z|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])?$`)

// PreviewCallbackBooking uses synthetic voice outcomes. It cannot return a
// live callback plan or publish a workflow revision.
func PreviewCallbackBooking(ctx context.Context, input PreviewInput, policy CallbackBookingPreviewPolicy) PreviewResult {
	input.VoiceEffects = true
	return preview(ctx, input, &policy, false)
}

// ValidateBookedVoiceGraph is only used by explicit booked publication and
// the local voice executor. A booked graph cannot contain immediate callbacks.
func ValidateBookedVoiceGraph(graph Graph) []Issue {
	if issues := validateExecutionGraph(graph, true, true); len(issues) > 0 {
		return issues
	}
	for _, node := range graph.Nodes {
		if node.Kind == VoiceCallback {
			return nil
		}
	}
	return []Issue{{Code: "booking_required", Field: "nodes", Message: "Include a Callback with a callAtVariable."}}
}

// PlanBookedVoice retains the live private snapshot only after a pinned graph
// and the original Menu result agree. Preview never receives this capability.
func PlanBookedVoice(ctx context.Context, input PreviewInput, policy CallbackBookingPreviewPolicy) PreviewResult {
	if input.ExpectedDigest == "" || !input.VoiceEffects {
		return PreviewResult{Status: "invalid_input"}
	}
	return preview(ctx, input, &policy, true)
}

func parseCallbackBooking(node Node) (callbackBookingConfig, bool) {
	var config callbackBookingConfig
	valid := wirejson.Decode(node.Config, &config) && fixedQueueUUID.MatchString(config.QueueID) &&
		config.QueueID != "00000000-0000-0000-0000-000000000000" && writableVariable(config.CallAtVariable)
	return config, valid
}

func resolveCallbackBookingTime(value string, policy CallbackBookingPreviewPolicy) (time.Time, bool) {
	if policy.Now.IsZero() || !callbackBookingTimestamp.MatchString(value) || strings.HasPrefix(value, "0000-") || strings.HasSuffix(value, "-00:00") {
		return time.Time{}, false
	}
	const civilLayout = "2006-01-02T15:04:05"
	var instant time.Time
	var err error
	if strings.ContainsAny(value[19:], "Z+-") {
		instant, err = time.Parse(time.RFC3339Nano, value)
	} else {
		var civil time.Time
		civil, err = time.Parse(civilLayout, value)
		if err == nil && civil.Year() > 0 {
			zone := policy.CustomerZone
			if zone == nil {
				zone = policy.BusinessZone
			}
			if zone != nil && zone != time.Local && (zone == time.UTC || scheduleZoneName.MatchString(zone.String())) {
				instant = earliestCallbackBookingOccurrence(civil, zone)
			}
		}
	}
	if err != nil || instant.IsZero() || instant.UTC().Year() < 1 || instant.UTC().Year() > 9999 || instant.Before(policy.Now) {
		return time.Time{}, false
	}
	return instant.UTC(), true
}

func earliestCallbackBookingOccurrence(civil time.Time, zone *time.Location) time.Time {
	const searchRadius = 26 * time.Hour
	const civilMicroLayout = "2006-01-02T15:04:05.000000"
	stop := civil.Add(searchRadius)
	wanted := civil.Format(civilMicroLayout)
	var earliest time.Time
	// Iterate actual zone intervals so sub-hour changes and skipped dates
	// use the same rule as ordinary daylight saving changes.
	for at, intervals := civil.Add(-searchRadius), 0; !at.After(stop) && intervals < 64; intervals++ {
		local := at.In(zone)
		_, offset := local.Zone()
		candidate := civil.Add(-time.Duration(offset) * time.Second)
		if candidate.In(zone).Format(civilMicroLayout) == wanted &&
			(earliest.IsZero() || candidate.Before(earliest)) {
			earliest = candidate
		}
		_, end := local.ZoneBounds()
		if end.IsZero() || end.After(stop) {
			return earliest
		}
		if !end.After(at) {
			return time.Time{}
		}
		at = end
	}
	return time.Time{}
}
