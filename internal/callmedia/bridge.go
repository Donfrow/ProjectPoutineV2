// Package callmedia implements a single-process synthetic, connected PCMU
// bridge. Its caller is a trusted local media adapter, never a browser. One
// monitor and one outstanding 20 ms media frame are supported per bridge.
package callmedia

import (
	"errors"
	"sync"
	"time"

	"projectpoutinev2/internal/recordingevidence"
)

var ErrUnavailable = errors.New("call media unavailable")

type Binding struct {
	recordingevidence.Scope
	CallID, QueueID, AgentID, AgentSession, AcceptanceID string
}

type Principal struct{ TenantID, UserID, SessionID string }

// Intervention records confirmed changes without any media or digit payload.
type Intervention struct {
	Binding    Binding
	Supervisor Principal
	From, To   Mode
	Reason     string
	At         time.Time
}

const maxInterventions = 4096

type Mode uint8

const (
	Off Mode = iota
	Listen
	Coach
	Barge
)

// State is an atomic read from the trusted local router and identity fixture.
// Revision must increase across every routing, consent or authorization change,
// including revoke followed by regrant. No grant is cached across frames.
type State struct {
	Binding                                             Binding
	Revision                                            uint64
	SyntheticConnected, Record, Consent, PauseAllowed   bool
	PauseSeconds                                        int
	Supervisor                                          Principal
	HumanSupervisor, QueueVisible, AgentVisible, OnCall bool
	Listen, Coach, Barge                                bool
}

type Lookup func(Binding, Principal) State
type Sink interface {
	Finalize(recordingevidence.Scope, []byte) error
}

type Bridge struct {
	mu                                sync.Mutex
	binding                           Binding
	read                              Lookup
	sink                              Sink
	now                               func() time.Time
	until                             time.Time
	held, protected, ended, recording bool
	result                            error
	supervisor                        Principal
	mode                              Mode
	pending                           *Ticket
	audio                             []byte
	audit                             []Intervention
}

// Interventions returns the segment's bounded in-memory history to its
// trusted owner. A production adapter must persist these events separately.
func (b *Bridge) Interventions() []Intervention {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Intervention(nil), b.audit...)
}

func Open(k Binding, read Lookup, sink Sink, now func() time.Time) (*Bridge, error) {
	if read == nil || sink == nil || now == nil || k.CallID == "" || k.TenantID == "" || k.TaskID == "" || k.LegID == "" || k.SegmentID == "" || k.MediaVersionID == "" || k.QueueID == "" || k.AgentID == "" || k.AgentSession == "" || k.AcceptanceID == "" {
		return nil, ErrUnavailable
	}
	s := read(k, Principal{})
	if s.Binding != k || !s.SyntheticConnected || s.Revision == 0 {
		return nil, ErrUnavailable
	}
	return &Bridge{binding: k, read: read, sink: sink, now: now, recording: s.Record && s.Consent}, nil
}

func (b *Bridge) transition(next Mode, reason string) {
	b.pending = nil
	if b.mode != next {
		b.audit = append(b.audit, Intervention{b.binding, b.supervisor, b.mode, next, reason, b.now().UTC()})
		b.mode = next
	}
	if next == Off {
		b.supervisor = Principal{}
	}
}

func (b *Bridge) fail() {
	b.recording = false
	b.result = ErrUnavailable
	clear(b.audio)
	b.audio = nil
}

func (s State) allows(p Principal, mode Mode) bool {
	return p == s.Supervisor && p.TenantID == s.Binding.TenantID && p.UserID != "" && p.SessionID != "" &&
		p.UserID != s.Binding.AgentID && p.SessionID != s.Binding.AgentSession && s.HumanSupervisor &&
		s.QueueVisible && s.AgentVisible && !s.OnCall && s.Listen &&
		(mode == Listen || mode == Coach && s.Coach || mode == Barge && s.Barge)
}

// refresh runs under mu. A lost or ambiguous binding retires this bridge.
// A revoked recording cannot be resurrected by a later permission change.
func (b *Bridge) refresh() (State, error) {
	if b.ended {
		return State{}, ErrUnavailable
	}
	s := b.read(b.binding, b.supervisor)
	if s.Binding != b.binding || !s.SyntheticConnected || s.Revision == 0 {
		b.transition(Off, "binding_lost")
		b.ended = true
		b.fail()
		return State{}, ErrUnavailable
	}
	if b.recording && (!s.Record || !s.Consent) {
		b.fail()
		b.pending = nil
	}
	if b.mode != Off && !s.allows(b.supervisor, b.mode) {
		if s.allows(b.supervisor, Listen) {
			b.transition(Listen, "permission_revoked")
		} else {
			b.transition(Off, "access_revoked")
		}
	}
	if !b.until.IsZero() && !b.now().Before(b.until) {
		b.until = time.Time{}
		b.pending = nil
	}
	return s, nil
}

// Monitor starts in Listen. Only the authenticated owner can change or stop it.
func (b *Bridge) Monitor(p Principal, mode Mode) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, err := b.refresh(); err != nil {
		return err
	}
	if mode == Off {
		if b.mode == Off {
			return nil
		}
		if b.supervisor != p {
			return ErrUnavailable
		}
		b.transition(Off, "requested")
		return nil
	}
	// Always reserve space for an automatic downgrade and teardown.
	if len(b.audit) >= maxInterventions-2 {
		return ErrUnavailable
	}
	if b.protected || b.held || (b.mode == Off && mode != Listen) || (b.mode != Off && b.supervisor != p) {
		return ErrUnavailable
	}
	s := b.read(b.binding, p)
	if !s.SyntheticConnected || s.Binding != b.binding || s.Revision == 0 || !s.allows(p, mode) {
		return ErrUnavailable
	}
	b.supervisor = p
	b.transition(mode, "requested")
	return nil
}

// Notice supplies the active monitor snapshot to the trusted Agent adapter.
func (b *Bridge) Notice() (Principal, Mode) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, _ = b.refresh()
	return b.supervisor, b.mode
}

func (b *Bridge) SecurePause(agent Principal, pause bool) (time.Duration, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, err := b.refresh()
	k := b.binding
	if err != nil || !b.recording || agent != (Principal{k.TenantID, k.AgentID, k.AgentSession}) ||
		(pause && !s.PauseAllowed) {
		return 0, ErrUnavailable
	}
	b.pending = nil
	if !pause {
		b.until = time.Time{}
		return 0, nil
	}
	if b.until.IsZero() {
		b.until = b.now().Add(time.Duration(max(5, min(1800, s.PauseSeconds))) * time.Second)
	}
	return b.until.Sub(b.now()), nil
}

// Treatment is an ordered switch event. Protected collection and Hold close
// monitoring. Neither transition cancels an outstanding Secure Pause.
func (b *Bridge) Treatment(k Binding, held, protected bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if k != b.binding {
		return ErrUnavailable
	}
	if _, err := b.refresh(); err != nil {
		return err
	}
	b.held, b.protected = held, protected
	b.transition(Off, "treatment")
	return nil
}

// Ticket is issued before sampling, never when a buffered packet is delivered.
// A newer sample or any intervening control invalidates the previous ticket.
type Ticket struct{ revision uint64 }

func (b *Bridge) Begin(k Binding) (*Ticket, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if k != b.binding {
		return nil, ErrUnavailable
	}
	s, err := b.refresh()
	if err != nil {
		return nil, err
	}
	b.pending = &Ticket{s.Revision}
	return b.pending, nil
}

type PCMU [160]byte
type Output struct {
	ToAgent, ToCustomer           PCMU
	MonitorAgent, MonitorCustomer PCMU
	Recipient                     Principal
	Mode                          Mode
}

// Deliver accepts only two call channels and the authenticated monitor's talk
// leg. Telephone-event payloads and control digits have no path into this API.
// Zero Output on error must be discarded (PCMU silence is 0xff).
func (b *Bridge) Deliver(ticket *Ticket, agent, customer, talk PCMU, speaker Principal) (Output, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, err := b.refresh()
	if err != nil || ticket == nil || ticket != b.pending || ticket.revision != s.Revision {
		return Output{}, ErrUnavailable
	}
	b.pending = nil
	out := Output{Recipient: b.supervisor, Mode: b.mode}
	if b.mode != Off {
		out.MonitorAgent = agent
		out.MonitorCustomer = customer
	}
	if len(b.audio)+len(agent) > 8<<20 {
		b.fail()
	}
	for i := range agent {
		a, c, v := decode(agent[i]), decode(customer[i]), 0
		if (b.mode == Coach || b.mode == Barge) && speaker == b.supervisor {
			v = decode(talk[i])
		}
		out.ToAgent[i] = encode(c + v)
		if b.mode != Barge {
			v = 0
		}
		out.ToCustomer[i] = encode(a + v)
		if b.held || b.protected {
			out.ToAgent[i], out.ToCustomer[i] = 255, 255
		}
		if b.recording {
			sample := byte(255)
			if !b.held && !b.protected && b.until.IsZero() {
				sample = encode(a + c + v)
			}
			b.audio = append(b.audio, sample)
		}
	}
	return out, nil
}

func (b *Bridge) finish(reason string) error {
	if b.ended {
		return b.result
	}
	// The switch must deliver this event before retiring the old binding.
	// Consent or recording policy can change after the last frame.
	if _, err := b.refresh(); err != nil {
		return err
	}
	b.ended = true
	b.transition(Off, reason)
	if b.recording {
		if len(b.audio) == 0 || b.sink.Finalize(b.binding.Scope, b.audio) != nil {
			b.result = ErrUnavailable
		}
		clear(b.audio)
		b.audio = nil
	}
	return b.result
}

// End is the trusted switch terminal event. The sink must recheck consent,
// retention and binding before publication and must not retain the input slice.
func (b *Bridge) End(k Binding) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if k != b.binding {
		return ErrUnavailable
	}
	return b.finish("ended")
}

// Transfer closes the previous handling segment before admitting fresh media.
// A failed archive never starts another recording implicitly.
func (b *Bridge) Transfer(k, next Binding) (*Bridge, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ended || k != b.binding || k.TenantID != next.TenantID || k.CallID != next.CallID ||
		k.LegID == next.LegID || k.SegmentID == next.SegmentID || k.MediaVersionID == next.MediaVersionID || k.AcceptanceID == next.AcceptanceID {
		return nil, ErrUnavailable
	}
	if err := b.finish("transfer"); err != nil {
		return nil, err
	}
	n, err := Open(next, b.read, b.sink, b.now)
	if err != nil {
		return nil, err
	}
	n.until, n.protected = b.until, b.protected
	return n, nil
}

// G.711 mu-law, matching the station relay's 8 kHz media.
func decode(b byte) int {
	b = ^b
	n := (int(b&15)*8+132)<<((b>>4)&7) - 132
	if b&128 != 0 {
		return -n
	}
	return n
}
func encode(sample int) byte {
	var sign byte
	if sample < 0 {
		sample, sign = -sample, 128
	}
	sample = min(sample, 32635) + 132
	exponent := 7
	for exponent > 0 && sample&(1<<(exponent+7)) == 0 {
		exponent--
	}
	return ^(sign | byte(exponent<<4) | byte((sample>>(exponent+3))&15))
}
