package stationrelay

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"sync/atomic"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const custodyBoundWindow = time.Second

// PhysicalBridgeAudit is a read-only copy of the already committed grant's
// identifying public facts. It carries no native write authority.
type PhysicalBridgeAudit struct {
	Attempt      string    `json:"attempt"`
	Station      string    `json:"station"`
	Recipient    string    `json:"recipient"`
	GrantID      string    `json:"grantId"`
	ExecuteUntil time.Time `json:"executeUntil"`
}

func (a PhysicalBridgeAudit) Matches(attempt, station, recipient string, originalDeadline time.Time) bool {
	return a.Attempt == attempt && a.Station == station && a.Recipient == recipient &&
		a.Station != a.Recipient && voicewire.IsUUID(a.GrantID) &&
		validSocketTime(a.ExecuteUntil) && !a.ExecuteUntil.After(originalDeadline)
}

type physicalBridgeObservation struct {
	audit     func(context.Context) (PhysicalBridgeAudit, error)
	confirmed func(PhysicalBridgeAudit, Fact)
	pickup    func(context.Context, PhysicalTerminalCustodyV6BridgeFact) error
	bindV6    func(context.Context, PhysicalTerminalCustodyV6BridgeFact) error
	emitV6    func(context.Context, TerminalCustodyReceipt, time.Time) error
}

type observedCustodyTerminal struct {
	receipt    TerminalCustodyReceipt
	observedAt time.Time
}

func (observation physicalBridgeObservation) verify(ctx context.Context, source nativeSource, state terminalCustodyState, recipientParkRaw time.Time,
	event nativeEvent) (PhysicalBridgeAudit, Fact, error) {
	audit, err := observation.audit(ctx)
	scope := source.scope
	sequence, seqOK := nativeInteger(event["Event-Sequence"])
	commit, commitOK := nativeTime(event["Poutine-Callback-Bridge-Commit-UTC-Usec"])
	if err != nil || !audit.Matches(scope.Attempt, state.park.Park.Leg, state.recipient, scope.Deadline) ||
		event["Core-UUID"] != scope.Core || event["Unique-ID"] != audit.Station || event["Bridge-A-Unique-ID"] != audit.Station ||
		event["Bridge-B-Unique-ID"] != audit.Recipient || event["Poutine-Callback-Bridge-Commit"] != scope.Attempt ||
		event["Poutine-Callback-Bridge-Grant"] != audit.GrantID ||
		!seqOK || sequence <= state.recipientPark || state.recipientPark == 0 ||
		state.station.terminal.Sequence != 0 || state.recipientTerminal.Sequence != 0 ||
		!commitOK || recipientParkRaw.IsZero() || commit.Before(recipientParkRaw) ||
		commit.Before(state.park.CommitAt) || !commit.Before(audit.ExecuteUntil) || commit.After(time.Now()) {
		return PhysicalBridgeAudit{}, Fact{}, errors.New("physical bridge event did not match the original protected pair and one live grant")
	}
	status, err := source.api(ctx, "poutine_callback_guard status "+scope.Attempt)
	if err != nil || status != "+OK bridge-committed" {
		return PhysicalBridgeAudit{}, Fact{}, errors.New("physical bridge event did not match independent native bridge status")
	}
	return audit, Fact{Leg: audit.Station, Sequence: sequence, RawAt: commit}, nil
}

const (
	custodyStationObservation   = 1
	custodyPairObservation      = 2
	custodyPairProofObservation = 3
)

// CaptureTerminalCustodyPark qualifies a live Park for physical custody. The
// caller connects the writer before capture and supplies independent committed
// Park evidence. bind must receive the writer's exact durable acknowledgment.
// report runs only after the same live native commitment has been rechecked.
func CaptureTerminalCustodyPark(ctx context.Context, scope Scope, password, recipient string, ready func(),
	anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report func(context.Context) error) error {
	if os.Geteuid() != relayUID {
		return errors.New("station physical custody requires its dedicated Unix identity")
	}
	return captureTerminalCustodyPark(ctx, scope, password, recipient, ready, anchor, bind, report, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	})
}

func captureTerminalCustodyPark(parent context.Context, scope Scope, password, recipient string, ready func(),
	anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report func(context.Context) error, dial nativeDial) error {
	return captureCustodyPark(parent, scope, password, recipient, scope.Deadline, ready, anchor, bind, report, nil, nil, dial)
}

// CaptureTerminalCustodyParkThenStation continues the original native stream
// after the live report has a durable acknowledgment. It emits just the exact
// original station terminal and never restarts capture.
func CaptureTerminalCustodyParkThenStation(ctx context.Context, scope Scope, password, recipient string, captureUntil time.Time,
	ready func(), anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report func(context.Context) error, observing func(context.Context), emit func(context.Context, TerminalCustodyReceipt) error) error {
	if os.Geteuid() != relayUID || !validSocketTime(captureUntil) || !scope.Deadline.Before(captureUntil) ||
		captureUntil.Sub(scope.Deadline) > 30*time.Second || observing == nil || emit == nil {
		return errors.New("station custody continuation requires its dedicated identity and a finite terminal cutoff")
	}
	return captureCustodyPark(ctx, scope, password, recipient, captureUntil, ready, anchor, bind, report, observing, emit,
		func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
		})
}

func captureCustodyPark(parent context.Context, scope Scope, password, recipient string, captureUntil time.Time, ready func(),
	anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report func(context.Context) error, observing func(context.Context), emit func(context.Context, TerminalCustodyReceipt) error, dial nativeDial) error {
	return captureCustodyParkMode(parent, scope, password, recipient, captureUntil, ready, anchor, bind, report, nil, observing,
		nil, nil, nil, emit, nil, dial)
}

// CaptureTerminalCustodyParkThenRecipient opens the prepared B observation
// only after prepareGrant has verified the first durable transfer and writer
// acknowledgment. observing then hands the grant to the separate actuator.
func CaptureTerminalCustodyParkThenRecipient(ctx context.Context, scope Scope, password, recipient string, captureUntil time.Time,
	ready func(), anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report, prepareGrant func(context.Context) error, observing func(context.Context), emit func(context.Context, TerminalCustodyReceipt) error) error {
	if os.Geteuid() != relayUID || !validSocketTime(captureUntil) || !scope.Deadline.Before(captureUntil) ||
		captureUntil.Sub(scope.Deadline) > 30*time.Second || prepareGrant == nil || observing == nil || emit == nil {
		return errors.New("recipient custody continuation requires its dedicated identity and finite window")
	}
	return captureCustodyParkMode(ctx, scope, password, recipient, captureUntil, ready, anchor, bind, report, prepareGrant, observing, nil, nil, nil, emit, nil,
		func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
		})
}

// CaptureTerminalCustodyParkThenRecipientWithProof keeps the original custody
// stream and publishes the exact admitted recipient Park before terminal slots.
func CaptureTerminalCustodyParkThenRecipientWithProof(ctx context.Context, scope Scope, password, recipient string, captureUntil time.Time,
	ready func(), anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report, prepareGrant func(context.Context) error, observing func(context.Context),
	proofSource func(context.Context) (RecipientAdmissionScope, voicewire.CallbackPhysicalTransferResponse, RecipientAdmissionReceipt, error),
	emitProof func(context.Context, RecipientAdmissionParkProof) error, emit func(context.Context, TerminalCustodyReceipt) error) error {
	return CaptureTerminalCustodyParkThenRecipientWithProofReport(ctx, scope, password, recipient, captureUntil, ready, anchor, bind,
		report, prepareGrant, observing, proofSource, emitProof, nil, emit)
}

// CaptureTerminalCustodyParkThenRecipientWithProofReport allows the original
// stream to hand off an acknowledged proof while the exact station is still
// parked. Reporter failures leave terminal custody available.
func CaptureTerminalCustodyParkThenRecipientWithProofReport(ctx context.Context, scope Scope, password, recipient string, captureUntil time.Time,
	ready func(), anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report, prepareGrant func(context.Context) error, observing func(context.Context),
	proofSource func(context.Context) (RecipientAdmissionScope, voicewire.CallbackPhysicalTransferResponse, RecipientAdmissionReceipt, error),
	emitProof func(context.Context, RecipientAdmissionParkProof) error, reportProof func(context.Context, RecipientAdmissionParkProof),
	emit func(context.Context, TerminalCustodyReceipt) error) error {
	if os.Geteuid() != relayUID || !validSocketTime(captureUntil) || !scope.Deadline.Before(captureUntil) ||
		captureUntil.Sub(scope.Deadline) > 30*time.Second || prepareGrant == nil || observing == nil ||
		proofSource == nil || emitProof == nil || emit == nil {
		return errors.New("recipient Park proof requires its dedicated identity and finite custody window")
	}
	return captureCustodyParkMode(ctx, scope, password, recipient, captureUntil, ready, anchor, bind, report, prepareGrant, observing,
		proofSource, emitProof, reportProof, emit, nil, func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
		})
}

// CaptureTerminalCustodyParkThenPhysicalBridge observes a separately
// authorized bridge without replacing the original custody subscription.
func CaptureTerminalCustodyParkThenPhysicalBridge(ctx context.Context, scope Scope, password, recipient string, captureUntil time.Time,
	ready func(), anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report, prepareGrant func(context.Context) error, observing func(context.Context),
	proofSource func(context.Context) (RecipientAdmissionScope, voicewire.CallbackPhysicalTransferResponse, RecipientAdmissionReceipt, error),
	emitProof func(context.Context, RecipientAdmissionParkProof) error, reportProof func(context.Context, RecipientAdmissionParkProof),
	emit func(context.Context, TerminalCustodyReceipt) error, audit func(context.Context) (PhysicalBridgeAudit, error),
	confirmed func(PhysicalBridgeAudit, Fact), pickup func(context.Context, PhysicalTerminalCustodyV6BridgeFact) error) error {
	if os.Geteuid() != relayUID || !validSocketTime(captureUntil) || !scope.Deadline.Before(captureUntil) ||
		captureUntil.Sub(scope.Deadline) > 30*time.Second || prepareGrant == nil || observing == nil ||
		proofSource == nil || emitProof == nil || reportProof == nil || emit == nil || audit == nil || confirmed == nil {
		return errors.New("physical bridge observation lacks its scoped relay provision")
	}
	bridge := &physicalBridgeObservation{audit: audit, confirmed: confirmed, pickup: pickup}
	return captureCustodyParkMode(ctx, scope, password, recipient, captureUntil, ready, anchor, bind, report, prepareGrant, observing,
		proofSource, emitProof, reportProof, emit, bridge, func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
		})
}

// CaptureTerminalCustodyParkThenPhysicalBridgeV6 uses the same original
// subscriber. Durable bridge/terminal acknowledgements run outside its reader.
func CaptureTerminalCustodyParkThenPhysicalBridgeV6(ctx context.Context, scope Scope, password, recipient string, captureUntil time.Time,
	ready func(), anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report, prepareGrant func(context.Context) error, observing func(context.Context),
	proofSource func(context.Context) (RecipientAdmissionScope, voicewire.CallbackPhysicalTransferResponse, RecipientAdmissionReceipt, error),
	emitProof func(context.Context, RecipientAdmissionParkProof) error, reportProof func(context.Context, RecipientAdmissionParkProof),
	audit func(context.Context) (PhysicalBridgeAudit, error), confirmed func(PhysicalBridgeAudit, Fact),
	pickup func(context.Context, PhysicalTerminalCustodyV6BridgeFact) error,
	bindV6 func(context.Context, PhysicalTerminalCustodyV6BridgeFact) error,
	emitV6 func(context.Context, TerminalCustodyReceipt, time.Time) error) error {
	if os.Geteuid() != relayUID || observing == nil || proofSource == nil || emitProof == nil || audit == nil ||
		confirmed == nil || bindV6 == nil || emitV6 == nil || !validSocketTime(captureUntil) ||
		!captureUntil.After(scope.Deadline) || captureUntil.Sub(scope.Deadline) > 30*time.Second {
		return errors.New("physical V6 bridge custody continuation is unavailable")
	}
	bridge := &physicalBridgeObservation{audit: audit, confirmed: confirmed, pickup: pickup, bindV6: bindV6, emitV6: emitV6}
	return captureCustodyParkMode(ctx, scope, password, recipient, captureUntil, ready, anchor, bind, report, prepareGrant, observing,
		proofSource, emitProof, reportProof, nil, bridge, func(ctx context.Context) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
		})
}

func captureCustodyParkMode(parent context.Context, scope Scope, password, recipient string, captureUntil time.Time, ready func(),
	anchor func(context.Context) (ParkCheckpoint, error), bind func(context.Context, ParkCheckpoint, time.Time) error,
	report, prepareGrant func(context.Context) error, observing func(context.Context),
	proofSource func(context.Context) (RecipientAdmissionScope, voicewire.CallbackPhysicalTransferResponse, RecipientAdmissionReceipt, error),
	emitProof func(context.Context, RecipientAdmissionParkProof) error, reportProof func(context.Context, RecipientAdmissionParkProof),
	emit func(context.Context, TerminalCustodyReceipt) error, bridge *physicalBridgeObservation, dial nativeDial) error {
	startedAt := time.Now()
	remaining := scope.Deadline.Sub(startedAt)
	if !scope.Valid() || !validHex(password) || !voicewire.IsUUID(recipient) || recipient == scope.Attempt ||
		startedAt.Before(scope.IssuedAt) || remaining <= 0 || remaining > time.Minute ||
		ready == nil || anchor == nil || bind == nil || report == nil {
		return errors.New("invalid station physical custody scope or cutoff")
	}
	capture, stopCapture := context.WithDeadline(parent, startedAt.Add(captureUntil.Sub(startedAt)))
	defer stopCapture()
	watch, seal := context.WithCancelCause(capture)
	defer seal(nil)
	setup, stopSetup := context.WithDeadline(watch, startedAt.Add(remaining))
	defer stopSetup()
	reportLive, stopReportLive := context.WithCancel(setup)
	defer stopReportLive()
	source := nativeSource{scope: scope, password: password, dial: dial}
	conn, reader, err := source.subscribePark(setup)
	if err != nil {
		return err
	}
	parkSeen, exited := make(chan ParkCheckpoint, 1), make(chan struct{})
	terminalSeen := make(chan observedCustodyTerminal, 2)
	bridgeSeen := make(chan PhysicalTerminalCustodyV6BridgeFact, 1)
	recipientParkSeen := make(chan observedRecipientPark, 1)
	var observation atomic.Int32
	var proofWritten atomic.Bool
	var bridgeVerified atomic.Bool
	go func() {
		defer close(exited)
		seal(watchCustodyPark(watch, conn, reader, source, recipient, parkSeen, &observation, terminalSeen,
			recipientParkSeen, &proofWritten, stopReportLive, bridge, &bridgeVerified, bridgeSeen))
	}()
	defer func() {
		_ = conn.Close()
		<-exited
	}()
	if setup.Err() != nil || !scope.Deadline.After(time.Now()) {
		return errors.New("station physical custody cutoff closed before readiness")
	}
	ready()
	var park ParkCheckpoint
	select {
	case <-setup.Done():
		return context.Cause(setup)
	case park = <-parkSeen:
	}
	checkpoint, err := anchor(setup)
	if err != nil || checkpoint != park || setup.Err() != nil {
		return errors.New("station physical custody could not match the independent Park")
	}
	if !confirmCustodyPark(setup, source, park) {
		return errors.New("station physical custody could not confirm the live native Park")
	}
	sampled := time.Now()
	boundAt := sampled.UTC().Truncate(time.Microsecond)
	if !park.validObservation(boundAt, scope.Deadline) {
		return errors.New("station physical custody bound time is invalid")
	}
	fresh, stopFresh := context.WithDeadline(setup, sampled.Add(boundAt.Add(custodyBoundWindow).Sub(sampled)))
	defer stopFresh()
	if fresh.Err() != nil || bind(fresh, park, boundAt) != nil || fresh.Err() != nil {
		return errors.New("station physical custody writer bind was unconfirmed")
	}
	if !confirmCustodyPark(fresh, source, park) {
		return errors.New("station physical custody lost the live Park after the writer acknowledgment")
	}
	if report(fresh) != nil || fresh.Err() != nil {
		return errors.New("station physical custody report delivery was unconfirmed")
	}
	v6 := bridge != nil && bridge.bindV6 != nil
	if emit == nil && !v6 {
		return nil
	}
	if prepareGrant != nil && (prepareGrant(fresh) != nil || fresh.Err() != nil) {
		return errors.New("station physical custody recipient grant was unconfirmed")
	}
	if !confirmCustodyPark(fresh, source, park) {
		return errors.New("station physical custody continuation was unconfirmed")
	}
	mode := int32(custodyStationObservation)
	terminalCount := 1
	if prepareGrant != nil {
		mode = custodyPairObservation
		terminalCount = 2
	}
	if proofSource != nil {
		mode = custodyPairProofObservation
	}
	observation.Store(mode)
	observing(watch)
	if proofSource != nil {
		var observed observedRecipientPark
		select {
		case <-setup.Done():
			return context.Cause(setup)
		case observed = <-recipientParkSeen:
		}
		recScope, grant, admission, err := proofSource(setup)
		proof := RecipientAdmissionParkProof{StationPark: park, AdmissionScope: recScope, Admission: admission,
			Answer: observed.answer, RecipientPark: observed.park, ObservedAt: observed.observedAt}
		if err != nil || !proof.Verify(park, grant, recScope) || recScope.CapabilityDigest != scope.Digest ||
			!recScope.OriginalDeadline.Equal(scope.Deadline) || !scope.Deadline.After(time.Now()) || setup.Err() != nil {
			return errors.New("recipient Park did not match exact signed admission and custody")
		}
		if emitProof(setup, proof) != nil || setup.Err() != nil {
			return errors.New("recipient Park proof durable appendix was unconfirmed")
		}
		proofWritten.Store(true)
		if reportProof != nil {
			cutoff := proof.ObservedAt.Add(custodyBoundWindow)
			if scope.Deadline.Before(cutoff) {
				cutoff = scope.Deadline
			}
			reportCtx, stopProofReport := context.WithDeadline(reportLive, cutoff)
			if reportCtx.Err() == nil && confirmCustodyPark(reportCtx, source, park) && reportCtx.Err() == nil && cutoff.After(time.Now()) {
				reportProof(reportCtx, proof)
			}
			stopProofReport()
		}
	}
	var pickupErr error
	if bridge != nil && (bridge.pickup != nil || v6) {
		select {
		case <-watch.Done():
			return context.Cause(watch)
		case observed := <-bridgeSeen:
			var pickupResult chan error
			if bridge.pickup != nil {
				// The V6 writer can receive the native fact while it waits for
				// the Pickup commitment. The terminal observer keeps reading.
				pickupResult = make(chan error, 1)
				go func() { pickupResult <- bridge.pickup(watch, observed) }()
			}
			bindFailed := v6 && bridge.bindV6(watch, observed) != nil
			if pickupResult != nil {
				pickupErr = <-pickupResult
			}
			if bindFailed {
				return errors.New("physical V6 bridge anchor was not acknowledged")
			}
		}
	}
	for range terminalCount {
		var observed observedCustodyTerminal
		select {
		case <-watch.Done():
			return context.Cause(watch)
		case observed = <-terminalSeen:
		}
		receipt := observed.receipt
		if watch.Err() != nil || !captureUntil.After(time.Now()) {
			return errors.New("station physical custody terminal capture expired")
		}
		if receipt.Kind == custodyStationKind && source.confirmTerminal(watch, park.Park.Leg, park.CommitAt) != nil {
			return errors.New("station physical custody could not confirm the exact station terminal")
		}
		var appendErr error
		if v6 {
			appendErr = bridge.emitV6(watch, receipt, observed.observedAt)
		} else {
			appendErr = emit(watch, receipt)
		}
		if appendErr != nil || watch.Err() != nil {
			return errors.New("station physical custody terminal durable append was unconfirmed")
		}
	}
	if bridge != nil && !bridgeVerified.Load() {
		return errors.New("both native terminals arrived without the required physical bridge")
	}
	return pickupErr
}

func confirmCustodyPark(ctx context.Context, source nativeSource, park ParkCheckpoint) bool {
	if ctx.Err() != nil || !source.scope.Deadline.After(time.Now()) {
		return false
	}
	status, err := source.status(ctx)
	return err == nil && status.state == "committed" && status.leg == park.Park.Leg && status.commitAt.Equal(park.CommitAt) &&
		ctx.Err() == nil && source.scope.Deadline.After(time.Now())
}

func watchCustodyPark(ctx context.Context, conn net.Conn, reader *bufio.Reader, source nativeSource, recipient string, parkSeen chan<- ParkCheckpoint,
	observation *atomic.Int32, terminalSeen chan<- observedCustodyTerminal, recipientParkSeen chan<- observedRecipientPark,
	proofWritten *atomic.Bool, stopReport func(), bridge *physicalBridgeObservation, bridgeVerified *atomic.Bool,
	bridgeSeen chan<- PhysicalTerminalCustodyV6BridgeFact) error {
	scope := source.scope
	state := terminalCustodyState{station: stationWitness{scope: scope, bridged: make(map[string]bool)}, recipient: recipient}
	witness := &state.station
	announced := false
	var recipientAnswer Fact
	var recipientParkRaw time.Time
	var bridgeSequence int64
	decode := func(body []byte) (nativeEvent, error) { return decodeNativeEventFields(body, true) }
	for range eventLimit {
		event, err := readNativeEvent(ctx, conn, reader, scope.Core, decode)
		if err != nil {
			return err
		}
		observedAt := time.Now().UTC().Truncate(time.Microsecond)
		mode := observation.Load()
		if mode == custodyPairObservation || mode == custodyPairProofObservation {
			witness.parkConfirmed = true
			if bridge != nil && mode == custodyPairProofObservation && event["Event-Name"] == "CHANNEL_BRIDGE" &&
				physicalBridgeTouchesPair(event, state.park.Park.Leg, state.recipient) {
				if bridgeSequence != 0 || !proofWritten.Load() {
					return errors.New("physical bridge was duplicated or preceded its exact durable proof")
				}
				audit, fact, err := bridge.verify(ctx, source, state, recipientParkRaw, event)
				if err != nil {
					return err
				}
				bridgeSequence = fact.Sequence
				bridgeVerified.Store(true)
				bridge.confirmed(audit, fact)
				if bridge.pickup != nil || bridge.bindV6 != nil {
					raw, ok := nativeTime(event["Event-Date-Timestamp"])
					if !ok || observedAt.Before(raw) || observedAt.Before(fact.RawAt) {
						return errors.New("physical bridge lacked its separate raw and observed clocks")
					}
					bridgeSeen <- PhysicalTerminalCustodyV6BridgeFact{SwitchCore: scope.Core, Station: audit.Station,
						Recipient: audit.Recipient, GrantID: audit.GrantID, Sequence: fact.Sequence, RawAt: raw,
						CommitAt: fact.RawAt, ObservedAt: observedAt}
				}
				continue
			}
			beforeAnswer, beforePark := state.recipientAnswer, state.recipientPark
			receipt, err := state.observe(event)
			if err != nil {
				return err
			}
			if beforeAnswer == 0 && state.recipientAnswer > 0 {
				if mode == custodyPairProofObservation {
					raw, ok := nativeTime(event["Event-Date-Timestamp"])
					if !ok || raw.Before(scope.IssuedAt) || raw.After(time.Now()) {
						return errors.New("recipient Park proof Answer lacked its exact native clock")
					}
					recipientAnswer = Fact{Leg: recipient, Sequence: state.recipientAnswer, RawAt: raw}
				} else {
					status, err := source.api(ctx, "poutine_callback_guard recipient-status "+scope.Attempt)
					if err != nil || status != "+OK recipient-admitted" {
						return errors.New("station physical custody could not confirm native recipient admission")
					}
				}
			}
			if mode == custodyPairProofObservation && beforePark == 0 && state.recipientPark > 0 {
				raw, ok := nativeTime(event["Event-Date-Timestamp"])
				observedAt := time.Now().UTC().Truncate(time.Microsecond)
				if !ok || raw.Before(scope.IssuedAt) || raw.After(observedAt) || !observedAt.Before(scope.Deadline) {
					return errors.New("recipient Park proof Park lacked its exact native and observed clocks")
				}
				recipientParkRaw = raw
				recipientParkSeen <- observedRecipientPark{answer: recipientAnswer,
					park: Fact{Leg: recipient, Sequence: state.recipientPark, RawAt: raw}, observedAt: observedAt}
			}
			if receipt.Terminal.Sequence > 0 {
				stopReport()
				if mode == custodyPairProofObservation && !proofWritten.Load() {
					return errors.New("recipient Park proof was interrupted before its durable acknowledgement")
				}
				if bridgeSequence != 0 && receipt.Terminal.Sequence <= bridgeSequence {
					return errors.New("physical bridge terminal order is contradictory")
				}
				if bridge != nil && bridge.bindV6 != nil && bridgeSequence == 0 {
					return errors.New("physical V6 terminal preceded the exact native bridge")
				}
				terminalSeen <- observedCustodyTerminal{receipt: receipt, observedAt: observedAt}
			}
			continue
		}
		if event["Unique-ID"] == recipient || event["variable_poutine_callback_attempt"] == scope.Attempt &&
			event["variable_poutine_voice_observer"] == custodyRecipientMark {
			return errors.New("station physical custody observed recipient activity")
		}
		if event["Event-Name"] == "CHANNEL_BRIDGE" && (event["Bridge-A-Unique-ID"] == recipient ||
			event["Bridge-B-Unique-ID"] == recipient || event["Other-Leg-Unique-ID"] == recipient) {
			return errors.New("station physical custody observed a bridge touching the prepared recipient")
		}
		if announced && mode == custodyStationObservation {
			witness.parkConfirmed = true
		}
		if witness.terminal.Sequence > 0 && event["Event-Name"] == "CHANNEL_HANGUP_COMPLETE" && event["Unique-ID"] == witness.leg {
			return errors.New("station physical custody observed a repeated exact station terminal")
		}
		knownTerminal := witness.terminal.Sequence
		if err := witness.add(event); err != nil {
			return err
		}
		if knownTerminal == 0 && witness.terminal.Sequence > 0 {
			stopReport()
			terminalSeen <- observedCustodyTerminal{receipt: state.receipt(custodyStationKind, witness.terminal), observedAt: observedAt}
		}
		if announced || witness.park.Sequence == 0 || witness.commitSequence == 0 || witness.answerSequence == 0 {
			continue
		}
		if witness.commitSequence >= witness.answerSequence || witness.answerSequence >= witness.park.Sequence {
			return errors.New("station physical custody native Park ordering is invalid")
		}
		if witness.park.Leg == recipient {
			return errors.New("station physical custody station and recipient identities overlap")
		}
		state.park = ParkCheckpoint{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime,
			Core: scope.Core, Generation: scope.Generation, Park: witness.park, CommitAt: witness.commitAt}
		parkSeen <- state.park
		announced = true
	}
	return errors.New("station physical custody exceeded its native event budget")
}

func physicalBridgeTouchesPair(event nativeEvent, station, recipient string) bool {
	for _, name := range []string{"Unique-ID", "Bridge-A-Unique-ID", "Bridge-B-Unique-ID", "Other-Leg-Unique-ID"} {
		if leg := event[name]; leg != "" && (leg == station || leg == recipient) {
			return true
		}
	}
	return false
}
