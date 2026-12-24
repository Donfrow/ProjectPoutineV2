// Package voicemailreturn owns the single-use recipient dial in the isolated
// voicemail lab. Only the trusted archive/session adapter supplies Archive.
// There is no user-supplied destination or retry after an uncertain dispatch.
package voicemailreturn

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

var ErrUnavailable = errors.New("voicemail return unavailable")
var processID = rand.Text()
var uuid = regexp.MustCompile("^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")

func valid(ids ...string) bool {
	for _, id := range ids {
		if !uuid.MatchString(id) || id == "00000000-0000-0000-0000-000000000000" {
			return false
		}
	}
	return true
}

type Assignment struct {
	Tenant, Interaction, Archive, Queue, Agent, Session, Acceptance string
}
type Archive struct {
	Assignment
	Finalized, Assigned, ActiveSession bool
	Expires                            time.Time
	// Opaque identity from the sealed archive, mapped only to a local SIP fixture.
	Recipient string
}
type Pair struct{ Attempt, RecipientLeg string }
type Entry struct {
	Process string
	Assignment
	Pair
	Recipient, AgentLeg, State string
	At, Deadline               time.Time
}
type Owner struct {
	Directory string
	Resolve   func(Assignment) (Archive, error)
	Now       func() time.Time
}

func (o Owner) current(a Assignment, now time.Time) (Archive, error) {
	if !valid(a.Tenant, a.Interaction, a.Archive, a.Queue, a.Agent, a.Session, a.Acceptance) || now.IsZero() {
		return Archive{}, ErrUnavailable
	}
	s, e := o.Resolve(a)
	if e != nil || s.Assignment != a || !s.ActiveSession || !s.Assigned || !s.Finalized || !valid(s.Recipient) || !now.Before(s.Expires) {
		return Archive{}, ErrUnavailable
	}
	return s, nil
}

// Each step exclusively creates its own slot. A torn slot fails closed.
// The directory belongs to a single private lab, with process restart support.
func (o Owner) slot(a Assignment, n int) string {
	k := sha256.Sum256([]byte(a.Tenant + "/" + a.Archive))
	return filepath.Join(o.Directory, fmt.Sprintf("%x.%d", k, n))
}
func (o Owner) append(e Entry, n int) error {
	f, err := os.OpenFile(o.slot(e.Assignment, n), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return ErrUnavailable
	}
	err = json.NewEncoder(f).Encode(e)
	if err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil {
		return ErrUnavailable
	}
	return nil
}

// Claim is the only method granting permission to originate. Never use a
// recovered entry as authority to dial. Absent exact proof, keep it fenced.
func (o Owner) Claim(a Assignment, p Pair) (Entry, error) {
	now := o.Now().UTC()
	s, err := o.current(a, now)
	if err != nil || !valid(p.Attempt, p.RecipientLeg) || p.Attempt == p.RecipientLeg || o.Directory == "" {
		return Entry{}, ErrUnavailable
	}
	if _, err := os.Stat(o.slot(a, 0)); !errors.Is(err, os.ErrNotExist) || !o.reserve(p.Attempt) || !o.reserve(p.RecipientLeg) {
		return Entry{}, ErrUnavailable
	}
	e := Entry{Assignment: a, Pair: p, At: now, Deadline: now.Add(4 * time.Second), State: "pending", Recipient: s.Recipient}
	e.Process = processID
	if s.Expires.Before(e.Deadline) {
		e.Deadline = s.Expires
	}
	if o.append(e, 0) != nil {
		return Entry{}, ErrUnavailable
	}
	return e, nil
}

// Even an interrupted reservation burns its identifiers. Never alias a late
// native event to a different archive or reuse a recipient as a station.
func (o Owner) reserve(id string) bool {
	return os.Mkdir(filepath.Join(o.Directory, "used-"+id), 0700) == nil
}

func (o Owner) history(a Assignment, p Pair) ([]Entry, error) {
	var h []Entry
	if o.Directory == "" || !valid(a.Tenant, a.Archive) {
		return nil, ErrUnavailable
	}
	for n := 0; n < 5; n++ {
		data, err := os.ReadFile(o.slot(a, n))
		if errors.Is(err, os.ErrNotExist) && n > 0 {
			break
		}
		var e Entry
		if err != nil || json.Unmarshal(data, &e) != nil || e.Assignment != a || e.Pair != p || e.At.IsZero() {
			return nil, ErrUnavailable
		}
		h = append(h, e)
	}
	return h, nil
}

func (o Owner) Status(a Assignment, p Pair) (Entry, error) {
	now := o.Now()
	s, err := o.current(a, now)
	if err != nil {
		return Entry{}, err
	}
	h, err := o.history(a, p)
	if err != nil {
		return Entry{}, err
	}
	e := h[len(h)-1]
	if e.Recipient != s.Recipient {
		return Entry{}, ErrUnavailable
	}
	if (e.State == "pending" || e.State == "waiting" || e.State == "joining") && (e.Process != processID || !now.Before(e.Deadline)) {
		e.State = "unknown"
	}
	return e, nil
}

// Observe consumes trusted switch facts. Only the paired bridge counts as
// pickup. "drained" requires independent terminal proof for all issued legs.
// An unknown outcome blocks new effects even after process restart.
func (o Owner) Observe(a Assignment, p Pair, event, agentLeg string) error {
	h, err := o.history(a, p)
	if err != nil {
		return err
	}
	e := h[len(h)-1]
	now := o.Now().UTC()
	if now.Before(e.At) {
		return ErrUnavailable
	}
	var expiry time.Time
	if event != "drained" && event != "no-answer" && event != "unknown" {
		s, err := o.current(a, now)
		if err != nil || e.Process != processID || s.Recipient != e.Recipient || !now.Before(e.Deadline) {
			return ErrUnavailable
		}
		expiry = s.Expires
	}
	switch event {
	case "waiting":
		if e.State != "pending" || agentLeg != "" {
			return ErrUnavailable
		}
		e.Deadline = now.Add(5 * time.Second)
		if expiry.Before(e.Deadline) {
			e.Deadline = expiry
		}
	case "joining":
		if e.State != "waiting" || !valid(agentLeg) || agentLeg == p.RecipientLeg || agentLeg == p.Attempt {
			return ErrUnavailable
		}
		if !o.reserve(agentLeg) {
			return ErrUnavailable
		}
		e.AgentLeg = agentLeg
	case "connected":
		if e.State != "joining" || agentLeg != e.AgentLeg {
			return ErrUnavailable
		}
	case "no-answer":
		if e.State != "pending" || agentLeg != "" {
			return ErrUnavailable
		}
	case "unknown":
		if (e.State != "pending" && e.State != "waiting" && e.State != "joining") || agentLeg != e.AgentLeg {
			return ErrUnavailable
		}
	case "drained":
		if e.State == "drained" || e.State == "no-answer" || agentLeg != e.AgentLeg {
			return ErrUnavailable
		}
	default:
		return ErrUnavailable
	}
	e.State = event
	e.At = now
	return o.append(e, len(h))
}
