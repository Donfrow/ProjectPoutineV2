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
	kind, core, observation, transfer string
	deadline, nativeDeadline          time.Time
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
		for _, leg := range []string{event.LegID, event.PeerID} {
			// A delayed unbridge from the old pair cannot invalidate the
			// independently proven caller park for the destination visit.
			if s.parked[leg].transfer == "" {
				delete(s.parked, leg)
			}
		}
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
			matchesTransferPark(command, caller) &&
			!event.At.Before(dispatch.At) && !event.At.After(command.Deadline) {
			callerDeadline := caller.deadline.Add(voicewire.MediaLimit - voicewire.ParkLimit)
			if caller.transfer != "" {
				callerDeadline = caller.nativeDeadline
			}
			if command.NativeDeadline != nil {
				callerDeadline = minTimeLimit(callerDeadline, *command.NativeDeadline)
			}
			deadline := minTimeLimit(callerDeadline, station.deadline.Add(voicewire.MediaLimit-voicewire.StationParkLimit))
			return connectedPair{command: command, deadline: deadline.Add(-time.Second), provenAt: event.At}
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
		matchesTransferPark(command, caller) &&
		caller.deadline.Add(-time.Second).After(now) && station.deadline.Add(-time.Second).After(now)
}

func matchesTransferPark(command voicewire.BridgeCommand, caller parkedLeg) bool {
	return command.Transfer == caller.transfer && (caller.transfer == "" ||
		(command.NativeDeadline != nil && !command.NativeDeadline.After(caller.nativeDeadline)))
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
		if prior.Attempt == command.Attempt || prior.Station == command.Station ||
			(prior.Caller == command.Caller && (command.Transfer == "" || prior.Transfer != "")) {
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
	if !claim.Valid() {
		return false
	}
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

func (s *deliverySpool) commandWorker(ctx context.Context, client *http.Client, password string, mediaEnabled bool) error {
	positions := make(announcements)
	defer func() { positions.retire(time.Now().Add(time.Hour)) }()
	var recorder nativeRecorder
	defer func() { recorder.stop(context.Background(), client, password, false) }()
	if mediaEnabled {
		monitorCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); s.monitorWorker(monitorCtx, client, password) }()
		defer func() { cancel(); <-done }()
	}
	ticker := time.NewTicker(bridgeDispatchPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			positions.retire(time.Now())
			if err := s.expireWorkflowMenus(time.Now()); err != nil {
				return err
			}
			if err := s.sendVoicemail(ctx, client, time.Now()); err != nil {
				return err
			}
			if claim, ready := s.workflowClaim(time.Now()); ready {
				if command, claimed := fetchWorkflowCommand(ctx, client, claim); claimed {
					positions.interrupt(ctx, password, command.Caller)
					if err := s.workflowEffect(ctx, command, password); err != nil {
						return err
					}
				}
			}
			if !mediaEnabled {
				continue
			}
			recorder.poll(ctx, s, client, password)
			if claim, ready := s.endClaim(time.Now()); ready {
				if command, claimed := fetchEndCommand(ctx, client, claim); claimed {
					finalize, stopped := recorder.beforeChange(ctx, client, password, command.BridgeCommand)
					// A failed recording stop must not carry audio into a survey.
					if !stopped {
						command.Survey = false
					}
					err := s.executeEnd(ctx, command, password)
					finalize()
					if err != nil {
						return err
					}
				}
				if command, claimed := fetchHoldCommand(ctx, client, claim); claimed {
					if err := s.holdEffect(ctx, command, password); err != nil {
						return err
					}
				}
				if command, claimed := fetchTransferCommand(ctx, client, claim); claimed {
					finalize, stopped := recorder.beforeChange(ctx, client, password, command.BridgeCommand)
					if !stopped {
						finalize()
						continue
					}
					err := s.transferEffect(ctx, command, password)
					finalize()
					if err != nil {
						return err
					}
				}
			}
			claim, ready := s.bridgeClaim(time.Now())
			if !ready {
				positions.play(ctx, s, client, password)
				continue
			}
			if command, ready := fetchBridgeCommand(ctx, client, claim); ready {
				positions.interrupt(ctx, password, command.Caller)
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
	return withSwitchControl(ctx, password, command.Deadline, func(ctx context.Context, conn net.Conn, reader *bufio.Reader) error {
		callerMarker := eslAdmissionID
		if command.Transfer != "" {
			callerMarker = eslTransferID
		}
		if !verifySwitchCore(conn, reader, command.Core) ||
			!verifySwitchLeg(conn, reader, command.Caller, callerMarker) ||
			!verifySwitchLeg(conn, reader, command.Station, eslStationID) {
			return nil
		}
		return run(ctx, conn, reader)
	})
}

func withSwitchControl(ctx context.Context, password string, commandDeadline time.Time,
	run func(context.Context, net.Conn, *bufio.Reader) error,
) error {
	return withSwitchControlUntil(ctx, password, minTimeLimit(commandDeadline, time.Now().Add(time.Second)), run)
}

func withSwitchControlUntil(ctx context.Context, password string, commandDeadline time.Time,
	run func(context.Context, net.Conn, *bufio.Reader) error,
) error {
	ctx, cancel := context.WithDeadline(ctx, commandDeadline)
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

// The command socket is independent of the subscription. Even a valid leg
// marker cannot prove that the switch did not restart between the two.
func verifySwitchCore(conn net.Conn, reader *bufio.Reader, expected string) bool {
	if !eslUUID(expected) {
		return false
	}
	core, err := boundedESLAPI(conn, reader, "global_getvar core_uuid")
	return err == nil && core == expected
}

func verifySwitchLeg(conn net.Conn, reader *bufio.Reader, leg, marker string) bool {
	if !eslUUID(leg) || (marker != eslStationID && marker != eslAdmissionID && marker != eslTransferID && marker != "v2-voicemail-return") {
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
