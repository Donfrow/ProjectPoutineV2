package main

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const maxEndDispatches = 128

type connectedPair struct {
	command  voicewire.BridgeCommand
	deadline time.Time
	provenAt time.Time
}

type endDispatch struct {
	Command voicewire.EndCommand `json:"command"`
	At      time.Time            `json:"at"`
}

func (s *deliverySpool) pruneConnected(event observationEvent, now time.Time) {
	for attempt, pair := range s.connected {
		command := pair.command
		if command.Observation != s.state.Active.Observation || !pair.deadline.After(now) ||
			(command.Core == event.CoreID && pairEnded(command, event) &&
				(event.Kind != "unbridged" || !event.At.Before(pair.provenAt))) {
			delete(s.connected, attempt)
		}
	}
}

func pairEnded(command voicewire.BridgeCommand, event observationEvent) bool {
	switch event.Kind {
	case "hangup":
		return event.LegID == command.Caller
	case "station_end":
		return event.LegID == command.Station
	case "unbridged":
		return (event.LegID == command.Caller && (event.PeerID == "" || event.PeerID == command.Station)) ||
			(event.LegID == command.Station && (event.PeerID == "" || event.PeerID == command.Caller))
	default:
		return false
	}
}

func (s *deliverySpool) endClaim(now time.Time) (voicewire.Claim, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Active == nil {
		return voicewire.Claim{}, false
	}
	s.pruneConnected(observationEvent{}, now)
	for _, pair := range s.connected {
		return voicewire.Claim{
			Version: voicewire.Version, Binding: s.state.Active.Binding, Observation: s.state.Active.Observation, Core: pair.command.Core,
		}, true
	}
	return voicewire.Claim{}, false
}

func fetchEndCommand(ctx context.Context, client *http.Client, claim voicewire.Claim) (voicewire.EndCommand, bool) {
	var command voicewire.EndCommand
	if !fetchVoiceCommand(ctx, client, claim, voicewire.EndClaimPath, &command) || !command.Valid() ||
		command.Observation != claim.Observation || command.Core != claim.Core {
		return voicewire.EndCommand{}, false
	}
	return command, true
}

func (s *deliverySpool) eligibleEnd(command voicewire.EndCommand, now time.Time) bool {
	if !command.Valid() || !s.eligibleLivePair(command.BridgeCommand, now) {
		return false
	}
	for _, prior := range s.state.TransferDispatches {
		if prior.Command.Attempt == command.Attempt {
			return false
		}
	}
	return true
}

func (s *deliverySpool) eligibleLivePair(command voicewire.BridgeCommand, now time.Time) bool {
	if !command.Valid() || s.state.Active == nil || s.state.Active.Observation != command.Observation ||
		!command.Deadline.After(now) {
		return false
	}
	pair := s.connected[command.Attempt]
	return pair.deadline.After(now) && pair.command.Observation == command.Observation && pair.command.Core == command.Core &&
		pair.command.Caller == command.Caller && pair.command.Station == command.Station &&
		pair.command.Transfer == command.Transfer
}

func (s *deliverySpool) dispatchEnd(command voicewire.EndCommand, now time.Time, write func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.eligibleEnd(command, now) {
		return nil
	}
	next := s.state
	next.EndDispatches = make([]endDispatch, 0, len(next.EndDispatches)+1)
	for _, dispatch := range s.state.EndDispatches {
		prior := dispatch.Command
		if prior.Request == command.Request || prior.Attempt == command.Attempt {
			return nil
		}
		if prior.Deadline.Add(time.Minute).After(now) {
			next.EndDispatches = append(next.EndDispatches, dispatch)
		}
	}
	if len(next.EndDispatches) >= maxEndDispatches {
		return s.markPressure(now)
	}
	next.EndDispatches = append(next.EndDispatches, endDispatch{Command: command, At: now.UTC().Truncate(time.Microsecond)})
	if err := s.persist(next); err != nil {
		return err
	}
	if s.eligibleEnd(command, time.Now()) {
		// A partially written command can have ended the call. A socket
		// reply is diagnostic and cannot authorize another dispatch.
		_ = write()
	}
	return nil
}

func (s *deliverySpool) executeEnd(ctx context.Context, command voicewire.EndCommand, password string) error {
	s.mu.Lock()
	eligible := s.eligibleEnd(command, time.Now())
	s.mu.Unlock()
	if !eligible {
		return nil
	}
	return withSwitchPair(ctx, password, command.BridgeCommand, func(ctx context.Context, conn net.Conn, reader *bufio.Reader) error {
		if !verifySwitchPeers(conn, reader, command.BridgeCommand) {
			return nil
		}
		return writeSwitchEffect(ctx, conn, reader, endEffect(command),
			func(write func() error) error { return s.dispatchEnd(command, time.Now(), write) })
	})
}

// Transfer only the caller. The station exits the bridge and the private
// dialplan bounds the remaining call independently of the observer.
func endEffect(command voicewire.EndCommand) string {
	if command.Survey {
		return "uuid_transfer " + command.Caller + " 9358 XML poutine-survey"
	}
	return "uuid_kill " + command.Caller + " NORMAL_CLEARING"
}

func verifySwitchPeers(conn net.Conn, reader *bufio.Reader, pair voicewire.BridgeCommand) bool {
	if !pair.Valid() {
		return false
	}
	peer, err := boundedESLAPI(conn, reader, "uuid_getvar "+pair.Caller+" bridge_uuid")
	if err != nil || peer != pair.Station {
		return false
	}
	peer, err = boundedESLAPI(conn, reader, "uuid_getvar "+pair.Station+" bridge_uuid")
	return err == nil && peer == pair.Caller
}
