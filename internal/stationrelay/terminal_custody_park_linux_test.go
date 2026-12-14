package stationrelay

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestStationRelayPhysicalCustodyPark(t *testing.T) {
	for _, scenario := range []struct {
		name                 string
		native               string
		during               string
		wantOK               bool
		dials                int32
		wantBind, wantReport bool
	}{
		{name: "exact live bind", native: "exact one read", wantOK: true, dials: 4, wantBind: true, wantReport: true},
		{name: "terminal during anchor", native: "exact one read", during: "anchor", dials: 2},
		{name: "terminal during fsync", native: "exact one read", during: "bind", dials: 3, wantBind: true},
		{name: "EOF during fsync", native: "stream EOF during live check", during: "bind", dials: 3, wantBind: true},
		{name: "lost durable ACK", native: "exact one read", during: "ack", dials: 3, wantBind: true},
		{name: "changed Park after durable ACK", native: "changed live commitment", dials: 4, wantBind: true},
		{name: "terminal during report", native: "exact one read", during: "report", dials: 4, wantBind: true, wantReport: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			fixture := newNativeFixture(t)
			scope := fixture.scope
			checkpoint := ParkCheckpoint{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Core: scope.Core,
				Generation: scope.Generation, Park: Fact{Leg: testLeg, Sequence: 43, RawAt: fixture.parkAt}, CommitAt: fixture.commitAt}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			readAsked, terminal := make(chan struct{}), make(chan struct{})
			var sessions atomic.Int32
			var bound, reported bool
			interrupt := func(ctx context.Context) error {
				close(terminal)
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(350 * time.Millisecond):
					t.Fatal("original stream loss did not seal the in-flight custody stage")
					return nil
				}
			}
			err := captureTerminalCustodyPark(ctx, scope, fixture.password, testCustodyRecipient, func() {
				if sessions.Load() != 2 {
					t.Fatal("custody became ready before original native subscription")
				}
				close(fixture.dispatch)
			}, func(ctx context.Context) (ParkCheckpoint, error) {
				if scenario.during == "anchor" {
					return ParkCheckpoint{}, interrupt(ctx)
				}
				return checkpoint, nil
			}, func(ctx context.Context, got ParkCheckpoint, boundAt time.Time) error {
				bound = true
				if got != checkpoint || !got.validObservation(boundAt, scope.Deadline) || sessions.Load() != 3 {
					t.Fatal("writer bind did not preserve exact Park and fresh confirmed scope")
				}
				if scenario.during == "bind" {
					return interrupt(ctx)
				}
				if scenario.during == "ack" {
					return errors.New("writer acknowledgement lost")
				}
				return nil
			}, func(ctx context.Context) error {
				reported = true
				if !bound || sessions.Load() != 4 {
					t.Fatal("custody reported before writer ACK and second signed status")
				}
				if scenario.during == "report" {
					return interrupt(ctx)
				}
				return nil
			}, parkTestDial(ctx, fixture, &sessions, readAsked, terminal, scenario.native))
			if (err == nil) != scenario.wantOK || bound != scenario.wantBind || reported != scenario.wantReport || sessions.Load() != scenario.dials {
				t.Fatalf("unexpected physical custody result: bind %t report %t dials %d err %v", bound, reported, sessions.Load(), err)
			}
		})
	}
}

func TestStationRelayPhysicalCustodyContinuation(t *testing.T) {
	for _, scenario := range []struct {
		name, native                                             string
		failedReport, terminalBeforeReport, recipientAfterReport bool
		wantObserve, wantEmit                                    bool
		dials                                                    int32
	}{
		{name: "exact station terminal after original setup cutoff", native: "continue station", wantObserve: true, wantEmit: true, dials: 6},
		{name: "durable report ACK lost", native: "continue station", failedReport: true, dials: 4},
		{name: "terminal before durable report", native: "continue station", terminalBeforeReport: true, dials: 4},
		{name: "original stream EOF before station terminal", native: "stream EOF during continuation", wantObserve: true, dials: 5},
		{name: "unexpected recipient after report", native: "continue station", recipientAfterReport: true, wantObserve: true, dials: 5},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			fixture := newNativeFixture(t)
			fixture.scope.Deadline = time.Now().UTC().Truncate(time.Microsecond).Add(300 * time.Millisecond)
			scope := fixture.scope
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			terminal, recheck := make(chan struct{}), make(chan struct{})
			var sessions atomic.Int32
			var observed, emitted bool
			if scenario.recipientAfterReport {
				fixture.event(3)["Unique-ID"] = testCustodyRecipient
			}
			park := ParkCheckpoint{Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Core: scope.Core,
				Generation: scope.Generation, Park: Fact{Leg: testLeg, Sequence: 43, RawAt: fixture.parkAt}, CommitAt: fixture.commitAt}
			err := captureCustodyPark(ctx, scope, fixture.password, testCustodyRecipient, scope.Deadline.Add(time.Second), func() {
				close(fixture.dispatch)
			}, func(context.Context) (ParkCheckpoint, error) { return park, nil },
				func(context.Context, ParkCheckpoint, time.Time) error { return nil }, func(ctx context.Context) error {
					if scenario.failedReport {
						return errors.New("fixture durable acknowledgment lost")
					}
					if scenario.terminalBeforeReport {
						close(terminal)
						<-ctx.Done()
						return ctx.Err()
					}
					return nil
				}, func(context.Context) {
					observed = true
					if sessions.Load() != 5 {
						t.Fatal("terminal gate opened without the live status after durable report")
					}
					if scenario.wantEmit {
						go func() {
							<-time.After(time.Until(scope.Deadline) + 10*time.Millisecond)
							close(terminal)
						}()
					} else {
						close(terminal)
					}
				}, func(_ context.Context, receipt TerminalCustodyReceipt) error {
					emitted = true
					if sessions.Load() != 6 || receipt.Kind != custodyStationKind || receipt.Park != park ||
						receipt.Terminal != (Fact{Leg: testLeg, Sequence: 47, RawAt: fixture.terminalAt}) {
						t.Fatal("qualified station terminal changed its original evidence or missed signed confirmation")
					}
					return nil
				}, parkTestDial(ctx, fixture, &sessions, recheck, terminal, scenario.native))
			if (err == nil) != scenario.wantEmit || observed != scenario.wantObserve || emitted != scenario.wantEmit || sessions.Load() != scenario.dials {
				t.Fatalf("unexpected continuation result: armed %t emitted %t connections %d err %v", observed, emitted, sessions.Load(), err)
			}
		})
	}
}
