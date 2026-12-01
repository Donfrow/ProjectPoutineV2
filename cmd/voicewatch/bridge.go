package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	maxBridgeDispatches  = 128
	bridgeDispatchPeriod = 250 * time.Millisecond
)

type parkedLeg struct {
	kind, core, observation string
	deadline                time.Time
}

type bridgeDispatch struct {
	Command voicewire.BridgeCommand `json:"command"`
	At      time.Time               `json:"at"`
}

func (s *deliverySpool) observeLeg(event observationEvent, now time.Time) {
	for id, leg := range s.parked {
		if !leg.deadline.After(now) || leg.observation != s.state.Active.Observation {
			delete(s.parked, id)
		}
	}
	switch event.Kind {
	case "hangup", "station_end":
		delete(s.parked, event.LegID)
	case "unbridged":
		delete(s.parked, event.LegID)
		delete(s.parked, event.PeerID)
	case "park", "station":
		limit := voicewire.ParkLimit
		if event.Kind == "station" {
			limit = voicewire.StationParkLimit
		}
		if _, seen := s.parked[event.LegID]; !seen && len(s.parked) < 64 && event.At.Add(limit).After(now) {
			s.parked[event.LegID] = parkedLeg{kind: event.Kind, core: event.CoreID,
				observation: s.state.Active.Observation, deadline: event.At.Add(limit)}
		}
	}
}

func (s *deliverySpool) provenBridge(event observationEvent) connectedPair {
	caller, station := s.parked[event.LegID], s.parked[event.PeerID]
	if caller.kind != "park" || station.kind != "station" {
		return connectedPair{}
	}
	for _, dispatch := range s.state.Dispatches {
		command := dispatch.Command
		if command.Observation == s.state.Active.Observation && command.Core == event.CoreID &&
			command.Caller == event.LegID && command.Station == event.PeerID &&
			!event.At.Before(dispatch.At) && !event.At.After(command.Deadline) {
			return connectedPair{command: command, deadline: minTimeLimit(
				caller.deadline.Add(voicewire.MediaLimit-voicewire.ParkLimit),
				station.deadline.Add(voicewire.MediaLimit-voicewire.StationParkLimit),
			).Add(-time.Second)}
		}
	}
	return connectedPair{}
}

func (s *deliverySpool) bridgeClaim(now time.Time) (voicewire.Claim, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Active == nil {
		return voicewire.Claim{}, false
	}
	var caller, station string
	for _, leg := range s.parked {
		if leg.observation != s.state.Active.Observation || !leg.deadline.After(now) {
			continue
		}
		switch leg.kind {
		case "park":
			caller = leg.core
		case "station":
			station = leg.core
		}
	}
	if caller == "" || caller != station {
		return voicewire.Claim{}, false
	}
	return voicewire.Claim{
		Version: voicewire.Version, Binding: s.state.Active.Binding, Observation: s.state.Active.Observation, Core: caller,
	}, true
}

func (s *deliverySpool) eligibleBridge(command voicewire.BridgeCommand, now time.Time) bool {
	if !command.Valid() || s.state.Active == nil || s.state.Active.Observation != command.Observation ||
		!command.Deadline.After(now) {
		return false
	}
	caller, station := s.parked[command.Caller], s.parked[command.Station]
	return caller.kind == "park" && station.kind == "station" && caller.core == command.Core && station.core == command.Core &&
		caller.observation == command.Observation && station.observation == command.Observation &&
		caller.deadline.Add(-time.Second).After(now) && station.deadline.Add(-time.Second).After(now)
}

// dispatchBridge shares the observation lock with capture and retirement.
// The command is recorded before the first possible write. A lost reply,
// process death or failed write cannot turn this dispatch into a retry.
func (s *deliverySpool) dispatchBridge(command voicewire.BridgeCommand, now time.Time, write func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.eligibleBridge(command, now) {
		return nil
	}
	next := s.state
	next.Dispatches = make([]bridgeDispatch, 0, len(next.Dispatches)+1)
	for _, dispatch := range s.state.Dispatches {
		prior := dispatch.Command
		if prior.Attempt == command.Attempt || prior.Caller == command.Caller || prior.Station == command.Station {
			return nil
		}
		if prior.Deadline.Add(time.Minute).After(now) {
			next.Dispatches = append(next.Dispatches, dispatch)
		}
	}
	if len(next.Dispatches) >= maxBridgeDispatches {
		return s.markPressure(now)
	}
	next.Dispatches = append(next.Dispatches, bridgeDispatch{Command: command, At: now.UTC().Truncate(time.Microsecond)})
	if err := s.persist(next); err != nil {
		return err
	}
	if s.eligibleBridge(command, time.Now()) {
		// A partial write has the same unknown outcome as a lost reply.
		// Only a matching event records the positive result.
		_ = write()
	}
	return nil
}

func fetchBridgeCommand(ctx context.Context, client *http.Client, claim voicewire.Claim) (voicewire.BridgeCommand, bool) {
	var command voicewire.BridgeCommand
	if !fetchVoiceCommand(ctx, client, claim, voicewire.ClaimPath, &command) || !command.Valid() ||
		command.Observation != claim.Observation || command.Core != claim.Core {
		return voicewire.BridgeCommand{}, false
	}
	return command, true
}

func fetchVoiceCommand(ctx context.Context, client *http.Client, claim voicewire.Claim, path string, command any) bool {
	payload, err := json.Marshal(claim)
	if err != nil {
		return false
	}
	endpoint := "https://" + net.JoinHostPort(voicewire.ServerName, deliveryPort) + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return false
	}
	const maxCommandBytes = 1024
	body, err := io.ReadAll(io.LimitReader(response.Body, maxCommandBytes+1))
	return err == nil && len(body) <= maxCommandBytes && wirejson.Decode(body, command)
}

func (s *deliverySpool) commandWorker(ctx context.Context, client *http.Client, password string) error {
	ticker := time.NewTicker(bridgeDispatchPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if claim, ready := s.endClaim(time.Now()); ready {
				if command, claimed := fetchEndCommand(ctx, client, claim); claimed {
					if err := s.executeEnd(ctx, command, password); err != nil {
						return err
					}
				}
			}
			claim, ready := s.bridgeClaim(time.Now())
			if !ready {
				continue
			}
			if command, ready := fetchBridgeCommand(ctx, client, claim); ready {
				if err := s.executeBridge(ctx, command, password); err != nil {
					return err
				}
			}
		}
	}
}

func (s *deliverySpool) executeBridge(ctx context.Context, command voicewire.BridgeCommand, password string) error {
	return withSwitchPair(ctx, password, command, func(ctx context.Context, conn net.Conn, reader *bufio.Reader) error {
		return writeSwitchEffect(ctx, conn, reader, "uuid_bridge "+command.Caller+" "+command.Station,
			func(write func() error) error { return s.dispatchBridge(command, time.Now(), write) })
	})
}

func withSwitchPair(ctx context.Context, password string, command voicewire.BridgeCommand,
	run func(context.Context, net.Conn, *bufio.Reader) error,
) error {
	if !command.Valid() {
		return nil
	}
	ctx, cancel := context.WithDeadline(ctx, minTimeLimit(command.Deadline, time.Now().Add(time.Second)))
	defer cancel()
	dial := net.Dialer{}
	conn, err := dial.DialContext(ctx, "tcp4", eslAddress)
	if err != nil {
		return nil
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if conn.SetDeadline(deadline) != nil {
		return nil
	}
	reader := bufio.NewReaderSize(conn, eslMaxLine)
	challenge, err := readESLFrame(reader)
	if err != nil || challenge.contentType != "auth/request" || len(challenge.body) != 0 {
		return nil
	}
	if eslCommand(conn, reader, "auth "+password+"\n\n") != nil {
		return nil
	}
	if !verifySwitchLeg(conn, reader, command.Caller, eslAdmissionID) ||
		!verifySwitchLeg(conn, reader, command.Station, eslStationID) {
		return nil
	}
	return run(ctx, conn, reader)
}

func writeSwitchEffect(ctx context.Context, conn net.Conn, reader *bufio.Reader, command string,
	dispatch func(func() error) error,
) error {
	deadline, _ := ctx.Deadline()
	written := false
	err := dispatch(func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := conn.SetWriteDeadline(minTimeLimit(deadline, time.Now().Add(100*time.Millisecond))); err != nil {
			return err
		}
		_, err := io.WriteString(conn, "api "+command+"\n\n")
		written = err == nil
		return err
	})
	if err == nil && written {
		// Do not close the command connection ahead of the switch reading it.
		// A missing or successful response has no effect on the durable result.
		_, _ = readESLFrame(reader)
	}
	return err
}

func verifySwitchLeg(conn net.Conn, reader *bufio.Reader, leg, marker string) bool {
	if !eslUUID(leg) || (marker != eslStationID && marker != eslAdmissionID) {
		return false
	}
	exists, err := boundedESLAPI(conn, reader, "uuid_exists "+leg)
	if err != nil || exists != "true" {
		return false
	}
	purpose, err := boundedESLAPI(conn, reader, "uuid_getvar "+leg+" poutine_voice_observer")
	return err == nil && purpose == marker
}

func boundedESLAPI(conn net.Conn, reader *bufio.Reader, command string) (string, error) {
	if _, err := io.WriteString(conn, "api "+command+"\n\n"); err != nil {
		return "", err
	}
	reply, err := readESLFrame(reader)
	if err != nil || reply.contentType != "api/response" || len(reply.body) > 128 {
		return "", errors.New("invalid ESL API response")
	}
	return strings.TrimSpace(string(reply.body)), nil
}

func minTimeLimit(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
