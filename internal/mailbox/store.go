// Package mailbox defaults to a single-mailbox loopback adapter. The private directory
// belongs to a trusted worker. Refresh config and assignment through its owner.
package mailbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"projectpoutinev2/internal/routing"
)

var (
	Denied   = errors.New("mail unavailable")
	Conflict = errors.New("request changed")
	Invalid  = errors.New("invalid mail")
	Disabled = errors.New("SMTP replies are disabled")
	Busy     = errors.New("mailbox already owned")
	address  = regexp.MustCompile("^[A-Za-z0-9._+-]{1,64}@[A-Za-z0-9.-]{1,120}[.]invalid$")
	id       = regexp.MustCompile("^<[A-Za-z0-9._+-]{1,80}@[A-Za-z0-9.-]{1,120}>$")
	key      = regexp.MustCompile("^[A-Za-z0-9_-]{1,80}$")
)

type Config struct {
	Provider                                             bool
	IMAPServerName, SMTPServerName                       string
	Tenant, Mailbox, Address, User, Password, IMAP, SMTP string
	Baseline                                             time.Time
	Roots                                                *x509.CertPool
	// Assigned must check the authoritative current assignment, not a request body.
	Assigned func(task, agent string) bool
	Router   *routing.Store
	Queue    string
}
type Store struct {
	cfg    Config
	state  snapshot
	file   *os.File
	path   string
	gate   chan struct{}
	fenced bool
}
type Message struct {
	Task, Thread, ID, Parent, From, Subject, Text string
	ReceiveOnly                                   bool   `json:"receiveOnly,omitempty"`
	PendingDelivery                               bool   `json:"pendingDelivery,omitempty"`
	LastReplyStatus                               string `json:"lastReplyStatus,omitempty"`
}
type Receipt struct{ Digest, Task, Outcome string }
type Intent struct{ Task, Kind, MessageID string }
type Reply struct {
	Task, Actor, RequestID, Text, Subject, Parent, To, MessageID, Status string
}
type snapshot struct {
	Identity, Source string
	Epoch, Cursor    uint32
	Messages         []Message
	Receipts         map[string]Receipt
	Outbox           []Intent
	Replies          map[string]Reply
	LastReply        map[string]string
	Failures         map[string]int
	Routed           map[string]string
}

func digest(v ...string) string {
	raw, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func Open(dir string, c Config) (*Store, error) {
	if !key.MatchString(c.Tenant) || !key.MatchString(c.Mailbox) || c.Roots == nil || c.Baseline.IsZero() || (c.Router == nil && c.Assigned == nil) || (c.Router != nil && c.Queue == "") {
		return nil, Invalid
	}
	if c.Provider {
		if ValidateProvider(c) != nil {
			return nil, Invalid
		}
		c.Roots = c.Roots.Clone()
	} else if !address.MatchString(c.Address) || !key.MatchString(c.User) || !key.MatchString(c.Password) || c.IMAPServerName != "" || c.SMTPServerName != "" {
		return nil, Invalid
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "owner"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if !lock(f) {
		f.Close()
		return nil, Busy
	}
	s := &Store{cfg: c, path: filepath.Join(dir, "mail.json"), file: f, gate: make(chan struct{}, 1)}
	ident := digest(c.Tenant, c.Mailbox, c.Address)
	if c.Provider {
		ident = digest("provider-v1", ident, c.User, c.Queue, c.IMAPServerName)
	}
	src := digest(c.IMAP, c.User, c.Baseline.UTC().Truncate(time.Second).String())
	var x snapshot
	data, err := os.ReadFile(s.path)
	if err == nil {
		if json.Unmarshal(data, &x) != nil || x.Identity != ident || x.Source == "" || x.Receipts == nil || x.Replies == nil || x.Failures == nil {
			f.Close()
			return nil, Denied
		}
		if x.Source != src {
			x.Source = src
			x.Cursor = 0
			x.Epoch = 0
		}
	} else if !os.IsNotExist(err) {
		f.Close()
		return nil, err
	} else {
		x = snapshot{Identity: ident, Source: src, Receipts: map[string]Receipt{}, Replies: map[string]Reply{}, Failures: map[string]int{}}
	}
	if err := s.commit(x); err != nil {
		f.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) enter(ctx context.Context) error {
	select {
	case s.gate <- struct{}{}:
		if s.file == nil || s.fenced {
			s.leave()
			return Denied
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *Store) leave() { <-s.gate }
func (s *Store) Close() error {
	s.gate <- struct{}{}
	defer s.leave()
	if s.file == nil {
		return nil
	}
	e := s.file.Close()
	s.file = nil
	return e
}
func (s *Store) copy() snapshot {
	var x snapshot
	b, _ := json.Marshal(s.state)
	if json.Unmarshal(b, &x) != nil {
		panic("mailbox invariant")
	}
	return x
}
func (s *Store) commit(x snapshot) error {
	return s.commitWithSync(x, syncMailboxDirectory)
}

func syncMailboxDirectory(dir string) error {
	if runtime.GOOS == "windows" {
		// Windows does not support Sync on an ordinary directory handle.
		return nil
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func (s *Store) commitWithSync(x snapshot, syncDir func(string) error) error {
	if s.fenced {
		return Denied
	}
	raw, err := json.Marshal(x)
	if err != nil || len(raw) > 32<<20 {
		return Invalid
	}
	f, err := os.CreateTemp(filepath.Dir(s.path), "mail-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if f.Close() != nil || err != nil || os.Rename(f.Name(), s.path) != nil {
		return Denied
	}
	if syncDir(filepath.Dir(s.path)) != nil {
		// The new name is visible but its durability is unknown. Keep the
		// writer lock and refuse work until a reopen reads and syncs the file.
		s.fenced = true
		return Denied
	}
	s.state = x
	return nil
}
func safe(text string, n int) bool {
	return len(text) <= n && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}
func parse(raw []byte, provider bool) (Message, error) {
	if len(raw) > 10<<20 || !utf8.Valid(raw) || bytes.ContainsRune(raw, 0) {
		return Message{}, Invalid
	}
	header, body, ok := bytes.Cut(raw, []byte("\r\n\r\n"))
	if !ok || len(header) > 32768 || len(body) > 1<<20 {
		return Message{}, Invalid
	}
	for _, line := range bytes.Split(header, []byte("\r\n")) {
		if len(line) > 998 || bytes.ContainsAny(line, "\r\n") {
			return Message{}, Invalid
		}
	}
	m, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Message{}, Invalid
	}
	h := m.Header
	for name, values := range h {
		if provider && !criticalHeader(name) {
			continue
		}
		if len(values) != 1 {
			return Message{}, Invalid
		}
	}
	if provider {
		return parseProvider(h, body)
	}
	// Deliberately narrow fixture: plain UTF-8 only, no HTML or attachments.
	typ := strings.ToLower(h.Get("Content-Type"))
	if typ != "" && typ != "text/plain" && typ != "text/plain; charset=utf-8" || h.Get("Content-Disposition") != "" || h.Get("Content-Transfer-Encoding") != "" {
		return Message{}, Invalid
	}
	msg := Message{ID: h.Get("Message-ID"), From: h.Get("From"), Subject: h.Get("Subject"), Parent: h.Get("In-Reply-To"), Text: string(body)}
	if !id.MatchString(msg.ID) || !address.MatchString(msg.From) || !safe(msg.Subject, 250) || msg.Parent != "" && !id.MatchString(msg.Parent) {
		return Message{}, Invalid
	}
	if msg.Parent == "" {
		refs := strings.Fields(h.Get("References"))
		if len(refs) > 0 {
			msg.Parent = refs[len(refs)-1]
			if !id.MatchString(msg.Parent) {
				return Message{}, Invalid
			}
		}
	}
	return msg, nil
}

// Accept is called only by the authenticated IMAP adapter. Verified is the
// fixture server's envelope participant assertion, never an RFC header.
func (s *Store) accept(ctx context.Context, uid uint32, raw []byte, verified string) (bool, error) {
	x := s.copy()
	msg, err := parse(raw, s.cfg.Provider)
	delivery := fmt.Sprintf("%d/%d", x.Epoch, uid)
	fingerprint := digest(verified, string(raw))
	outcome := "accepted"
	if err != nil {
		x.Failures[delivery]++
		if x.Failures[delivery] < 3 {
			return false, s.commit(x)
		}
		outcome = "failed"
	} else if old, ok := x.Receipts[msg.ID]; ok {
		if old.Digest != fingerprint {
			outcome = "conflict"
		} else {
			x.Cursor = uid
			return old.Outcome == "accepted", s.commit(x)
		}
	} else if (!s.cfg.Provider && verified != msg.From) || strings.EqualFold(msg.From, s.cfg.Address) {
		outcome = "quarantined"
	}
	if outcome == "accepted" {
		msg.Task = digest(x.Identity, msg.ID)
		msg.Thread = msg.Task
		if msg.Parent != "" {
			outcome = "quarantined"
			parent := msg.Parent
			// From alone is not authenticated by IMAP. Require a reference to
			// an outbound message actually sent to that participant.
			participant := verified
			for _, r := range x.Replies {
				if r.MessageID == parent && r.Status == "sent" {
					if s.cfg.Provider && r.To == msg.From {
						participant = r.To
					}
					parent = r.Parent
					break
				}
			}
			for _, prev := range x.Messages {
				if prev.ID == parent && prev.From == participant {
					msg.Task = prev.Task
					msg.Thread = prev.Thread
					// A reply to an older ancestor still belongs to the latest
					// live task in this verified participant's thread.
					for j := len(x.Messages) - 1; j >= 0; j-- {
						if x.Messages[j].Thread == prev.Thread && x.Messages[j].From == participant {
							msg.Task = x.Messages[j].Task
							break
						}
					}
					if s.cfg.Router != nil {
						// Defer this UID until the pending enqueue has been
						// reconciled, even if its confirmation was lost.
						if x.Routed[msg.Task] == "" {
							return false, Busy
						}
						work, _, e := s.cfg.Router.MailboxWork(ctx, s.cfg.Tenant, s.cfg.Queue, msg.Task)
						if e != nil || work.ID != x.Routed[msg.Task] {
							return false, Denied
						}
						switch work.State {
						case "completed", "abandoned":
							msg.Task = digest(x.Identity, msg.ID)
						case "pending", "offered", "active", "wrap_up":
						default:
							return false, Denied
						}
					}
					outcome = "accepted"
					break
				}
			}
		}
	}
	if outcome == "accepted" {
		kind := "route"
		if msg.Parent != "" && msg.Task != digest(x.Identity, msg.ID) {
			kind = "message.reply_received"
		}
		x.Messages = append(x.Messages, msg)
		x.Outbox = append(x.Outbox, Intent{msg.Task, kind, msg.ID})
	}
	rid := msg.ID
	if outcome == "failed" || outcome == "conflict" {
		rid = delivery
	}
	x.Receipts[rid] = Receipt{fingerprint, msg.Task, outcome}
	x.Cursor = uid
	return outcome == "accepted", s.commit(x)
}

func (s *Store) Read(ctx context.Context, tenant, agent, task string) ([]Message, error) {
	if err := s.enter(ctx); err != nil {
		return nil, err
	}
	defer s.leave()
	task = s.resolveTask(task)
	if tenant != s.cfg.Tenant || s.assignment(ctx, task, agent) == 0 {
		return nil, Denied
	}
	var msgs []Message
	for _, m := range s.state.Messages {
		if m.Task == task {
			msgs = append(msgs, m)
		}
	}
	if len(msgs) == 0 {
		return nil, Denied
	}
	// The same task-wide fence applies after reassignment. Reveal only the
	// blocked state to a successor, never another actor's request or receipt.
	msgs[0].PendingDelivery = s.state.pendingDelivery(task)
	if last, ok := s.state.Replies[s.state.LastReply[digest(task, agent)]]; ok && last.Task == task && last.Actor == agent {
		msgs[0].LastReplyStatus = last.Status
	}
	return msgs, nil
}

// FirstTask returns the oldest routing intent to the trusted fixture dispatcher.
func (s *Store) FirstTask(ctx context.Context) string {
	if s.enter(ctx) != nil {
		return ""
	}
	defer s.leave()
	if len(s.state.Outbox) == 0 {
		return ""
	}
	return s.state.Outbox[0].Task
}
