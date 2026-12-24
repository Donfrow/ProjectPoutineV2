// Command callbackservice dispatches one authorized local SIP attempt at a time.
// Database procedures own scheduling, fencing, reconciliation and revocation.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"projectpoutinev2/internal/callbacknative"
	"projectpoutinev2/internal/voicewire"
)

var unavailable = errors.New("callback service unavailable")

type scope struct{ tenant, station, worker, target string }

type dispatch struct {
	Tenant       string    `json:"tenant"`
	Station      string    `json:"station"`
	Worker       string    `json:"worker"`
	Attempt      string    `json:"attempt"`
	Epoch        int64     `json:"epoch"`
	StationLeg   string    `json:"stationLeg"`
	RecipientLeg string    `json:"recipientLeg"`
	SwitchCore   string    `json:"switchCore"`
	Deadline     time.Time `json:"deadline"`
	Target       string    `json:"target"`
}

func (d dispatch) valid(s scope) bool {
	if d.Tenant != s.tenant || d.Station != s.station || d.Worker != s.worker || d.Epoch < 1 || !callbacknative.TargetAllowed(s.target, d.Target) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range []string{d.Tenant, d.Station, d.Worker, d.Attempt, d.StationLeg, d.RecipientLeg, d.SwitchCore} {
		if !voicewire.IsUUID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return !d.Deadline.IsZero() && !d.Deadline.After(time.Now().Add(30*time.Second))
}

type store interface {
	reconcile(context.Context, scope) (string, error)
	poll(context.Context, scope) (dispatch, bool, error)
	intent(context.Context, dispatch) (bool, error)
	unknown(context.Context, dispatch) (bool, error)
}

type service struct {
	scope
	db        store
	send      func(context.Context, dispatch) bool
	unchanged func() bool
}

func (s service) step(ctx context.Context, drain bool) (string, error) {
	if ctx.Err() != nil || !s.unchanged() {
		return "", unavailable
	}
	state, err := s.db.reconcile(ctx, s.scope)
	if err != nil {
		return "", unavailable
	}
	switch state {
	case "unknown", "pending":
		return state, nil
	case "idle", "settled":
	default:
		return "", unavailable
	}
	if drain {
		return state, nil
	}
	d, found, err := s.db.poll(ctx, s.scope)
	if err != nil {
		return "", unavailable
	}
	if !found {
		return state, nil
	}
	if !d.valid(s.scope) || !s.unchanged() {
		return "", unavailable
	}
	if ctx.Err() != nil || !time.Now().Before(d.Deadline) {
		return "expired", nil
	}

	// A lost commit acknowledgement must never authorize a send. Reconciliation
	// detects the abandoned intent after the database lease expires.
	allowed, err := s.db.intent(ctx, d)
	if err != nil {
		return "", unavailable
	}
	if !allowed {
		return "fenced", nil
	}
	sendCtx, cancel := context.WithDeadline(ctx, d.Deadline)
	defer cancel()
	if sendCtx.Err() == nil && s.unchanged() && s.send(sendCtx, d) {
		// Accepted is not proof of bridge, terminal state, or available capacity.
		return "accepted", nil
	}
	// Shutdown must not cancel the final attempt to quarantine an uncertain send.
	// The database independently recovers the intent if this update is also lost.
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer stop()
	if marked, e := s.db.unknown(cleanup, d); e != nil || !marked {
		return "", unavailable
	}
	return "unknown", nil
}

func (s service) loop(ctx context.Context, drain bool) error {
	last := ""
	for ctx.Err() == nil {
		state, err := s.step(ctx, drain)
		if err != nil {
			return err
		}
		if state != last {
			fmt.Println("callback-service", state)
			last = state
		}
		if drain {
			if state == "idle" || state == "settled" {
				return nil
			}
			if state == "unknown" {
				return unavailable
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	if drain {
		return unavailable
	}
	return nil
}

func workerID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func run(ctx context.Context, args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--check" && args[0] != "--drain" {
		return unavailable
	}
	in, err := load()
	if err != nil {
		return unavailable
	}
	client, err := nativeClient(in)
	if err != nil {
		return unavailable
	}
	defer client.CloseIdleConnections()
	db, err := openDB(in.dsn, in.dbca)
	if err != nil {
		return unavailable
	}
	defer db.Close()
	startup, cancel := context.WithTimeout(ctx, 3*time.Second)
	err = db.PingContext(startup)
	cancel()
	if err != nil {
		return unavailable
	}
	if len(args) == 1 && args[0] == "--check" {
		return nil
	}
	s := service{scope: scope{in.tenant, in.station, workerID(), in.target}, db: database{db}, send: client.dispatch, unchanged: func() bool {
		fresh, err := load()
		return err == nil && fresh == in && time.Now().Before(client.expires)
	}}
	// --drain only observes and reconciles. The operator must fence new work
	// with callback_service_state(...,'drain') before stopping other instances.
	if len(args) == 1 {
		bounded, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		return s.loop(bounded, true)
	}
	return s.loop(ctx, false)
}

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if run(ctx, os.Args[1:]) != nil {
		fmt.Fprintln(os.Stderr, unavailable)
		os.Exit(1)
	}
}
