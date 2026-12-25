// Package whatsapp owns the DCH-11 inbox and reply journal. One writer per
// immutable connection. Cloud delivery requires explicit operator configuration.
package whatsapp

import (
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
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"projectpoutinev2/internal/wirejson"
)

type Binding struct{ Tenant, Connection, Business, Phone string }
type Fixture struct {
	mu            sync.Mutex
	binding       Binding
	path          string
	secret, token string
	now           func() time.Time
	active        bool
	lease         *os.File
}
type Message struct {
	ID, Sender, Task, Content, Fingerprint string
	At                                     int64
	Conflict                               bool
}
type conversation struct {
	Task    string
	Last    int64
	Stopped bool
}
type receipt struct {
	Recipient, State string
	At               int64
	Conflict         bool
}
type snapshot struct {
	Binding  Binding
	Inbox    map[string]Message
	Threads  map[string]conversation
	Receipts map[string]receipt
	Sends    map[string]Send
	// Durable staged routing and transcript intents. Keys are stable on replay.
	Outbox map[string]string
	// Consent restrictions outlive transcript expiry and task turnover.
	OptOut     map[string]bool
	PauseUntil int64 `json:",omitempty"`
}

var (
	number         = regexp.MustCompile("^[0-9]{1,64}$")
	id             = regexp.MustCompile("^[a-zA-Z0-9._:-]{1,512}$")
	ErrUnavailable = errors.New("WhatsApp fixture unavailable")
	ErrConflict    = errors.New("WhatsApp request conflicts with prior intent")
	ErrWindow      = errors.New("24-hour reply window closed")
)

func digest(fields ...string) string {
	b, _ := json.Marshal(fields)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func Open(directory string, b Binding, secret, token string, now func() time.Time) (*Fixture, error) {
	if !id.MatchString(b.Tenant) || !id.MatchString(b.Connection) || !number.MatchString(b.Business) || !number.MatchString(b.Phone) || len(secret) < 32 || len(token) < 32 || len(secret)+len(token) > 8192 || now == nil || directory == "" {
		return nil, ErrUnavailable
	}
	f := &Fixture{binding: b, path: filepath.Join(directory, digest(b.Tenant, b.Connection)+".json"), secret: secret, token: token, now: now, active: true}
	lease, err := os.OpenFile(f.path+".lock", os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, ErrUnavailable
	}
	if !lock(lease) {
		lease.Close()
		return nil, ErrUnavailable
	}
	f.lease = lease
	if _, err := f.load(); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
func (f *Fixture) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active = false
	if f.lease == nil {
		return nil
	}
	err := f.lease.Close()
	f.lease = nil
	return err
}
func (f *Fixture) Deactivate() { f.mu.Lock(); defer f.mu.Unlock(); f.active = false }
func (f *Fixture) load() (snapshot, error) {
	if f.lease == nil {
		return snapshot{}, ErrUnavailable
	}
	raw, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return snapshot{Binding: f.binding, Inbox: map[string]Message{}, Threads: map[string]conversation{}, Receipts: map[string]receipt{}, Sends: map[string]Send{}, Outbox: map[string]string{}, OptOut: map[string]bool{}}, nil
	}
	var s snapshot
	if err != nil || json.Unmarshal(raw, &s) != nil || s.Binding != f.binding || s.Inbox == nil || s.Threads == nil || s.Receipts == nil || s.Sends == nil || s.Outbox == nil {
		return snapshot{}, ErrUnavailable
	}
	if s.OptOut == nil {
		s.OptOut = make(map[string]bool)
		for sender, thread := range s.Threads {
			if thread.Stopped {
				s.OptOut[digest(sender)] = true
			}
		}
	}
	return s, nil
}
func (f *Fixture) save(s snapshot) error {
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".wa-")
	if err != nil {
		return ErrUnavailable
	}
	defer os.Remove(tmp.Name())
	err = json.NewEncoder(tmp).Encode(s)
	if err == nil {
		err = tmp.Sync()
	}
	if tmp.Close() != nil || err != nil || os.Rename(tmp.Name(), f.path) != nil || syncParent(filepath.Dir(f.path)) != nil {
		return ErrUnavailable
	}
	return nil
}

type envelope struct {
	Object string
	Entry  []struct {
		ID      string
		Changes []struct {
			Field string
			Value struct {
				Product  string `json:"messaging_product"`
				Metadata struct {
					Phone string `json:"phone_number_id"`
				}
				Messages []json.RawMessage
				Statuses json.RawMessage
			}
		}
	}
}
type statusEvent struct {
	ID, Timestamp, Status string
	Recipient             string `json:"recipient_id"`
	Correlation           string `json:"biz_opaque_callback_data"`
}
type inbound struct {
	ID, From, Timestamp, Type string
	Text                      struct{ Body string }
}

func (f *Fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet {
		q := r.URL.Query()
		ch := q.Get("hub.challenge")
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.active || q.Get("hub.mode") != "subscribe" || !id.MatchString(ch) || !hmac.Equal([]byte(f.token), []byte(q.Get("hub.verify_token"))) {
			w.WriteHeader(403)
			return
		}
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, ch)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(405)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		w.WriteHeader(413)
		return
	}
	mac := hmac.New(sha256.New, []byte(f.secret))
	mac.Write(raw)
	sig := r.Header.Values("X-Hub-Signature-256")
	if len(sig) != 1 || !hmac.Equal([]byte(sig[0]), []byte("sha256="+hex.EncodeToString(mac.Sum(nil)))) {
		w.WriteHeader(403)
		return
	}
	var e envelope
	var fields map[string]json.RawMessage
	if !utf8.Valid(raw) || !wirejson.Decode(raw, &fields) || json.Unmarshal(raw, &e) != nil || e.Object != "whatsapp_business_account" || len(e.Entry) == 0 {
		w.WriteHeader(400)
		return
	}
	w.WriteHeader(f.ingest(e))
}

const retention = 90 * 24 * 3600
const capacity = 2000 // small bounded lab snapshot

func decodeInbound(raw json.RawMessage, now int64) (inbound, int64, bool) {
	var m inbound
	if json.Unmarshal(raw, &m) != nil || !providerID.MatchString(m.ID) || !number.MatchString(m.From) || !id.MatchString(m.Type) {
		return m, 0, false
	}
	at, err := strconv.ParseInt(m.Timestamp, 10, 64)
	return m, at, err == nil && at > 0 && at <= now+300
}

// A signed STOP can only narrow permissions. Find it independently of sibling
// validation, event ordering, deduplication and transcript capacity.
func (f *Fixture) stops(e envelope, now int64) map[string]bool {
	stops := make(map[string]bool)
	for _, entry := range e.Entry {
		if entry.ID != f.binding.Business {
			continue
		}
		for _, change := range entry.Changes {
			v := change.Value
			if change.Field != "messages" || v.Product != "whatsapp" || v.Metadata.Phone != f.binding.Phone {
				continue
			}
			for _, raw := range v.Messages {
				m, at, valid := decodeInbound(raw, now)
				if valid && at > now-retention && m.Type == "text" && utf8.RuneCountInString(m.Text.Body) <= 4096 &&
					strings.EqualFold(strings.TrimSpace(m.Text.Body), "STOP") {
					stops[m.From] = true
				}
			}
		}
	}
	return stops
}

func (f *Fixture) ingest(e envelope) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.active {
		return 403
	}
	now := f.now().Unix()
	stops := f.stops(e, now)
	s, err := f.load()
	if err != nil {
		if len(stops) != 0 {
			f.active = false
		}
		return 503
	}
	s.sweep(now)
	// Commit only restrictions first. Never allow this writer to send using
	// stale consent after a storage error. The provider receives no success ACK.
	changed := false
	for sender := range stops {
		key := digest(sender)
		if !s.OptOut[key] {
			s.OptOut[key] = true
			changed = true
		}
		if thread, ok := s.Threads[sender]; ok && !thread.Stopped {
			thread.Stopped = true
			s.Threads[sender] = thread
			changed = true
		}
	}
	if changed && f.save(s) != nil {
		f.active = false
		return 503
	}
	conflict := false
	for _, entry := range e.Entry {
		if entry.ID != f.binding.Business || len(entry.Changes) == 0 {
			return 403
		}
		for _, change := range entry.Changes {
			v := change.Value
			if change.Field != "messages" || v.Product != "whatsapp" || v.Metadata.Phone != f.binding.Phone {
				return 403
			}
			var statuses []statusEvent
			if len(v.Statuses) != 0 && json.Unmarshal(v.Statuses, &statuses) != nil || len(v.Messages)+len(statuses) == 0 {
				return 400
			}
			for _, raw := range v.Messages {
				m, at, valid := decodeInbound(raw, now)
				if !valid {
					return 400
				}
				if at <= now-retention {
					continue
				}
				content := m.Text.Body
				if m.Type != "text" {
					content = "[Unsupported attachment or message type]"
				} else if strings.TrimSpace(content) == "" || utf8.RuneCountInString(content) > 4096 {
					return 400
				}
				// Normalize key order, hashing unsupported content without retaining URLs.
				var fields map[string]any
				if json.Unmarshal(raw, &fields) != nil {
					return 400
				}
				normalized, _ := json.Marshal(fields)
				fingerprint := digest(string(normalized))
				if old, ok := s.Inbox[m.ID]; ok {
					if old.Fingerprint != fingerprint {
						old.Conflict = true
						s.Inbox[m.ID] = old
						conflict = true
					}
					continue
				}
				thread := s.Threads[m.From]
				if thread.Task == "" && strings.EqualFold(strings.TrimSpace(content), "STOP") {
					// Keep the control receipt without opening an interaction.
					s.Inbox[m.ID] = Message{m.ID, m.From, "", content, fingerprint, at, false}
					continue
				}
				if thread.Task == "" {
					thread.Task = digest(f.binding.Tenant, f.binding.Connection, m.From, m.ID)
					s.Outbox["route/"+thread.Task] = m.ID
				} else if s.Outbox["link/"+thread.Task] != "" {
					// The last assignment may have ended since the previous
					// receipt. Resolve it before exposing this message.
					s.Outbox["pending/"+m.ID] = thread.Task
				}
				thread.Last = max(thread.Last, at)
				thread.Stopped = s.OptOut[digest(m.From)]
				s.Threads[m.From] = thread
				s.Inbox[m.ID] = Message{m.ID, m.From, thread.Task, content, fingerprint, at, false}
				s.Outbox["in/"+m.ID] = thread.Task
			}
			for _, event := range statuses {
				at, err := strconv.ParseInt(event.Timestamp, 10, 64)
				if err != nil || at <= 0 || at > now+300 || !providerID.MatchString(event.ID) || !number.MatchString(event.Recipient) || rank(event.Status) == 0 || len(event.Correlation) > 512 {
					return 400
				}
				if at <= now-retention {
					continue
				}
				old := s.Receipts[event.ID]
				if old.Conflict || old.Recipient != "" && (old.Recipient != event.Recipient || (old.State == "failed" && rank(event.Status) >= 3) || (event.Status == "failed" && rank(old.State) >= 3)) {
					old.Conflict = true
					s.Receipts[event.ID] = old
					conflict = true
					continue
				}
				if rank(event.Status) > rank(old.State) {
					s.Receipts[event.ID] = receipt{event.Recipient, event.Status, at, false}
				}
				if event.Correlation != "" && !s.reconcile(event.Correlation, event.ID, event.Recipient) {
					conflict = true
				}
			}
		}
	}
	if len(s.Inbox)+len(s.Receipts)+len(s.Sends) > capacity || f.save(s) != nil {
		return 503
	}
	if conflict {
		return 409
	}
	return 200
}
func rank(state string) int {
	switch state {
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
func (s snapshot) sweep(now int64) {
	// A route is owned by its live task, not any one transcript entry.
	// Keep the intent addressable when the first message ages out.
	anchors := make(map[string]Message)
	for k, m := range s.Inbox {
		if m.At <= now-retention {
			delete(s.Inbox, k)
			delete(s.Outbox, "in/"+k)
			delete(s.Outbox, "pending/"+k)
			continue
		}
		if a := anchors[m.Task]; a.ID == "" || m.At < a.At || m.At == a.At && m.ID < a.ID {
			anchors[m.Task] = m
		}
	}
	for k, r := range s.Receipts {
		if r.At <= now-retention {
			delete(s.Receipts, k)
		}
	}
	for k, t := range s.Threads {
		key := "route/" + t.Task
		if t.Last <= now-retention {
			delete(s.Threads, k)
			delete(s.Outbox, key)
			delete(s.Outbox, "link/"+t.Task)
		} else if original, ok := s.Outbox[key]; ok && s.Inbox[original].Task != t.Task {
			s.Outbox[key] = anchors[t.Task].ID
		}
	}
	for k, r := range s.Sends {
		if r.At <= now-retention {
			delete(s.Sends, k)
			delete(s.Outbox, "out/"+k)
			delete(s.Outbox, "correlation/"+correlation(r))
		} else if r.State == "sending" && now-r.At >= 120 {
			r.State = "unknown"
			s.Sends[k] = r
		}
	}
}
