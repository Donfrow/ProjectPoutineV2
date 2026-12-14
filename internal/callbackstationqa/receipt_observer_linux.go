//go:build linux && amd64 && callbackstationqa

package callbackstationqa

import (
	"context"
	"errors"
	"time"

	"projectpoutinev2/internal/callbackreceipt"
)

const (
	receiptObserverSubscribe = "event json CHANNEL_ANSWER CHANNEL_PARK CHANNEL_BRIDGE CHANNEL_HANGUP_COMPLETE"
	receiptObserverLimit     = 35 * time.Second
)

// ReceiptObserver uses a separate, subscribe-only QA ESL connection. The
// coordinator supplies the durable exact Scope and keeps switch control.
type ReceiptObserver struct {
	watch   *Native
	scope   callbackreceipt.Scope
	started bool
}

// OpenReceiptObserver returns after the subscription is acknowledged. It
// reads the ESL password only. No station signing key or command is needed.
func OpenReceiptObserver(ctx context.Context, scope callbackreceipt.Scope) (*ReceiptObserver, error) {
	if !scope.Valid() {
		return nil, errors.New("callback receipt observer scope is invalid")
	}
	password, err := readConfig("transfer-qa-credential", 64)
	if err != nil || !isLowerHex(password, 64) {
		return nil, errors.New("callback receipt observer ESL credential is invalid")
	}
	setup, cancel := context.WithTimeout(ctx, nativeAPITimeout)
	defer cancel()
	conn, reader, err := connect(setup, password)
	if err != nil {
		return nil, err
	}
	if err := command(conn, reader, receiptObserverSubscribe); err != nil || setup.Err() != nil {
		_ = conn.Close()
		return nil, errors.New("callback receipt observer native subscription failed")
	}
	return &ReceiptObserver{watch: &Native{watch: conn, reader: reader, boot: scope.SwitchCore}, scope: scope}, nil
}

func (observer *ReceiptObserver) Close() error { return observer.watch.Close() }

// Capture emits the bridge as soon as its exact sequence and sampled UTC are
// proved, then emits both terminal facts. The receiver of each emission owns
// durable append and must return its error before capture can proceed.
func (observer *ReceiptObserver) Capture(ctx context.Context, emit func(callbackreceipt.Receipt) error) error {
	if observer.started || emit == nil {
		return errors.New("callback receipt observer capture is unavailable")
	}
	observer.started = true
	ctx, cancel := context.WithTimeout(ctx, receiptObserverLimit)
	defer cancel()
	scope := observer.scope
	state := receiptObservation{
		scope: scope,
		pair: BridgeScope{Generation: scope.AdapterBoot, Attempt: scope.Attempt, Station: scope.Station,
			Recipient: scope.Recipient, Deadline: scope.Deadline},
	}
	for range nativeEventLimit {
		event, err := observer.watch.nextEvent(ctx)
		if err != nil {
			return err
		}
		if !event.involves(state.pair) {
			continue
		}
		if err := state.observe(event); err != nil {
			return err
		}
		if err := state.emitReady(emit); err != nil {
			return err
		}
		if state.terminals[0].emitted && state.terminals[1].emitted {
			return nil
		}
	}
	return errors.New("callback receipt observer exceeded its native event budget")
}

type observedTerminal struct {
	receipt callbackreceipt.Receipt
	emitted bool
}

type receiptObservation struct {
	scope          callbackreceipt.Scope
	pair           BridgeScope
	answer, park   int64
	bridge         *nativeEvent
	bridgeSequence uint64
	terminals      [2]observedTerminal
}

func (state *receiptObservation) observe(event nativeEvent) error {
	if event.Boot != state.scope.SwitchCore {
		return errors.New("callback receipt observer native boot changed")
	}
	switch event.Name {
	case "CHANNEL_ANSWER", "CHANNEL_PARK":
		return state.observePark(event)
	case "CHANNEL_BRIDGE":
		if state.bridge != nil {
			return errors.New("callback receipt observer saw a repeated protected bridge")
		}
		state.bridge = &event
		return nil
	case "CHANNEL_HANGUP_COMPLETE":
		return state.observeTerminal(event)
	default:
		return errors.New("callback receipt observer saw an unexpected correlated event")
	}
}

func (state *receiptObservation) observePark(event nativeEvent) error {
	sequence, err := parsePositive(event.Sequence)
	if err != nil {
		return errors.New("callback receipt observer park sequence is invalid")
	}
	// The trusted Scope already contains the earlier Agent Park proof. An
	// observer can see a copy of it, but a later Agent Park is a scope change.
	if event.Channel == state.scope.Station && event.Context == nativeContext && event.Answer == "answered" &&
		event.matches(state.scope.AdapterBoot, state.scope.Attempt) {
		stationPark := int64(state.scope.ParkSequence)
		if event.Name == "CHANNEL_ANSWER" && sequence < stationPark || event.Name == "CHANNEL_PARK" && sequence == stationPark {
			return nil
		}
	}
	if !event.recipient(state.pair) || sequence <= int64(state.scope.ParkSequence) || state.bridgeSequence != 0 {
		return errors.New("callback receipt observer saw a mismatched protected Answer or Park")
	}
	destination := &state.answer
	if event.Name == "CHANNEL_PARK" {
		destination = &state.park
	}
	if *destination != 0 {
		return errors.New("callback receipt observer saw repeated recipient Answer or Park")
	}
	*destination = sequence
	return nil
}

func (state *receiptObservation) observeTerminal(event nativeEvent) error {
	fact, err := event.fact()
	if err != nil {
		return err
	}
	sequence := uint64(fact.Sequence)
	var slot int
	var kind string
	switch {
	case event.Channel == state.scope.Station && event.Context == nativeContext && event.matches(state.scope.AdapterBoot, state.scope.Attempt):
		slot, kind = 0, "station_terminal"
	case event.recipient(state.pair):
		slot, kind = 1, "recipient_terminal"
	default:
		return errors.New("callback receipt observer terminal did not identify an exact protected leg")
	}
	receipt := callbackreceipt.Receipt{Scope: state.scope, Kind: kind, Leg: event.Channel, Sequence: sequence, At: fact.At}
	if !receipt.Valid() || state.terminals[slot].receipt.Sequence != 0 || state.terminals[1-slot].receipt.Sequence == sequence {
		return errors.New("callback receipt observer saw an invalid or repeated exact terminal")
	}
	state.terminals[slot].receipt = receipt
	return nil
}

func (state *receiptObservation) emitReady(emit func(callbackreceipt.Receipt) error) error {
	if state.bridge == nil || state.answer == 0 || state.park == 0 {
		return nil
	}
	if state.park <= state.answer {
		return errors.New("callback receipt observer recipient Park did not follow Answer")
	}
	if state.bridgeSequence == 0 {
		fact, err := state.bridge.bridgeFact(state.pair, state.park, state.scope.ParkAt)
		if err != nil {
			return err
		}
		receipt := callbackreceipt.Receipt{Scope: state.scope, Kind: "bridge", Leg: state.scope.Station,
			Peer: state.scope.Recipient, Sequence: uint64(fact.Sequence), At: fact.At}
		if !receipt.Valid() {
			return errors.New("callback receipt observer bridge did not qualify")
		}
		if err := emit(receipt); err != nil {
			return err
		}
		state.bridgeSequence = receipt.Sequence
	}
	for index := range state.terminals {
		terminal := &state.terminals[index]
		if terminal.emitted || terminal.receipt.Sequence == 0 {
			continue
		}
		// Both terminal events may have a cached UTC older than the sampled
		// bridge commit. The authenticated native sequence proves their order.
		if terminal.receipt.Sequence <= state.bridgeSequence {
			return errors.New("callback receipt observer terminal did not follow native bridge")
		}
		if err := emit(terminal.receipt); err != nil {
			return err
		}
		terminal.emitted = true
	}
	return nil
}

// VerifyJoinedPairGone is a disposable read-only inventory check. It supplies
// no native receipt or authority to settle an absent call.
func (n *Native) VerifyJoinedPairGone(ctx context.Context, scope BridgeScope) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		count, err := n.joinedPairCount(ctx, scope)
		if err != nil {
			return err
		}
		if count == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("exact joined channels were still present in native inventory")
		case <-ticker.C:
		}
	}
}

// VerifyJoinedPairPresent confirms that teardown still lies ahead after the
// fixture has stopped both event witnesses. It does not subscribe to events.
func (n *Native) VerifyJoinedPairPresent(ctx context.Context, scope BridgeScope) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	count, err := n.joinedPairCount(ctx, scope)
	if err != nil {
		return err
	}
	if count != 2 {
		return errors.New("both exact native channels must exist after closing the receipt witnesses")
	}
	return nil
}

func (n *Native) joinedPairCount(ctx context.Context, scope BridgeScope) (int, error) {
	if !n.liveScope(scope) || n.joined.committed.Sequence == 0 {
		return 0, errors.New("native inventory lacks an exact committed pair")
	}
	boot, err := n.api(ctx, "global_getvar core_uuid")
	if err != nil || boot != n.boot {
		return 0, errors.New("native inventory could not confirm the original switch boot")
	}
	count := 0
	for _, channel := range []string{scope.Station, scope.Recipient} {
		exists, err := n.api(ctx, "uuid_exists "+channel)
		if err != nil || exists != "true" && exists != "false" {
			return 0, errors.New("native inventory could not read an exact joined channel")
		}
		if exists == "true" {
			count++
		}
	}
	boot, err = n.api(ctx, "global_getvar core_uuid")
	if err != nil || boot != n.boot {
		return 0, errors.New("native inventory did not retain the original switch boot")
	}
	return count, nil
}
