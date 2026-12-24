// Package interactiontools is a private, single-writer local workflow fixture.
// The trusted resolver supplies all effective grants, task links and definitions.
// A private snapshot per interaction survives task replacement and process restart.
package interactiontools

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"projectpoutinev2/internal/guardedweb"
)

type Access struct{ Tenant, Interaction, Task, Leg, Generation, Session, User string }
type Facts struct {
	Access            Access
	Role, State       string
	CanEdit, CanPress bool
	Variables         []Variable
	Button            Button
	Completion        Completion
}
type Variable struct {
	ID, Name, Kind                        string
	Reported, Editable, ShowUnset, Secure bool
}
type Button struct {
	ID, Version, Banner, Message, Source string
	Connector                            *guardedweb.Client
}
type Value struct {
	ID, Name, Text string
	Sequence       uint64
	Set, Cleared   bool
}
type Change struct {
	Value                        Value
	EventID, Source, Actor, Task string
	At                           time.Time
}
type Owner struct {
	mu      sync.Mutex
	dir     string
	now     func() time.Time
	resolve func(Access) (Facts, error)
	lease   *os.File
}
type snapshot struct {
	Tenant, Interaction string
	History             []Change
	Effects             map[string]Effect
	Banners             map[string]Banner
	Final               *Plan
	AfterSurvey         []Run
}

var (
	ErrDenied   = errors.New("interaction action unavailable")
	ErrConflict = errors.New("stale or conflicting operation")
	key         = regexp.MustCompile("^[a-zA-Z0-9._:-]{1,128}$")
	uuid        = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
)

func stable(parts ...string) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func Open(dir string, now func() time.Time, resolve func(Access) (Facts, error)) (*Owner, error) {
	if dir == "" || now == nil || resolve == nil {
		return nil, ErrDenied
	}
	file, err := os.OpenFile(filepath.Join(dir, "interactiontools.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, ErrDenied
	}
	if !lock(file) {
		file.Close()
		return nil, ErrDenied
	}
	return &Owner{dir: dir, now: now, resolve: resolve, lease: file}, nil
}
func (o *Owner) Close() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.lease == nil {
		return nil
	}
	err := o.lease.Close()
	o.lease = nil
	return err
}
func (o *Owner) path(a Access) string {
	return filepath.Join(o.dir, stable(a.Tenant, a.Interaction)+".json")
}
func (o *Owner) load(a Access) (Facts, snapshot, error) {
	if o.lease == nil {
		return Facts{}, snapshot{}, ErrDenied
	}
	for _, v := range []string{a.Tenant, a.Interaction, a.Task, a.Leg, a.Generation, a.Session, a.User} {
		if !key.MatchString(v) {
			return Facts{}, snapshot{}, ErrDenied
		}
	}
	facts, err := o.resolve(a)
	if err != nil || facts.Access != a {
		return Facts{}, snapshot{}, ErrDenied
	}
	raw, err := os.ReadFile(o.path(a))
	if errors.Is(err, os.ErrNotExist) {
		return facts, snapshot{Tenant: a.Tenant, Interaction: a.Interaction, Effects: map[string]Effect{}, Banners: map[string]Banner{}}, nil
	}
	var s snapshot
	if err != nil || json.Unmarshal(raw, &s) != nil || s.Tenant != a.Tenant || s.Interaction != a.Interaction || s.Effects == nil || s.Banners == nil {
		return Facts{}, snapshot{}, ErrDenied
	}
	return facts, s, nil
}
func (o *Owner) save(a Access, s snapshot) error {
	file, err := os.CreateTemp(o.dir, ".interaction-")
	if err != nil {
		return ErrDenied
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(s)
	if err == nil {
		err = file.Sync()
	}
	if file.Close() != nil || err != nil || os.Rename(file.Name(), o.path(a)) != nil {
		return ErrDenied
	}
	return nil
}
func (f Facts) active() bool { return f.State == "Active" || f.State == "WrapUp" }
func (v Variable) allowed() bool {
	if !key.MatchString(v.ID) || v.Kind != "text" || v.Secure || !v.Reported || v.Name == "" || len(v.Name) > 200 {
		return false
	}
	for _, name := range []string{v.Name, v.ID} {
		name = strings.ToLower(strings.TrimSpace(name))
		if strings.HasPrefix(name, "system_") || strings.HasPrefix(name, "system.") || strings.HasPrefix(name, "callback.") || strings.HasPrefix(name, "callback_") {
			return false
		}
	}
	return true
}
func (f Facts) find(id string) (Variable, bool) {
	var result Variable
	for _, v := range f.Variables {
		if v.ID == id {
			if result.ID != "" || !v.allowed() {
				return Variable{}, false
			}
			result = v
		}
	}
	return result, result.ID != ""
}
func (s snapshot) current(v Variable) Value {
	for i := len(s.History) - 1; i >= 0; i-- {
		val := s.History[i].Value
		if val.ID == v.ID {
			val.Name = v.Name
			return val
		}
	}
	return Value{ID: v.ID, Name: v.Name}
}

// Write atomically appends an immutable projection event with the next
// interaction-wide sequence. expected is the previous sequence of this field.
func (o *Owner) Write(a Access, id string, value *string, expected uint64) (Value, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	f, s, err := o.load(a)
	v, ok := f.find(id)
	if err != nil || !ok || !f.active() || s.Final != nil || !(f.Role == "service:workflow" || f.Role == "agent" && f.CanEdit && v.Editable) {
		return Value{}, ErrDenied
	}
	old := s.current(v)
	val := Value{ID: id, Name: v.Name, Set: value != nil, Cleared: value == nil}
	if value != nil {
		if !utf8.ValidString(*value) || utf8.RuneCountInString(*value) > 200 || strings.ContainsRune(*value, 0) {
			return Value{}, ErrDenied
		}
		val.Text = *value
	}
	if old.Set == val.Set && old.Text == val.Text && old.Cleared == val.Cleared {
		return old, nil
	}
	if expected != old.Sequence {
		return Value{}, ErrConflict
	}
	if len(s.History) >= 10000 {
		return Value{}, ErrDenied
	}
	val.Sequence = uint64(len(s.History) + 1)
	event := Change{val, stable(a.Tenant, a.Interaction, fmt.Sprint(val.Sequence)), f.Role, a.User, a.Task, o.now().UTC()}
	s.History = append(s.History, event)
	if o.save(a, s) != nil {
		return Value{}, ErrDenied
	}
	return val, nil
}
func (o *Owner) Read(a Access) ([]Value, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	f, s, err := o.load(a)
	if err != nil || !(f.Role == "agent" && f.active() && s.Final == nil || f.Role == "service:workflow" || f.Role == "reporting") {
		return nil, ErrDenied
	}
	var out []Value
	for _, v := range f.Variables {
		if _, ok := f.find(v.ID); !ok {
			continue
		}
		val := s.current(v)
		if f.Role != "agent" || val.Set || v.Editable && v.ShowUnset {
			out = append(out, val)
		}
	}
	return out, nil
}
func (o *Owner) History(a Access, after uint64) ([]Change, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	f, s, err := o.load(a)
	if err != nil || f.Role != "reporting" {
		return nil, ErrDenied
	}
	var out []Change
	for _, event := range s.History {
		if _, ok := f.find(event.Value.ID); ok && event.Value.Sequence > after {
			out = append(out, event)
			if len(out) == 200 {
				break
			}
		}
	}
	return out, nil
}
