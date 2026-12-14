package stationrelay

import (
	"context"
	"errors"
	"net"
	"os"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const (
	custodyStationKind   = "station_terminal"
	custodyRecipientKind = "recipient_terminal"
	custodyRecipientMark = "v2-callback-recipient"
	custodyCaptureTail   = 20 * time.Second
)

// TerminalCustodyReceipt carries one captured terminal from the exact pair.
// A receipt by itself does not assert completeness or the absence of a bridge.
type TerminalCustodyReceipt struct {
	Park      ParkCheckpoint `json:"park"`
	Recipient string         `json:"recipient"`
	Kind      string         `json:"kind"`
	Terminal  Fact           `json:"terminal"`
}

// CaptureTerminalCustody observes one admission-only fixture on the current
// switch boot. The caller establishes the journal connection before invoking
// Capture and publishes ready only when that connection is still usable.
// anchor supplies an independently authenticated Park observation. bound is
// called after the exact anchor matches the live native commitment. emit waits
// for the journal to durably store each exact terminal before returning.
func CaptureTerminalCustody(ctx context.Context, scope Scope, password, recipient string, ready func(),
	anchor func(context.Context) (ParkCheckpoint, error), bound func(), emit func(context.Context, TerminalCustodyReceipt) error) error {
	if os.Geteuid() != relayUID {
		return errors.New("station terminal custody requires its service identity")
	}
	return captureTerminalCustody(ctx, scope, password, recipient, ready, anchor, bound, emit, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	})
}

func captureTerminalCustody(parent context.Context, scope Scope, password, recipient string, ready func(),
	anchor func(context.Context) (ParkCheckpoint, error), bound func(), emit func(context.Context, TerminalCustodyReceipt) error, dial nativeDial) error {
	startedAt := time.Now()
	setupRemaining := scope.Deadline.Sub(startedAt)
	if !scope.Valid() || !validHex(password) || !voicewire.IsUUID(recipient) || recipient == scope.Attempt ||
		startedAt.Before(scope.IssuedAt) || setupRemaining <= 0 || setupRemaining > time.Minute ||
		ready == nil || anchor == nil || bound == nil || emit == nil {
		return errors.New("invalid station terminal custody scope or cutoff")
	}
	setup, stopSetup := context.WithDeadline(parent, startedAt.Add(setupRemaining))
	defer stopSetup()
	capture, stopCapture := context.WithDeadline(parent, startedAt.Add(setupRemaining+custodyCaptureTail))
	defer stopCapture()
	source := nativeSource{scope: scope, password: password, dial: dial}
	conn, reader, err := source.subscribePark(setup)
	if err != nil {
		return err
	}
	defer conn.Close()
	closeCapture := context.AfterFunc(capture, func() { _ = conn.Close() })
	defer closeCapture()
	if setup.Err() != nil || !scope.Deadline.After(time.Now()) {
		return errors.New("station terminal custody cutoff closed before subscription")
	}
	ready()
	state := terminalCustodyState{
		station: stationWitness{scope: scope, bridged: make(map[string]bool)}, recipient: recipient,
	}
	decode := func(body []byte) (nativeEvent, error) { return decodeNativeEventFields(body, true) }
	for range eventLimit {
		readContext := setup
		if state.recipientPark > 0 {
			readContext = capture
		}
		event, err := readNativeEvent(readContext, conn, reader, scope.Core, decode)
		if err != nil {
			return err
		}
		receipt, err := state.observe(event)
		if err != nil {
			return err
		}
		if state.park == (ParkCheckpoint{}) && state.station.park.Sequence > 0 {
			if state.station.commitSequence == 0 || state.station.answerSequence == 0 {
				return errors.New("station terminal custody saw Park without the exact native Answer")
			}
			checkpoint, err := anchor(setup)
			if err != nil || !state.matchesAnchor(checkpoint) || setup.Err() != nil || !scope.Deadline.After(time.Now()) {
				return errors.New("station terminal custody could not bind the exact independent Park")
			}
			status, err := source.status(setup)
			if err != nil || !state.station.confirmPark(status) || setup.Err() != nil || !scope.Deadline.After(time.Now()) {
				return errors.New("station terminal custody could not confirm the bound Park is live")
			}
			state.park = checkpoint
			bound()
		}
		if receipt.Terminal.Sequence == 0 {
			continue
		}
		if capture.Err() != nil || emit(capture, receipt) != nil || capture.Err() != nil {
			return errors.New("station terminal custody durable append was unconfirmed")
		}
		if state.station.terminal.Sequence > 0 && state.recipientTerminal.Sequence > 0 {
			return nil
		}
	}
	return errors.New("station terminal custody exceeded its native event budget")
}

type terminalCustodyState struct {
	station           stationWitness
	park              ParkCheckpoint
	recipient         string
	recipientAnswer   int64
	recipientPark     int64
	recipientTerminal Fact
}

func (state *terminalCustodyState) matchesAnchor(anchor ParkCheckpoint) bool {
	scope := state.station.scope
	return anchor.Tenant == scope.Tenant && anchor.Attempt == scope.Attempt && anchor.Runtime == scope.Runtime &&
		anchor.Core == scope.Core && anchor.Generation == scope.Generation && anchor.Park == state.station.park &&
		anchor.CommitAt == state.station.commitAt && anchor.Park.Leg != state.recipient
}

func (state *terminalCustodyState) observe(event nativeEvent) (TerminalCustodyReceipt, error) {
	leg := event["Unique-ID"]
	if event["Event-Name"] == "CHANNEL_BRIDGE" {
		for _, field := range []string{"Unique-ID", "Bridge-A-Unique-ID", "Bridge-B-Unique-ID", "Other-Leg-Unique-ID"} {
			if event[field] == state.recipient {
				return TerminalCustodyReceipt{}, errors.New("station terminal custody observed a bridge touching the prepared recipient")
			}
		}
	}
	if leg == state.recipient || event["variable_poutine_callback_attempt"] == state.station.scope.Attempt &&
		event["variable_poutine_voice_observer"] == custodyRecipientMark {
		return state.observeRecipient(event)
	}
	priorTerminal := state.station.terminal.Sequence
	if priorTerminal != 0 && leg == state.station.leg && event["Event-Name"] == "CHANNEL_HANGUP_COMPLETE" {
		return TerminalCustodyReceipt{}, errors.New("station terminal custody saw a repeated station terminal")
	}
	if err := state.station.add(event); err != nil {
		return TerminalCustodyReceipt{}, err
	}
	if state.station.terminal.Sequence == 0 || priorTerminal == state.station.terminal.Sequence {
		return TerminalCustodyReceipt{}, nil
	}
	if state.recipientPark == 0 || state.station.terminal.Sequence <= state.recipientPark ||
		state.station.terminal.Sequence == state.recipientTerminal.Sequence {
		return TerminalCustodyReceipt{}, errors.New("station terminal custody saw an invalid or repeated station terminal")
	}
	return state.receipt(custodyStationKind, state.station.terminal), nil
}

func (state *terminalCustodyState) observeRecipient(event nativeEvent) (TerminalCustodyReceipt, error) {
	if state.park == (ParkCheckpoint{}) || event["Unique-ID"] != state.recipient || event["Call-Direction"] != "outbound" ||
		event["variable_poutine_callback_attempt"] != state.station.scope.Attempt ||
		event["variable_poutine_voice_observer"] != custodyRecipientMark || event["variable_poutine_station_attempt"] != "" ||
		event["Poutine-Station-Attempt"] != "" {
		return TerminalCustodyReceipt{}, errors.New("station terminal custody observed conflicting prepared recipient identity")
	}
	sequence, ok := nativeInteger(event["Event-Sequence"])
	if !ok || sequence <= state.park.Park.Sequence {
		return TerminalCustodyReceipt{}, errors.New("station terminal custody recipient event did not follow the station Park")
	}
	switch event["Event-Name"] {
	case "CHANNEL_ANSWER":
		if event["Answer-State"] != "answered" || state.recipientAnswer != 0 || !state.station.scope.Deadline.After(time.Now()) {
			return TerminalCustodyReceipt{}, errors.New("station terminal custody saw an unqualified recipient Answer")
		}
		state.recipientAnswer = sequence
	case "CHANNEL_PARK":
		if event["Answer-State"] != "answered" || state.recipientAnswer == 0 || sequence <= state.recipientAnswer ||
			state.recipientPark != 0 || !state.station.scope.Deadline.After(time.Now()) {
			return TerminalCustodyReceipt{}, errors.New("station terminal custody saw an unqualified recipient Park")
		}
		state.recipientPark = sequence
	case "CHANNEL_HANGUP_COMPLETE":
		at, ok := nativeTime(event["Event-Date-Timestamp"])
		if !ok || at.Before(state.station.scope.IssuedAt) || at.After(time.Now()) || event["Hangup-Cause"] == "" ||
			state.recipientPark == 0 || sequence <= state.recipientPark || state.recipientTerminal.Sequence != 0 ||
			sequence == state.station.terminal.Sequence {
			return TerminalCustodyReceipt{}, errors.New("station terminal custody saw an unqualified recipient terminal")
		}
		state.recipientTerminal = Fact{Leg: state.recipient, Sequence: sequence, RawAt: at}
		return state.receipt(custodyRecipientKind, state.recipientTerminal), nil
	default:
		return TerminalCustodyReceipt{}, errors.New("station terminal custody saw an unexpected prepared recipient event")
	}
	return TerminalCustodyReceipt{}, nil
}

func (state *terminalCustodyState) receipt(kind string, terminal Fact) TerminalCustodyReceipt {
	return TerminalCustodyReceipt{Park: state.park, Recipient: state.recipient, Kind: kind, Terminal: terminal}
}
