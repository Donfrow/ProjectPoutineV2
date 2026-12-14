package stationrelay

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"time"

	"projectpoutinev2/internal/voicewire"
)

// ParkReadScope binds one read request to the original station and cutoff.
type ParkReadScope struct {
	Challenge  string    `json:"challenge"`
	Tenant     string    `json:"tenant"`
	Attempt    string    `json:"attempt"`
	Runtime    string    `json:"runtime"`
	Core       string    `json:"core"`
	Generation string    `json:"generation"`
	Deadline   time.Time `json:"deadline"`
}

func (scope ParkReadScope) valid() bool {
	return voicewire.IsUUID(scope.Challenge) && voicewire.IsUUID(scope.Tenant) && voicewire.IsUUID(scope.Attempt) &&
		voicewire.IsUUID(scope.Runtime) && voicewire.IsUUID(scope.Core) && voicewire.IsUUID(scope.Generation) &&
		validSocketTime(scope.Deadline)
}

// ParkCheckpoint carries the previously observed Park and separate Answer
// commitment, rechecked against fixed native guard status at the one read.
type ParkCheckpoint struct {
	Tenant     string    `json:"tenant"`
	Attempt    string    `json:"attempt"`
	Runtime    string    `json:"runtime"`
	Core       string    `json:"core"`
	Generation string    `json:"generation"`
	Park       Fact      `json:"park"`
	CommitAt   time.Time `json:"commitAt"`
}

func (park ParkCheckpoint) matches(scope ParkReadScope) bool {
	return park.Tenant == scope.Tenant && park.Attempt == scope.Attempt && park.Runtime == scope.Runtime &&
		park.Core == scope.Core && park.Generation == scope.Generation && voicewire.IsUUID(park.Park.Leg) &&
		park.Park.Leg != park.Attempt && park.Park.Sequence > 0 && validSocketTime(park.Park.RawAt) &&
		validSocketTime(park.CommitAt) && park.Park.RawAt.Before(scope.Deadline) && park.CommitAt.Before(scope.Deadline)
}

func (park ParkCheckpoint) validObservation(observedAt, deadline time.Time) bool {
	return validSocketTime(observedAt) && !observedAt.Before(park.Park.RawAt) &&
		!observedAt.Before(park.CommitAt) && observedAt.Before(deadline)
}

type parkReadGate struct {
	mu     sync.Mutex
	sealed bool
}

func (gate *parkReadGate) seal() {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	gate.sealed = true
}

func (gate *parkReadGate) spend(ctx context.Context, cutoff time.Time) bool {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	if gate.sealed || ctx.Err() != nil || !cutoff.After(time.Now()) {
		return false
	}
	gate.sealed = true
	return true
}

type parkPublisher func(context.Context, ParkReadScope, ParkCheckpoint, time.Time, *parkReadGate, func(context.Context) bool) error

var errParkRelayTerminal = errors.New("station Park relay observed the protected terminal")

// CapturePark runs one isolated read-only observation and serves at most one
// Park checkpoint. It never provides a terminal fact or an execution permit.
func CapturePark(ctx context.Context, scope Scope, password, challenge string, subscribed, available func()) error {
	if os.Geteuid() != relayUID || available == nil {
		return errors.New("station Park relay requires its service identity and availability callback")
	}
	return capturePark(ctx, scope, password, challenge, subscribed, func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp4", nativeAddress)
	}, func(ctx context.Context, expected ParkReadScope, checkpoint ParkCheckpoint,
		observedAt time.Time, gate *parkReadGate, current func(context.Context) bool) error {
		return servePark(ctx, parkRoot, relayUID, relayGID, witnessUID, expected, checkpoint, observedAt, gate, current, available)
	})
}

func capturePark(ctx context.Context, scope Scope, password, challenge string, subscribed func(), dial nativeDial, publish parkPublisher) error {
	now := time.Now()
	expected := ParkReadScope{Challenge: challenge, Tenant: scope.Tenant, Attempt: scope.Attempt,
		Runtime: scope.Runtime, Core: scope.Core, Generation: scope.Generation, Deadline: scope.Deadline}
	remaining := scope.Deadline.Sub(now)
	if !scope.Valid() || !expected.valid() || !validHex(password) || subscribed == nil || publish == nil ||
		now.Before(scope.IssuedAt) || remaining <= 0 || remaining > time.Minute {
		return errors.New("invalid station Park relay scope or cutoff")
	}
	ctx, cancel := context.WithDeadline(ctx, now.Add(remaining))
	defer cancel()
	source := nativeSource{scope: scope, password: password, dial: dial}
	conn, reader, err := source.subscribePark(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	stopCapture := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopCapture()
	if ctx.Err() != nil || !scope.Deadline.After(time.Now()) {
		return errors.New("station Park relay cutoff closed before subscription")
	}
	subscribed()
	witness := stationWitness{scope: scope, bridged: make(map[string]bool)}
	for left := eventLimit; left > 0; left-- {
		event, err := nextNativeEvent(ctx, conn, reader, scope.Core)
		if err != nil {
			return err
		}
		if err := witness.add(event); err != nil {
			return err
		}
		if witness.park.Sequence == 0 || witness.commitSequence == 0 || witness.answerSequence == 0 {
			continue
		}
		status, err := source.status(ctx)
		if err != nil || !witness.confirmPark(status) || ctx.Err() != nil {
			return errors.New("station Park relay could not confirm the exact native Park")
		}
		// Freeze the time of the first exact native qualification. The socket
		// read rechecks liveness without extending the original observation.
		observedAt := time.Now().UTC().Truncate(time.Microsecond)
		checkpoint := ParkCheckpoint{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime,
			Core: scope.Core, Generation: scope.Generation, Park: witness.park, CommitAt: witness.commitAt}
		if !checkpoint.validObservation(observedAt, scope.Deadline) {
			return errors.New("station Park relay observation clock is invalid")
		}
		return observeWhileParked(ctx, source, conn, reader, &witness, left-1, expected, checkpoint, observedAt, publish)
	}
	return errors.New("station Park relay native event budget exhausted")
}

func (n nativeSource) subscribePark(ctx context.Context) (net.Conn, *bufio.Reader, error) {
	boot, err := n.api(ctx, "global_getvar core_uuid")
	if err != nil || boot != n.scope.Core {
		return nil, nil, errors.New("station Park relay could not confirm the exact switch boot")
	}
	setup, cancel := context.WithTimeout(ctx, nativeAPILimit)
	defer cancel()
	conn, reader, err := n.connect(setup)
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(setup, func() { _ = conn.Close() })
	err = nativeCommand(conn, reader, nativeSubscription, "+OK event listener enabled json")
	if !stop() || err != nil || setup.Err() != nil {
		_ = conn.Close()
		return nil, nil, errors.New("station Park relay could not confirm the fixed subscription")
	}
	return conn, reader, nil
}

func observeWhileParked(parent context.Context, source nativeSource, conn net.Conn, reader *bufio.Reader, witness *stationWitness,
	remaining int, expected ParkReadScope, checkpoint ParkCheckpoint, observedAt time.Time, publish parkPublisher) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var gate parkReadGate
	observed := make(chan error, 1)
	go func() {
		err := awaitParkSeal(ctx, conn, reader, witness, remaining)
		gate.seal()
		cancel()
		observed <- err
	}()
	current := func(ctx context.Context) bool {
		if ctx.Err() != nil || !expected.Deadline.After(time.Now()) {
			return false
		}
		status, err := source.status(ctx)
		return err == nil && status.state == "committed" && status.leg == checkpoint.Park.Leg && status.commitAt.Equal(checkpoint.CommitAt) &&
			ctx.Err() == nil && expected.Deadline.After(time.Now())
	}
	err := publish(ctx, expected, checkpoint, observedAt, &gate, current)
	gate.seal()
	cancel()
	_ = conn.Close()
	if sealErr := <-observed; err != nil && errors.Is(sealErr, errParkRelayTerminal) {
		return sealErr
	}
	return err
}

func awaitParkSeal(ctx context.Context, conn net.Conn, reader *bufio.Reader, witness *stationWitness, remaining int) error {
	for range remaining {
		event, err := nextNativeEvent(ctx, conn, reader, witness.scope.Core)
		if err != nil {
			return err
		}
		if err := witness.add(event); err != nil {
			return err
		}
		if witness.terminal.Sequence > 0 {
			return errParkRelayTerminal
		}
	}
	return errors.New("station Park relay native event budget exhausted")
}
