package queueposition

import (
	"cmp"
	"math"
	"slices"
	"time"
)

const (
	MaxSlots       = 20_000
	MaxSamples     = 20_000
	MaxLiveSamples = 200
	SampleWindow   = 2 * time.Hour
	MaxHandleTime  = 4 * time.Hour
	MinLiveSamples = 5
)

type ServingState string

const (
	Available  ServingState = "available"
	WrapUp     ServingState = "wrap_up"
	NotServing ServingState = "not_serving"
)

type ServingSlots struct {
	AgentID, Channel string
	State            ServingState
	Ready            bool
	Max, Free        int64
}

// HandleSample is an actual completed accepted-to-completed interaction.
// AcceptedAt through CompletedAt includes both talk and wrap-up.
type HandleSample struct {
	TaskID, QueueID, Channel string
	AcceptedAt, CompletedAt  time.Time
}

type Confidence string

const (
	Low    Confidence = "low"
	Medium Confidence = "medium"
	High   Confidence = "high"
)

type WaitReason string

const (
	InsufficientSamples WaitReason = "not_enough_data"
	NoServingAgents     WaitReason = "no_agent_currently_serving"
	InvalidWaitEvidence WaitReason = "invalid_evidence"
)

type WaitBasis string

const LiveSamples WaitBasis = "live"

type WaitEstimate struct {
	Available            bool
	Seconds              int64
	Micros               int64 // Ceiling for threshold comparisons, independent of display rounding.
	AverageHandleSeconds int64
	Samples              int
	RetainedSamples      int
	Confidence           Confidence
	Basis                WaitBasis
	Reason               WaitReason
}

func estimateWait(snapshot Snapshot, task *Task, eligible map[string]struct{}, position int) WaitEstimate {
	serving, free, valid := countSlots(snapshot.Slots, task.Channel, eligible)
	if !valid {
		return WaitEstimate{Reason: InvalidWaitEvidence}
	}
	if serving == 0 {
		return WaitEstimate{Reason: NoServingAgents}
	}
	sum, retained, count, valid := liveHandleTimes(snapshot.Samples, snapshot.AsOf, task.QueueID, task.Channel)
	if !valid {
		return WaitEstimate{Reason: InvalidWaitEvidence}
	}
	if retained < MinLiveSamples {
		return WaitEstimate{Reason: InsufficientSamples}
	}
	average := roundHalfUp(sum, int64(retained)*int64(time.Second/time.Microsecond))
	confidence := Low
	switch {
	case retained >= 30:
		confidence = High
	case retained >= 10:
		confidence = Medium
	}
	var seconds, micros int64
	if remaining := int64(position) - free; remaining > 0 {
		// AHT × (m − 0.5) / S, preserving the exact trimmed mean as a
		// rational number until the final whole-second rounding.
		scale := 2 * int64(retained) * int64(time.Second/time.Microsecond)
		factor := 2*remaining - 1
		if serving > math.MaxInt64/scale || sum > math.MaxInt64/factor {
			return WaitEstimate{Reason: InvalidWaitEvidence}
		}
		seconds = roundHalfUp(sum*factor, scale*serving)
		micros = 1 + (sum*factor-1)/(2*int64(retained)*serving)
	}
	return WaitEstimate{Available: true, Seconds: seconds, Micros: micros, AverageHandleSeconds: average, Samples: count,
		RetainedSamples: retained, Confidence: confidence, Basis: LiveSamples}
}

func countSlots(slots []ServingSlots, channel string, eligible map[string]struct{}) (serving, free int64, valid bool) {
	if len(slots) > MaxSlots {
		return 0, 0, false
	}
	type key struct{ agent, channel string }
	seen := make(map[key]struct{}, len(slots))
	for _, slot := range slots {
		identity := key{slot.AgentID, slot.Channel}
		if _, duplicate := seen[identity]; duplicate || !validID(slot.AgentID) || !validChannel(slot.Channel) ||
			(slot.State != Available && slot.State != WrapUp && slot.State != NotServing) ||
			slot.Max < 0 || slot.Free < 0 || slot.Free > slot.Max {
			return 0, 0, false
		}
		seen[identity] = struct{}{}
		if _, member := eligible[slot.AgentID]; !member || slot.Channel != channel || !slot.Ready || slot.State == NotServing {
			continue
		}
		if serving > math.MaxInt64-slot.Max || free > math.MaxInt64-slot.Free {
			return 0, 0, false
		}
		serving += slot.Max
		free += slot.Free
	}
	return serving, free, free <= serving
}

func liveHandleTimes(samples []HandleSample, asOf time.Time, queue, channel string) (sum int64, retained, count int, valid bool) {
	if len(samples) > MaxSamples {
		return 0, 0, 0, false
	}
	seen := make(map[string]struct{}, len(samples))
	window := asOf.Add(-SampleWindow)
	matched := make([]HandleSample, 0, min(len(samples), MaxLiveSamples))
	for _, sample := range samples {
		if _, duplicate := seen[sample.TaskID]; duplicate || !validID(sample.TaskID) || !validID(sample.QueueID) || !validChannel(sample.Channel) ||
			!validInstant(sample.AcceptedAt) || !validInstant(sample.CompletedAt) || sample.CompletedAt.After(asOf) {
			return 0, 0, 0, false
		}
		seen[sample.TaskID] = struct{}{}
		duration := sample.CompletedAt.Sub(sample.AcceptedAt)
		if sample.QueueID == queue && sample.Channel == channel && !sample.CompletedAt.Before(window) && duration > 0 && duration <= MaxHandleTime {
			matched = append(matched, sample)
		}
	}
	slices.SortFunc(matched, func(a, b HandleSample) int {
		if order := b.CompletedAt.Compare(a.CompletedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.TaskID, b.TaskID)
	})
	count = min(len(matched), MaxLiveSamples)
	durations := make([]int64, count)
	for index, sample := range matched[:count] {
		durations[index] = sample.CompletedAt.Sub(sample.AcceptedAt).Microseconds()
	}
	slices.Sort(durations)
	trim := count / 10
	for _, duration := range durations[trim : count-trim] {
		sum += duration
	}
	return sum, count - 2*trim, count, true
}

func roundHalfUp(numerator, denominator int64) int64 {
	value, remainder := numerator/denominator, numerator%denominator
	if remainder >= denominator-remainder {
		return value + 1
	}
	return value
}
