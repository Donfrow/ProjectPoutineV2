package recordingevidence

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Owner is the single writer for one private disposable lab directory.
// Only trusted local adapters register segments, refresh access, or purge.
// Access snapshots deliberately do not survive restart.
type Owner struct {
	mu      sync.Mutex
	dir     string
	now     func() time.Time
	access  map[Request]Facts
	closed  bool
	replace func(string, string) error
}

type recording struct {
	Segment Segment
	Consent Consent
	Media   Media
	Audio   []byte
	Listens []AuditIdentity
}

func NewOwner(dir string, now func() time.Time) (*Owner, error) {
	if dir == "" || now == nil {
		return nil, ErrUnavailable
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return &Owner{replace: os.Rename, dir: dir, now: now, access: make(map[Request]Facts)}, nil
}

func (o *Owner) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = true
	clear(o.access)
	return nil
}

// SetAccess replaces the entire trusted snapshot for this session and segment.
// Missing grants revoke access. The stored consent and media cannot be overridden.
func (o *Owner) SetAccess(f Facts) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.closed {
		o.access[Request{f.Segment.Scope, f.Session.ID}] = Facts{Session: f.Session, Assignment: f.Assignment, QueueGrant: f.QueueGrant, Listen: f.Listen}
	}
}

func (o *Owner) path(s Scope) string {
	key, _ := json.Marshal(s)
	return filepath.Join(o.dir, fmt.Sprintf("%x.json", sha256.Sum256(key)))
}

func (o *Owner) load(s Scope) (recording, error) {
	var r recording
	if o.closed || !s.valid() {
		return r, ErrUnavailable
	}
	data, err := os.ReadFile(o.path(s))
	if err != nil || json.Unmarshal(data, &r) != nil || r.Segment.Scope != s || r.Media.Scope != s || r.Consent.Scope != s {
		return recording{}, ErrUnavailable
	}
	return r, nil
}

// The snapshot contains both the bytes and their access state. A failed
// replacement never publishes new audio or a partially written audit.
func (o *Owner) save(r recording) error {
	f, err := os.CreateTemp(o.dir, ".recording-")
	if err != nil {
		return ErrUnavailable
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(r)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || o.replace(f.Name(), o.path(r.Segment.Scope)) != nil {
		return ErrUnavailable
	}
	return nil
}

func (o *Owner) Register(s Segment, c Consent, retainedUntil time.Time) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	now := o.now()
	if o.closed || !s.Scope.valid() || !s.valid() || !c.covers(s, now) || !now.Before(retainedUntil) || !s.EndedAt.Before(retainedUntil) {
		return ErrUnavailable
	}
	if _, err := os.Stat(o.path(s.Scope)); !errors.Is(err, os.ErrNotExist) {
		return ErrUnavailable
	}
	return o.save(recording{Segment: s, Consent: c, Media: Media{Scope: s.Scope, Synthetic: true, Private: true, Bound: true, RetainedUntil: retainedUntil}})
}

func (o *Owner) Finalize(s Scope, pcmu []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r, err := o.load(s)
	now := o.now()
	if err != nil || len(pcmu) == 0 || len(pcmu) > 8<<20 || r.Media.Tombstoned || !r.Consent.RevokedAt.IsZero() || now.Before(r.Segment.EndedAt) || !now.Before(r.Media.RetainedUntil) {
		return ErrUnavailable
	}
	if r.Media.Finalized {
		if bytes.Equal(r.Audio, pcmu) {
			return nil
		}
		return ErrUnavailable
	}
	r.Media.Finalized = true
	r.Media.FinalizedAt = now
	r.Audio = pcmu
	return o.save(r)
}

func (o *Owner) RevokeConsent(s Scope) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r, err := o.load(s)
	if err != nil {
		return err
	}
	if r.Consent.RevokedAt.IsZero() {
		r.Consent.RevokedAt = o.now()
		r.Consent.Granted = false
	}
	return o.save(r)
}

func (o *Owner) Purge(s Scope) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r, err := o.load(s)
	if err != nil || r.Media.Tombstoned {
		return err
	}
	r.Media.Tombstoned = true
	r.Media.PurgedAt = o.now()
	r.Audio = nil
	return o.save(r)
}

func (o *Owner) facts(req Request, r recording, now time.Time) Facts {
	f := o.access[req]
	f.Segment, f.Media, f.Consent = r.Segment, r.Media, r.Consent
	// These two records are loaded from this owner under its write lock.
	f.Media.Observation = Observation{now, now.Add(time.Second)}
	f.Consent.Observation = f.Media.Observation
	return f
}

func (o *Owner) Play(req Request) ([]byte, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	r, err := o.load(req.Scope)
	if err != nil || len(r.Audio) == 0 || len(r.Listens) >= 4096 {
		return nil, ErrUnavailable
	}
	now := o.now()
	id, err := Authorize(req, o.facts(req, r, now), now)
	if err != nil {
		return nil, err
	}
	r.Listens = append(r.Listens, id)
	if err = o.save(r); err != nil {
		return nil, err
	}
	return r.Audio, nil
}

// WithReview serializes a trusted local Quality transaction with revocation
// and purge. Agents can access their own feedback only, never media here.
// The transaction may not call back into the owner.
func (o *Owner) WithReview(req Request, run func(Session, Segment, time.Time) error) error {
	return o.withReview(req, true, run)
}

// WithFeedback checks the same current identity and historical queue scope
// without requiring audio. Feedback and appeals can outlive retention.
func (o *Owner) WithFeedback(req Request, run func(Session, Segment, time.Time) error) error {
	return o.withReview(req, false, run)
}

func (o *Owner) withReview(req Request, requireMedia bool, run func(Session, Segment, time.Time) error) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	r, err := o.load(req.Scope)
	if err != nil {
		return ErrUnavailable
	}
	now := o.now()
	f := o.facts(req, r, now)
	switch f.Session.Role {
	case Quality:
		if !f.Session.matches(req, now) || !r.Segment.valid() || !f.QueueGrant.covers(f.Session, r.Segment.OriginalQueueID, now) || f.Session.UserID == r.Segment.AgentID {
			return ErrUnavailable
		}
		if requireMedia {
			if _, err := Authorize(req, f, now); err != nil || len(r.Audio) == 0 {
				return ErrUnavailable
			}
		}
	case Agent:
		if !f.Session.matches(req, now) || f.Session.UserID != r.Segment.AgentID {
			return ErrUnavailable
		}
	default:
		return ErrUnavailable
	}
	return run(f.Session, r.Segment, now)
}
