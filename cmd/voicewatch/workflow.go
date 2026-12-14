package main

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"slices"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	workflowTone           = "tone_stream://%(600,0,440)"
	workflowHoldTone       = "tone_stream://%(2000,0,440)"
	workflowPlaybackBudget = 850 * time.Millisecond
	workflowHoldBudget     = 2250 * time.Millisecond
	workflowMarkerVariable = "poutine_workflow_operation"
	workflowMarkerHeader   = "variable_" + workflowMarkerVariable
	maxWorkflowDispatches  = 64
	workflowInputGrace     = 100 * time.Millisecond
)

type workflowDispatch struct {
	Command      voicewire.WorkflowCommand `json:"command"`
	At           time.Time                 `json:"at"`
	Proven       bool                      `json:"proven,omitempty"`
	Armed        bool                      `json:"armed,omitempty"`
	ArmedAt      *time.Time                `json:"armedAt,omitempty"`
	CaptureStart *time.Time                `json:"captureStart,omitempty"`
	CaptureStop  *time.Time                `json:"captureStop,omitempty"`
	CallerEnded  *time.Time                `json:"callerEnded,omitempty"`
}

func (d workflowDispatch) valid() bool {
	if !d.Command.Valid() || d.At.IsZero() || d.At.After(d.Command.Deadline) || (d.Armed && d.Command.Kind != "menu") {
		return false
	}
	if d.ArmedAt != nil && (!d.Armed || d.ArmedAt.Before(d.At) || !d.ArmedAt.Before(d.Command.Deadline)) {
		return false
	}
	if d.CaptureStart == nil && d.CaptureStop == nil && d.CallerEnded == nil {
		return true
	}
	return d.Command.Kind == "voicemail" &&
		(d.CaptureStart == nil || !d.CaptureStart.After(d.Command.Deadline)) &&
		(d.CaptureStop == nil || (d.CaptureStart != nil && !d.CaptureStop.Before(*d.CaptureStart) &&
			!d.CaptureStop.After(d.Command.Deadline)))
}

func (s *deliverySpool) workflowClaim(now time.Time) (voicewire.Claim, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Active != nil {
		for _, leg := range s.parked {
			if leg.kind == "park" && leg.transfer == "" && leg.observation == s.state.Active.Observation && leg.deadline.After(now) {
				return voicewire.Claim{Version: voicewire.Version, Binding: s.state.Active.Binding,
					Observation: leg.observation, Core: leg.core}, true
			}
		}
	}
	return voicewire.Claim{}, false
}

func (s *deliverySpool) eligibleWorkflow(command voicewire.WorkflowCommand, now time.Time) bool {
	return command.Valid() && command.Deadline.After(now) && s.parkedWorkflowCaller(command, now)
}

func (s *deliverySpool) parkedWorkflowCaller(command voicewire.WorkflowCommand, now time.Time) bool {
	if s.state.Active == nil || command.Observation != s.state.Active.Observation {
		return false
	}
	caller := s.parked[command.Caller]
	return caller.kind == "park" && caller.transfer == "" && caller.core == command.Core && caller.observation == command.Observation &&
		caller.deadline.After(now) && !command.Deadline.After(caller.deadline)
}

func (s *deliverySpool) dispatchWorkflow(command voicewire.WorkflowCommand, now time.Time, write func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.eligibleWorkflow(command, now) || command.Deadline.Sub(now) < workflowToneBudget(command.Kind) {
		return nil
	}
	next := s.state
	next.WorkflowDispatches = make([]workflowDispatch, 0, len(s.state.WorkflowDispatches)+1)
	for _, prior := range s.state.WorkflowDispatches {
		if prior.Command.Operation == command.Operation ||
			(prior.Command.Caller == command.Caller && !prior.Proven && prior.Command.Deadline.After(now)) {
			return nil
		}
		if prior.Command.Deadline.Add(time.Minute).After(now) {
			next.WorkflowDispatches = append(next.WorkflowDispatches, prior)
		}
	}
	if len(next.WorkflowDispatches) == maxWorkflowDispatches {
		return s.markPressure(now)
	}
	next.WorkflowDispatches = append(next.WorkflowDispatches, workflowDispatch{Command: command, At: now.UTC().Truncate(time.Microsecond)})
	if err := s.persist(next); err != nil {
		return err
	}
	if !s.eligibleWorkflow(command, time.Now()) {
		return nil
	}
	err := write() // The durable journal fences an ambiguous native write.
	armedAt := time.Now().UTC().Truncate(time.Microsecond)
	if err != nil || command.Kind != "menu" || armedAt.Before(now.UTC().Truncate(time.Microsecond)) || !command.Deadline.After(armedAt) {
		return nil
	}
	next = s.state
	if len(next.Pending) >= maxPendingDelivery-1 {
		return s.markPressure(armedAt)
	}
	armed := *next.Active
	armed.Kind, armed.At, armed.Core, armed.Leg = "workflow_armed", armedAt, command.Core, command.Caller
	armed.Workflow = command.Operation
	next.WorkflowDispatches = slices.Clone(next.WorkflowDispatches)
	dispatch := &next.WorkflowDispatches[len(next.WorkflowDispatches)-1]
	dispatch.Armed, dispatch.ArmedAt = true, &armedAt
	next.Pending = append(slices.Clone(next.Pending), armed)
	return s.persist(next)
}

func (s *deliverySpool) workflowEffect(ctx context.Context, command voicewire.WorkflowCommand, password string) error {
	s.mu.Lock()
	eligible := s.eligibleWorkflow(command, time.Now())
	s.mu.Unlock()
	if !eligible {
		return nil
	}
	return withSwitchControl(ctx, password, command.Deadline, func(ctx context.Context, conn net.Conn, reader *bufio.Reader) error {
		if !verifySwitchLeg(conn, reader, command.Caller, eslAdmissionID) {
			return nil
		}
		peer, err := boundedESLAPI(conn, reader, "uuid_getvar "+command.Caller+" bridge_uuid")
		if err != nil || peer != "_undef_" {
			return nil
		}
		if command.Kind == voicewire.WorkflowCallbackRelease {
			core, err := boundedESLAPI(conn, reader, "global_getvar core_uuid")
			if err != nil || core != command.Core {
				return nil
			}
			operation, err := boundedESLAPI(conn, reader, "uuid_getvar "+command.Caller+" "+workflowMarkerVariable)
			if err != nil || operation != command.PriorOperation {
				return nil
			}
			return writeSwitchEffect(ctx, conn, reader, "uuid_kill "+command.Caller+" NORMAL_CLEARING", func(write func() error) error {
				return s.dispatchWorkflow(command, time.Now(), write)
			})
		}
		if command.Kind == "menu" {
			return s.dispatchWorkflow(command, time.Now(), func() error {
				return markWorkflowOperation(ctx, conn, reader, command, true)
			})
		}
		if command.Kind == "voicemail" {
			return s.recordVoicemail(ctx, conn, reader, command)
		}
		tone := workflowTone
		if command.Kind == "musicOnHold" {
			tone = workflowHoldTone
		}
		return writeSwitchEffect(ctx, conn, reader, "uuid_broadcast "+command.Caller+" playback::"+tone+" aleg",
			func(write func() error) error {
				return s.dispatchWorkflow(command, time.Now(), func() error {
					if err := markWorkflowOperation(ctx, conn, reader, command, false); err != nil {
						return err
					}
					if time.Until(command.Deadline) < workflowToneBudget(command.Kind) {
						return errors.New("native workflow cue no longer fits its deadline")
					}
					return write()
				})
			})
	})
}

func workflowToneBudget(kind string) time.Duration {
	switch kind {
	case "audio":
		return workflowPlaybackBudget
	case "musicOnHold":
		return workflowHoldBudget
	case "voicemail":
		return voicemailRecordingBudget
	default:
		return 0
	}
}

func markWorkflowOperation(ctx context.Context, conn net.Conn, reader *bufio.Reader, command voicewire.WorkflowCommand, readBack bool) error {
	deadline, ok := ctx.Deadline()
	if !ok || ctx.Err() != nil || conn.SetDeadline(minTimeLimit(deadline, time.Now().Add(100*time.Millisecond))) != nil {
		return errors.New("native workflow marker deadline expired")
	}
	reply, err := boundedESLAPI(conn, reader, "uuid_setvar_multi "+command.Caller+" "+workflowMarkerVariable+"="+command.Operation)
	if err != nil || reply != "+OK" {
		return errors.New("native workflow marker failed")
	}
	if readBack {
		value, err := boundedESLAPI(conn, reader, "uuid_getvar "+command.Caller+" "+workflowMarkerVariable)
		if err != nil || value != command.Operation {
			return errors.New("native workflow marker was not verified")
		}
	}
	return conn.SetDeadline(deadline)
}

func fetchWorkflowCommand(ctx context.Context, client *http.Client, claim voicewire.Claim) (voicewire.WorkflowCommand, bool) {
	var command voicewire.WorkflowCommand
	if !fetchVoiceCommand(ctx, client, claim, voicewire.WorkflowClaimPath, &command) || !command.Valid() ||
		command.Observation != claim.Observation || command.Core != claim.Core {
		return voicewire.WorkflowCommand{}, false
	}
	return command, true
}

func (s *deliverySpool) observeWorkflow(event observationEvent, now time.Time) error {
	for i, dispatch := range s.state.WorkflowDispatches {
		command := dispatch.Command
		result := scopedWorkflowResult(command, event.WorkflowResult)
		if dispatch.Proven || command.Operation != event.WorkflowMarker || command.Caller != event.LegID ||
			command.Core != event.CoreID || result == "" ||
			!s.parkedWorkflowCaller(command, now) || event.At.After(command.Deadline) ||
			event.At.Before(s.parked[command.Caller].deadline.Add(-voicewire.ParkLimit)) {
			continue
		}
		// Legacy armed dispatches can still time out. Input needs the exact arm receipt time.
		if command.Kind == "menu" && (!dispatch.Armed || dispatch.ArmedAt == nil || event.At.Before(*dispatch.ArmedAt)) {
			continue
		}
		return s.proveWorkflow(i, event.At, result, now)
	}
	return nil
}

func scopedWorkflowResult(command voicewire.WorkflowCommand, result string) string {
	switch {
	case command.Kind == "audio" && result == "played", command.Kind == "musicOnHold" && result == "elapsed":
		return result
	case command.Kind == "menu" && (result == "chosen" || result == "invalid"):
		return result
	case command.Kind == "menu" && result == "alternative":
		if command.TwoChoices {
			return result
		}
		return "invalid"
	default:
		return ""
	}
}

func (s *deliverySpool) expireWorkflowMenus(now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, dispatch := range s.state.WorkflowDispatches {
		command := dispatch.Command
		if command.Kind != "menu" || !dispatch.Armed || dispatch.Proven ||
			now.Before(command.Deadline.Add(workflowInputGrace)) || !s.parkedWorkflowCaller(command, now) {
			continue
		}
		if err := s.proveWorkflow(i, now.UTC().Truncate(time.Microsecond), "no_input", now); err != nil {
			return err
		}
	}
	return nil
}

func (s *deliverySpool) proveWorkflow(i int, at time.Time, reason string, now time.Time) error {
	if len(s.state.Pending) >= maxPendingDelivery-1 {
		return s.markPressure(now)
	}
	next := s.state
	next.WorkflowDispatches = slices.Clone(next.WorkflowDispatches)
	dispatch := &next.WorkflowDispatches[i]
	dispatch.Proven = true
	command := dispatch.Command
	proof := *next.Active
	proof.Kind, proof.At, proof.Core, proof.Leg = "workflow_effect", at, command.Core, command.Caller
	proof.Workflow, proof.Reason = command.Operation, reason
	next.Pending = append(slices.Clone(next.Pending), proof)
	return s.persist(next)
}
