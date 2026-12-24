package callbacksignal

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"sync"
	"time"

	"projectpoutinev2/internal/voicewire"
)

var ErrUnavailable = errors.New("callback browser signaling unavailable")

// ErrAnswerReadUnconfirmed reports a transient read of current authority.
// It never authorizes release of an answer.
var ErrAnswerReadUnconfirmed = errors.New("callback browser answer authorization unconfirmed")

const maxWindow = 30 * time.Second

// Intent identifies the one reserved callback and its exact committed offer.
type Intent struct {
	Tenant, Agent, Binding, Queue, Attempt, Interaction, Request string
	Revision                                                     int64
	Session, OfferDigest                                         [32]byte
	Cutoff                                                       time.Time
}

// Adapter is supplied by the trusted authority from a scoped grant and the
// authenticated runtime identity.
type Adapter struct {
	Grant, Boot string
	Leaf        [32]byte
}

type Action uint8

const (
	Publish Action = iota + 1
	Checkout
	StoreAnswer
	ReadAnswer
	CheckLease
)

type Access struct {
	Action  Action
	Intent  Intent
	Adapter Adapter
}

// Commit checks the exact current owner, reservation, stop state and cutoff in
// the insertion transaction. It returns true only after a fresh insert commits.
// Replay returns false and uncertain commit returns an error.
type Commit func(context.Context, Intent) (bool, error)

// Authorize reads the current authoritative scope, session, grant and stop state.
// This check defines which authority was observed before each sensitive transition.
// Both callbacks must honor their contexts and may call Stop or Close.
type Authorize func(context.Context, Access) (bool, error)

type Lease [32]byte

type Offer struct {
	SDP    string
	Cutoff time.Time
	Lease  Lease
}

type Answer struct {
	SDP    string
	Cutoff time.Time
}

type phase uint8

const (
	waiting phase = iota
	offered
	checkedOut
	answered
	sealed
)

type clockSample struct {
	wall    time.Time
	elapsed time.Duration
}

// Rendezvous is a single, volatile signaling slot. Copying it after creation is invalid.
type Rendezvous struct {
	privateStation bool
	operation      sync.Mutex
	mu             sync.Mutex
	intent         Intent
	adapter        Adapter
	commit         Commit
	authorize      Authorize
	now            func() clockSample
	limit          time.Duration
	timer          *time.Timer
	phase          phase
	offer          string
	answer         string
	lease          Lease
}

func NewPrivateStation(intent Intent, adapter Adapter, commit Commit, authorize Authorize) (*Rendezvous, error) {
	r, err := New(intent, adapter, commit, authorize)
	if err == nil {
		r.privateStation = true
	}
	return r, err
}

func New(intent Intent, adapter Adapter, commit Commit, authorize Authorize) (*Rendezvous, error) {
	start := time.Now()
	return newRendezvous(intent, adapter, commit, authorize, func() clockSample {
		now := time.Now()
		return clockSample{wall: now, elapsed: now.Sub(start)}
	})
}

func newRendezvous(intent Intent, adapter Adapter, commit Commit, authorize Authorize, now func() clockSample) (*Rendezvous, error) {
	for _, value := range []string{intent.Tenant, intent.Agent, intent.Binding, intent.Queue, intent.Attempt,
		intent.Interaction, intent.Request, adapter.Grant, adapter.Boot} {
		if !voicewire.IsUUID(value) {
			return nil, ErrUnavailable
		}
	}
	if intent.Revision < 1 || intent.Session == ([32]byte{}) || intent.OfferDigest == ([32]byte{}) ||
		adapter.Leaf == ([32]byte{}) || commit == nil || authorize == nil {
		return nil, ErrUnavailable
	}
	start := now()
	intent.Cutoff = intent.Cutoff.UTC()
	duration := intent.Cutoff.Sub(start.wall.Round(0))
	if duration <= 0 || duration > maxWindow {
		return nil, ErrUnavailable
	}
	r := &Rendezvous{intent: intent, adapter: adapter, commit: commit, authorize: authorize, now: now, limit: start.elapsed + duration}
	r.mu.Lock()
	r.timer = time.AfterFunc(duration, r.Close)
	r.mu.Unlock()
	return r, nil
}

func (r *Rendezvous) matches(intent Intent) bool {
	intent.Cutoff = intent.Cutoff.UTC()
	return intent == r.intent
}

func (r *Rendezvous) current() bool {
	now := r.now()
	if r.phase == sealed || now.elapsed >= r.limit || !now.wall.Round(0).Before(r.intent.Cutoff) {
		r.seal()
		return false
	}
	return true
}

func (r *Rendezvous) allowed(ctx context.Context, action Action) bool {
	return r.checkAuthorization(ctx, action, false)
}

func (r *Rendezvous) checkAuthorization(ctx context.Context, action Action, preserveAnswer bool) bool {
	if !r.current() || ctx.Err() != nil {
		return false
	}
	ctx, cancel := context.WithDeadline(ctx, r.intent.Cutoff)
	defer cancel()
	ok, err := r.checkWithoutStateLock(func() (bool, error) {
		return r.authorize(ctx, Access{Action: action, Intent: r.intent, Adapter: r.adapter})
	})
	if preserveAnswer && (errors.Is(err, ErrAnswerReadUnconfirmed) || (err == nil && ok && ctx.Err() != nil)) {
		// This request receives no SDP. The next read must authorize the same
		// answered phase again under the original cutoff.
		r.current()
		return false
	}
	if err != nil || !ok || ctx.Err() != nil {
		r.seal()
		return false
	}
	return r.current()
}

// Start publishes the exact offer only after a confirmed fresh commit.
func (r *Rendezvous) Start(ctx context.Context, intent Intent, sdp string) error {
	if !r.matches(intent) || !voicewire.BrowserSDP(sdp, false) || sha256.Sum256([]byte(sdp)) != r.intent.OfferDigest {
		return ErrUnavailable
	}
	r.operation.Lock()
	defer r.operation.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.current() || ctx.Err() != nil {
		return ErrUnavailable
	}
	if r.phase != waiting {
		if r.allowed(ctx, Publish) {
			return nil
		}
		return ErrUnavailable
	}
	bounded, cancel := context.WithDeadline(ctx, r.intent.Cutoff)
	defer cancel()
	fresh, err := r.checkWithoutStateLock(func() (bool, error) { return r.commit(bounded, r.intent) })
	if err != nil || !fresh || bounded.Err() != nil || !r.allowed(bounded, Publish) {
		r.seal()
		return ErrUnavailable
	}
	r.offer, r.phase = sdp, offered
	return nil
}

// The operation lock stays held while Stop and cutoff can still clear state.
func (r *Rendezvous) checkWithoutStateLock(check func() (bool, error)) (bool, error) {
	r.mu.Unlock()
	defer r.mu.Lock()
	return check()
}

// Take consumes the offer before returning it, including when delivery is lost.
func (r *Rendezvous) Take(ctx context.Context, intent Intent, adapter Adapter) (Offer, error) {
	if !r.matches(intent) || adapter != r.adapter {
		return Offer{}, ErrUnavailable
	}
	r.operation.Lock()
	defer r.operation.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.phase != offered || !r.allowed(ctx, Checkout) {
		return Offer{}, ErrUnavailable
	}
	if _, err := rand.Read(r.lease[:]); err != nil || r.lease == (Lease{}) || !r.current() {
		r.seal()
		return Offer{}, ErrUnavailable
	}
	result := Offer{SDP: r.offer, Cutoff: r.intent.Cutoff, Lease: r.lease}
	r.offer, r.phase = "", checkedOut
	return result, nil
}

func (r *Rendezvous) AcceptAnswer(ctx context.Context, intent Intent, adapter Adapter, lease Lease, sdp string) error {
	if !r.matches(intent) || adapter != r.adapter || lease == (Lease{}) ||
		(r.privateStation && !voicewire.PrivateBrowserAnswer(sdp)) || (!r.privateStation && !voicewire.BrowserSDP(sdp, true)) {
		return ErrUnavailable
	}
	r.operation.Lock()
	defer r.operation.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if (r.phase != checkedOut && r.phase != answered) || subtle.ConstantTimeCompare(lease[:], r.lease[:]) != 1 || !r.allowed(ctx, StoreAnswer) {
		return ErrUnavailable
	}
	if r.phase == answered && r.answer != sdp {
		return ErrUnavailable
	}
	r.answer, r.phase = sdp, answered
	return nil
}

func (r *Rendezvous) Answer(ctx context.Context, intent Intent) (Answer, error) {
	return r.readAnswer(ctx, intent, false)
}

// AnswerWhileAuthorizationPending preserves an already accepted answer when the
// current read cannot confirm authority. A definitive denial still clears it.
func (r *Rendezvous) AnswerWhileAuthorizationPending(ctx context.Context, intent Intent) (Answer, error) {
	return r.readAnswer(ctx, intent, true)
}

func (r *Rendezvous) readAnswer(ctx context.Context, intent Intent, preserveAnswer bool) (Answer, error) {
	if !r.matches(intent) {
		return Answer{}, ErrUnavailable
	}
	r.operation.Lock()
	defer r.operation.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.phase != answered || !r.checkAuthorization(ctx, ReadAnswer, preserveAnswer) {
		return Answer{}, ErrUnavailable
	}
	return Answer{SDP: r.answer, Cutoff: r.intent.Cutoff}, nil
}

func (r *Rendezvous) LeaseCurrent(ctx context.Context, intent Intent, adapter Adapter, lease Lease) bool {
	if !r.matches(intent) || adapter != r.adapter || lease == (Lease{}) {
		return false
	}
	r.operation.Lock()
	defer r.operation.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.phase == answered && subtle.ConstantTimeCompare(lease[:], r.lease[:]) == 1 && r.allowed(ctx, CheckLease)
}

func (r *Rendezvous) Stop(intent Intent) {
	if r.matches(intent) {
		r.Close()
	}
}

func (r *Rendezvous) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seal()
}

// Live reports whether the original offer is still available to its owner.
func (r *Rendezvous) Live() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.phase != waiting && r.current()
}

func (r *Rendezvous) seal() {
	if r.timer != nil {
		r.timer.Stop()
	}
	r.phase, r.offer, r.answer, r.lease = sealed, "", "", Lease{}
}
