package main

import (
	"context"
	"sync"
	"time"

	"projectpoutinev2/internal/voicewire"
)

type callbackStationOwnerLeaseResponse struct {
	Deadline         time.Time  `json:"deadline"`
	ReadyUntil       time.Time  `json:"readyUntil"`
	ConnectedUntil   *time.Time `json:"connectedUntil,omitempty"`
	ConnectedLeaseID string     `json:"connectedLeaseId,omitempty"`
}

type callbackStationMediaPhase struct {
	mu               sync.Mutex
	sampled          time.Time
	original         time.Time
	ready            time.Time
	allowExtended    bool
	allowConnected   bool
	unavailable      bool
	connectedLeaseID string
	connectedUntil   time.Time
	changed          chan struct{}
}

func newCallbackStationMediaPhase(now, original, ready time.Time, allowConnected bool) *callbackStationMediaPhase {
	return &callbackStationMediaPhase{sampled: now, original: original, ready: ready, allowConnected: allowConnected,
		changed: make(chan struct{}, 1)}
}

func (p *callbackStationMediaPhase) ceiling() time.Time {
	if p.allowConnected && p.allowExtended {
		return p.original.Add(15 * time.Minute)
	}
	return p.original
}
func (p *callbackStationMediaPhase) remaining(now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.remainingLocked(now)
}

func (p *callbackStationMediaPhase) remainingLocked(now time.Time) time.Duration {
	if p.unavailable {
		return 0
	}
	cutoff := p.ready
	if p.connectedLeaseID != "" {
		cutoff = p.connectedUntil
	}
	// Check UTC independently of the original monotonic stopwatch. A clock
	// correction cannot lengthen either locally established authority window.
	return min(cutoff.Sub(now), p.sampled.Add(cutoff.Sub(p.sampled)).Sub(now))
}

func (p *callbackStationMediaPhase) accept(now time.Time, reply callbackStationOwnerLeaseResponse) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.remainingLocked(now) > 0 && callbackStationClock(reply.Deadline) && callbackStationClock(reply.ReadyUntil) &&
		reply.Deadline.Equal(p.original) && reply.ReadyUntil.Equal(p.ready) {
		if p.connectedLeaseID != "" {
			if reply.ConnectedUntil != nil && callbackStationClock(*reply.ConnectedUntil) &&
				reply.ConnectedLeaseID == p.connectedLeaseID && reply.ConnectedUntil.Equal(p.connectedUntil) {
				return true
			}
		} else if reply.ConnectedUntil == nil && reply.ConnectedLeaseID == "" {
			return true
		} else if p.allowConnected && reply.ConnectedUntil != nil && callbackStationClock(*reply.ConnectedUntil) &&
			voicewire.IsUUID(reply.ConnectedLeaseID) && reply.ConnectedLeaseID != "00000000-0000-0000-0000-000000000000" &&
			reply.ConnectedUntil.After(p.ready) && !reply.ConnectedUntil.After(p.ceiling()) {
			p.connectedLeaseID, p.connectedUntil = reply.ConnectedLeaseID, *reply.ConnectedUntil
			p.changed <- struct{}{}
			return true
		}
	}
	p.unavailable = true
	return false
}

func (p *callbackStationMediaPhase) expire(ctx context.Context, stop func(connected bool, remaining time.Duration)) {
	for ctx.Err() == nil {
		p.mu.Lock()
		remaining := p.remainingLocked(time.Now())
		if remaining <= 0 {
			p.unavailable = true
			connected := p.connectedLeaseID != ""
			p.mu.Unlock()
			stop(connected, remaining)
			return
		}
		p.mu.Unlock()
		timer := time.NewTimer(remaining)
		select {
		case <-ctx.Done():
		case <-timer.C:
		case <-p.changed:
		}
		timer.Stop()
	}
}

func callbackStationClock(at time.Time) bool {
	return at.UnixMicro() > 0 && at.Year() <= 9999 && at == at.UTC().Truncate(time.Microsecond)
}
