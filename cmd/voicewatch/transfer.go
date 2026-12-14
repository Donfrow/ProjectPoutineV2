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

const maxTransferDispatches = 64

type transferDispatch struct {
	Command          voicewire.TransferCommand `json:"command"`
	At               time.Time                 `json:"at"`
	NativeUntil      time.Time                 `json:"nativeUntil"`
	Park             *time.Time                `json:"park,omitempty"`
	StationEnd       *time.Time                `json:"stationEnd,omitempty"`
	StationEndMarked bool                      `json:"stationEndMarked,omitempty"`
	CallerEnded      bool                      `json:"callerEnded,omitempty"`
}

func (dispatch transferDispatch) valid() bool {
	return dispatch.Command.Valid() && !dispatch.At.IsZero() && !dispatch.At.After(dispatch.Command.Deadline) &&
		dispatch.NativeUntil.After(dispatch.At) && dispatch.validNativeTime(dispatch.Park) && dispatch.validStationEnd()
}

func (dispatch transferDispatch) validStationEnd() bool {
	if dispatch.StationEndMarked {
		return dispatch.StationEnd != nil && !dispatch.StationEnd.IsZero() && !dispatch.StationEnd.After(dispatch.NativeUntil)
	}
	return dispatch.validNativeTime(dispatch.StationEnd)
}

func (dispatch transferDispatch) validNativeTime(at *time.Time) bool {
	return at == nil || (!at.Before(dispatch.At) && !at.After(dispatch.NativeUntil))
}

func (s *deliverySpool) eligibleTransfer(command voicewire.TransferCommand, now time.Time) bool {
	if !command.Valid() {
		return false
	}
	if prior := s.lastHold(command.Attempt); prior != nil && (!prior.Proven || prior.Command.Held) {
		return false
	}
	return s.eligibleLivePair(command.BridgeCommand, now)
}

func (s *deliverySpool) dispatchTransfer(command voicewire.TransferCommand, now time.Time, write func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.eligibleTransfer(command, now) {
		return nil
	}
	next := s.state
	next.TransferDispatches = make([]transferDispatch, 0, len(next.TransferDispatches)+1)
	for _, prior := range s.state.TransferDispatches {
		if prior.Command.Request == command.Request || prior.Command.Caller == command.Caller ||
			prior.Command.Attempt == command.Attempt || prior.Command.Station == command.Station {
			return nil
		}
		if prior.NativeUntil.Add(time.Minute).After(now) {
			next.TransferDispatches = append(next.TransferDispatches, prior)
		}
	}
	for _, prior := range s.state.EndDispatches {
		if prior.Command.Attempt == command.Attempt {
			return nil
		}
	}
	if len(next.TransferDispatches) >= maxTransferDispatches {
		return s.markPressure(now)
	}
	nativeUntil := s.connected[command.Attempt].deadline.Add(time.Second)
	if command.NativeDeadline != nil {
		nativeUntil = minTimeLimit(nativeUntil, *command.NativeDeadline)
	}
	next.TransferDispatches = append(next.TransferDispatches, transferDispatch{
		Command: command, At: now.UTC().Truncate(time.Microsecond), NativeUntil: nativeUntil,
	})
	if err := s.persist(next); err != nil {
		return err
	}
	if s.eligibleTransfer(command, time.Now()) {
		// Unknown switch writes are fenced by the persisted dispatch.
		_ = write()
	}
	return nil
}

func (s *deliverySpool) transferEffect(ctx context.Context, command voicewire.TransferCommand, password string) error {
	s.mu.Lock()
	eligible := s.eligibleTransfer(command, time.Now())
	s.mu.Unlock()
	if !eligible {
		return nil
	}
	return withSwitchPair(ctx, password, command.BridgeCommand, func(ctx context.Context, conn net.Conn, reader *bufio.Reader) error {
		if !verifySwitchPeers(conn, reader, command.BridgeCommand) {
			return nil
		}
		return writeSwitchEffect(ctx, conn, reader,
			"uuid_transfer "+command.Caller+" "+eslTransferDestination+" XML "+eslTransferContext,
			func(write func() error) error {
				return s.dispatchTransfer(command, time.Now(), func() error {
					if !markTransferStation(ctx, conn, reader, command) {
						return errors.New("could not mark the exact native transfer station")
					}
					return write()
				})
			})
	})
}

func markTransferStation(ctx context.Context, conn net.Conn, reader *bufio.Reader, command voicewire.TransferCommand) bool {
	deadline, ok := ctx.Deadline()
	if !ok || ctx.Err() != nil || !command.Valid() ||
		conn.SetDeadline(minTimeLimit(deadline, time.Now().Add(100*time.Millisecond))) != nil {
		return false
	}
	// The native channel variable is written only on the proven old station
	// and after journaling the request. It is never a SIP header.
	reply, err := boundedESLAPI(conn, reader, "uuid_setvar "+command.Station+" "+transferReleaseVariable+" "+command.Request)
	return err == nil && reply == "+OK" && conn.SetDeadline(deadline) == nil
}

func fetchTransferCommand(ctx context.Context, client *http.Client, claim voicewire.Claim) (voicewire.TransferCommand, bool) {
	var command voicewire.TransferCommand
	if !fetchVoiceCommand(ctx, client, claim, voicewire.TransferClaimPath, &command) || !command.Valid() ||
		command.Observation != claim.Observation || command.Core != claim.Core {
		return voicewire.TransferCommand{}, false
	}
	return command, true
}

// Observe two independent native facts before publishing release. The same
// journal fence scopes both to the original observation, caller and station.
func (s *deliverySpool) observeTransfer(event observationEvent, now time.Time) (bool, error) {
	switch event.Kind {
	case "repark", "station_end", "hangup":
	default:
		return false, nil
	}
	at := event.At.UTC()
	for i, dispatch := range s.state.TransferDispatches {
		command := dispatch.Command
		if command.Observation != s.state.Active.Observation || command.Core != event.CoreID {
			continue
		}
		markedStation := event.Kind == "station_end" && event.LegID == command.Station &&
			event.TransferMarker == command.Request && !at.IsZero() && !at.After(dispatch.NativeUntil)
		if markedStation && (dispatch.CallerEnded || dispatch.StationEnd != nil) {
			return true, nil
		}
		if dispatch.CallerEnded || (!markedStation && !dispatch.validNativeTime(&at)) {
			continue
		}
		wasReleased := dispatch.Park != nil && dispatch.StationEnd != nil
		switch {
		case event.Kind == "hangup" && event.LegID == command.Caller:
			dispatch.CallerEnded = true
		case event.Kind == "repark" && event.LegID == command.Caller && dispatch.Park == nil && !at.After(command.Deadline):
			dispatch.Park = &at
		case markedStation:
			// FreeSWITCH stamps events from its cached timer. The private
			// request marker proves this B-leg event followed the durable
			// journal and exact-pair preflight, even on the previous tick.
			dispatch.StationEnd = &at
			dispatch.StationEndMarked = true
		default:
			continue
		}
		next := s.state
		next.TransferDispatches = slices.Clone(next.TransferDispatches)
		next.TransferDispatches[i] = dispatch
		if !dispatch.CallerEnded && !wasReleased && dispatch.Park != nil && dispatch.StationEnd != nil {
			if len(next.Pending) >= maxPendingDelivery-1 {
				return markedStation, s.markPressure(now)
			}
			release := *next.Active
			release.Kind, release.Core, release.Leg, release.Peer = "transfer_released", command.Core, command.Caller, command.Station
			release.At, release.Transfer = *dispatch.Park, command.Request
			next.Pending = append(slices.Clone(next.Pending), release)
		}
		return markedStation, s.persist(next)
	}
	return false, nil
}

func (s *deliverySpool) acceptedTransfer(event voicewire.Event, now time.Time) {
	if s.state.Active == nil || event.Observation != s.state.Active.Observation {
		return
	}
	for _, dispatch := range s.state.TransferDispatches {
		command := dispatch.Command
		if command.Request != event.Transfer || command.Caller != event.Leg || command.Station != event.Peer ||
			command.Core != event.Core || command.Observation != event.Observation || dispatch.Park == nil ||
			dispatch.StationEnd == nil || dispatch.CallerEnded || !dispatch.Park.Equal(event.At) {
			continue
		}
		deadline := minTimeLimit(dispatch.Park.Add(voicewire.TransferParkLimit), dispatch.NativeUntil)
		if deadline.After(now) {
			if s.parked == nil {
				s.parked = make(map[string]parkedLeg)
			}
			s.parked[event.Leg] = parkedLeg{kind: "park", core: event.Core, observation: event.Observation,
				transfer: event.Transfer, deadline: deadline, nativeDeadline: dispatch.NativeUntil}
		}
		return
	}
}
