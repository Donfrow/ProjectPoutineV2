// Package customapi implements a receive-only, fixed v1 DCH-12 profile for
// synthetic loopback use. An immutable binding owns one exclusive snapshot.
// The service stages routing and transcript intents before acknowledging HTTP.
package customapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type Binding struct{ Tenant, Connector, Account, TaskType string }
type Event struct {
	Kind         string `json:"kind"`
	ID           string `json:"id"`
	Customer     string `json:"customer"`
	Conversation string `json:"conversation,omitempty"`
	At           int64  `json:"timestamp"`
	Text         string `json:"text,omitempty"`
	Status       string `json:"status,omitempty"`
}
type Envelope struct {
	Version   int     `json:"version"`
	Recipient string  `json:"recipient"`
	Events    []Event `json:"events"`
}
type Receipt struct {
	Event Event
	Task  string
}
type snapshot struct {
	Binding   Binding
	Messages  map[string]Receipt
	Status    map[string]Event
	Conflicts map[string]int64
	Outbox    map[string]string
	Minute    int64
	Used      int
}
type Fixture struct {
	mu    sync.Mutex
	b     Binding
	path  string
	key   []byte
	lease *os.File
	now   func() time.Time
	// Trusted active tenant, entitlement, connection and task type lookup.
	enabled func(Binding) bool
}

var (
	id             = regexp.MustCompile("^[a-zA-Z0-9_:-][a-zA-Z0-9._:-]{0,511}$")
	task           = regexp.MustCompile("^[a-z][a-z0-9_]{0,63}$")
	ErrUnavailable = errors.New("custom API fixture unavailable")
)

const maxBatch = 32
const rate = 64
const retention = 90 * 86400

func hash(parts ...string) string {
	b, _ := json.Marshal(parts)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func Open(dir string, b Binding, key []byte, now func() time.Time, enabled func(Binding) bool) (*Fixture, error) {
	if dir == "" || len(key) < 32 || len(key) > 8192 || now == nil || enabled == nil || !id.MatchString(b.Tenant) || !id.MatchString(b.Connector) || !id.MatchString(b.Account) || !task.MatchString(b.TaskType) {
		return nil, ErrUnavailable
	}
	path := filepath.Join(dir, hash(b.Tenant, b.Connector)+".json")
	file, err := os.OpenFile(path+".lock", os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, ErrUnavailable
	}
	if !lock(file) {
		file.Close()
		return nil, ErrUnavailable
	}
	f := &Fixture{b: b, key: bytes.Clone(key), now: now, enabled: enabled, path: path, lease: file}
	s, err := f.load()
	if err != nil || f.save(s) != nil {
		f.Close()
		return nil, ErrUnavailable
	}
	return f, nil
}
func (f *Fixture) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lease == nil {
		return nil
	}
	err := f.lease.Close()
	f.lease = nil
	return err
}
func (f *Fixture) load() (snapshot, error) {
	data, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return snapshot{Binding: f.b, Messages: map[string]Receipt{}, Status: map[string]Event{}, Conflicts: map[string]int64{}, Outbox: map[string]string{}}, nil
	}
	var s snapshot
	if err != nil || json.Unmarshal(data, &s) != nil || s.Binding != f.b || s.Messages == nil || s.Status == nil || s.Conflicts == nil || s.Outbox == nil {
		return snapshot{}, ErrUnavailable
	}
	return s, nil
}
func (f *Fixture) save(s snapshot) error {
	file, err := os.CreateTemp(filepath.Dir(f.path), ".custom-")
	if err != nil {
		return ErrUnavailable
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(s)
	if err == nil {
		err = file.Sync()
	}
	if file.Close() != nil || err != nil || os.Rename(file.Name(), f.path) != nil {
		return ErrUnavailable
	}
	return nil
}
func (b Binding) Path() string { return "/webhooks/custom-api/" + b.Tenant + "/" + b.Connector }

func (f *Fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != "POST" || r.URL.RequestURI() != f.b.Path() {
		w.WriteHeader(404)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	mac := hmac.New(sha256.New, f.key)
	fmt.Fprintf(mac, "v1\nPOST\n%s\n%s\n%s\n", f.b.Path(), f.b.Account, f.b.TaskType)
	mac.Write(raw)
	sig := r.Header.Values("X-Custom-Signature")
	if len(sig) != 1 || !hmac.Equal([]byte(sig[0]), []byte("sha256="+hex.EncodeToString(mac.Sum(nil)))) {
		w.WriteHeader(403)
		return
	}
	var envelope Envelope
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if !utf8.Valid(raw) || decoder.Decode(&envelope) != nil || decoder.Decode(new(any)) != io.EOF || envelope.Version != 1 || len(envelope.Events) == 0 || len(envelope.Events) > maxBatch || !uniqueFields(raw) {
		w.WriteHeader(400)
		return
	}
	if envelope.Recipient != f.b.Account {
		w.WriteHeader(403)
		return
	}
	status := f.commit(envelope.Events)
	if status == 429 {
		w.Header().Set("Retry-After", "60")
	}
	w.WriteHeader(status)
}

// The standard decoder accepts duplicate and mixed-case keys. The signed
// v1 profile requires one unambiguous spelling of each field.
func uniqueFields(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	var value func(int) bool
	value = func(depth int) bool {
		if depth > 4 {
			return false
		}
		token, err := d.Token()
		if err != nil || token == nil {
			return false
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return true
		}
		seen := map[string]bool{}
		for d.More() {
			if delim == '{' {
				name, err := d.Token()
				key, ok := name.(string)
				if err != nil || !ok || key == "" || seen[key] {
					return false
				}
				// encoding/json folds Unicode aliases of ASCII field names.
				for _, ch := range key {
					if ch < 'a' || ch > 'z' {
						return false
					}
				}
				seen[key] = true
			}
			if !value(depth + 1) {
				return false
			}
		}
		_, err = d.Token()
		return err == nil
	}
	return value(0)
}
func rank(s string) int {
	switch s {
	case "sent":
		return 1
	case "failed":
		return 2
	case "delivered":
		return 3
	case "read":
		return 4
	}
	return 0
}
func (e Event) valid(now int64) bool {
	if !id.MatchString(e.ID) || !id.MatchString(e.Customer) || e.Conversation != "" && !id.MatchString(e.Conversation) || e.At <= 0 || e.At > now+300 {
		return false
	}
	switch e.Kind {
	case "message":
		return e.Status == "" && strings.TrimSpace(e.Text) != "" && utf8.RuneCountInString(e.Text) <= 4096
	case "status":
		return e.Text == "" && id.MatchString(e.Status)
	}
	return false
}
func (s snapshot) sweep(now int64) {
	for k, m := range s.Messages {
		if m.Event.At <= now-retention {
			delete(s.Messages, k)
			delete(s.Outbox, "in/"+k)
			delete(s.Outbox, "route/"+m.Task)
			delete(s.Outbox, "link/"+m.Task)
		}
	}
	for k, e := range s.Status {
		if e.At <= now-retention {
			delete(s.Status, k)
		}
	}
	for k, at := range s.Conflicts {
		if at <= now-retention {
			delete(s.Conflicts, k)
		}
	}
}
func (f *Fixture) commit(batch []Event) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lease == nil || !f.enabled(f.b) {
		return 403
	}
	now := f.now().Unix()
	for _, e := range batch {
		if !e.valid(now) {
			return 400
		}
	}
	s, err := f.load()
	if err != nil {
		return 503
	}
	before := len(s.Messages) + len(s.Status) + len(s.Conflicts)
	s.sweep(now)
	if now/60 > s.Minute {
		s.Minute = now / 60
		s.Used = 0
	}
	changed := before != len(s.Messages)+len(s.Status)+len(s.Conflicts)
	for _, e := range batch {
		if e.At <= now-retention {
			continue
		}
		if s.Conflicts[e.Kind+"/"+e.ID] != 0 {
			return 409
		}
		conflict := false
		switch e.Kind {
		case "message":
			if status, ok := s.Status[e.ID]; ok && (status.Customer != e.Customer || status.Conversation != e.Conversation) {
				conflict = true
				break
			}
			if prior, ok := s.Messages[e.ID]; ok {
				if prior.Event == e {
					continue
				}
				conflict = true
			} else {
				task := hash(f.b.Tenant, f.b.Connector, f.b.TaskType, e.Customer, e.Conversation, e.ID)
				s.Messages[e.ID] = Receipt{e, task}
				s.Outbox["route/"+task] = e.ID
				s.Outbox["in/"+e.ID] = task
			}
		case "status":
			if rank(e.Status) == 0 {
				continue
			}
			if message, ok := s.Messages[e.ID]; ok && (message.Event.Customer != e.Customer || message.Event.Conversation != e.Conversation) {
				conflict = true
				break
			}
			prior := s.Status[e.ID]
			if prior.ID != "" && (prior.Customer != e.Customer || prior.Conversation != e.Conversation || prior.Status == "failed" && rank(e.Status) >= 3 || e.Status == "failed" && rank(prior.Status) >= 3) {
				conflict = true
			} else if rank(prior.Status) >= rank(e.Status) {
				continue
			} else {
				s.Status[e.ID] = e
			}
		}
		if conflict {
			// Reject the batch without committing its prefix. Persist only the safe
			// quarantine identity, even on a conflict within a single delivery.
			original, err := f.load()
			if err != nil {
				return 503
			}
			original.sweep(now)
			original.Conflicts[e.Kind+"/"+e.ID] = now
			if len(original.Conflicts) > 2048 || f.save(original) != nil {
				return 503
			}
			return 409
		}
		s.Used++
		changed = true
		if s.Used > rate {
			return 429
		}
	}
	if len(s.Messages)+len(s.Status) > 2048 {
		return 503
	}
	if changed && f.save(s) != nil {
		return 503
	}
	return 200
}

// Lookup is service-only. The current binding must remain entitled.
func (f *Fixture) Lookup(b Binding, messageID string) (Receipt, Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lease == nil || b != f.b || !f.enabled(b) {
		return Receipt{}, Event{}, ErrUnavailable
	}
	s, err := f.load()
	if err != nil {
		return Receipt{}, Event{}, ErrUnavailable
	}
	s.sweep(f.now().Unix())
	m, ok := s.Messages[messageID]
	if !ok || s.Conflicts["message/"+messageID] != 0 {
		return Receipt{}, Event{}, ErrUnavailable
	}
	status := s.Status[messageID]
	if status.Customer != m.Event.Customer || status.Conversation != m.Event.Conversation || s.Conflicts["status/"+messageID] != 0 {
		status = Event{}
	}
	return m, status, nil
}
