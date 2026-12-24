package whatsapp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type Access struct{ Tenant, Connection, Task, Session, User, Generation string }
type Assignment struct {
	Access
	State string
}
type Request struct{ ID, Kind, Text string }
type Send struct {
	Owner                        Access
	Request                      Request
	Recipient, ProviderID, State string
	At                           int64
}

// Agent is built by the trusted local composition root. Resolve reads the
// current signed-in user, linked task owner, session and assignment version.
// Endpoint is a private, numeric loopback stand-in port, never client data.
type Agent struct {
	Fixture  *Fixture
	Resolve  func(Access) (Assignment, error)
	Endpoint *net.TCPAddr
}

// CloseTask accepts a trusted Router terminal event. A stale close cannot
// release a successor, and opt-out survives conversation turnover.
func (f *Fixture) CloseTask(task string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.load()
	if err != nil || task == "" {
		return ErrUnavailable
	}
	for sender, thread := range s.Threads {
		if thread.Task == task {
			thread.Task = ""
			s.Threads[sender] = thread
			delete(s.Outbox, "route/"+task)
			delete(s.Outbox, "link/"+task)
			return f.save(s)
		}
	}
	return ErrUnavailable
}

// History keeps inbound evidence readable while the task is owned, even
// after replies close. The cursor is the last inbound ID in the prior page.
func (a Agent) History(x Access, after string) ([]Message, error) {
	f := a.Fixture
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.load()
	if err != nil {
		return nil, err
	}
	s.sweep(f.now().Unix())
	if _, _, err = a.owned(x, s); err != nil {
		return nil, err
	}
	cursor := s.Inbox[after]
	if after != "" && cursor.Task != x.Task {
		return nil, ErrUnavailable
	}
	later := func(m, n Message) bool { return m.At > n.At || (m.At == n.At && m.ID > n.ID) }
	var page []Message
	for _, m := range s.Inbox {
		if m.Task == x.Task && later(m, cursor) {
			page = append(page, m)
		}
	}
	sort.Slice(page, func(i, j int) bool { return later(page[j], page[i]) })
	return page[:min(len(page), 200):min(len(page), 200)], nil
}

func (a Agent) owned(x Access, s snapshot) (string, conversation, error) {
	f := a.Fixture
	if !f.active || x.Tenant != f.binding.Tenant || x.Connection != f.binding.Connection || x.Session == "" || x.User == "" || x.Generation == "" || x.Task == "" || a.Resolve == nil {
		return "", conversation{}, ErrUnavailable
	}
	current, err := a.Resolve(x)
	if err != nil || current.Access != x || (current.State != "Active" && current.State != "WrapUp") {
		return "", conversation{}, ErrUnavailable
	}
	for sender, t := range s.Threads {
		if t.Task == x.Task {
			return sender, t, nil
		}
	}
	return "", conversation{}, ErrUnavailable
}

func (a Agent) Reply(ctx context.Context, x Access, r Request) (Send, error) {
	if r.Kind != "text" || !id.MatchString(r.ID) || strings.TrimSpace(r.Text) == "" || !utf8.ValidString(r.Text) || utf8.RuneCountInString(r.Text) > 4096 ||
		a.Endpoint == nil || !a.Endpoint.IP.Equal(net.IPv4(127, 0, 0, 1)) || a.Endpoint.Port <= 0 || a.Endpoint.Port > 65535 {
		return Send{}, ErrUnavailable
	}
	send, dispatch, err := a.claim(x, r)
	if err != nil || !dispatch {
		return send, err
	}
	state, provider := a.post(ctx, send)
	f := a.Fixture
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.load()
	if err != nil || s.Sends[r.ID] != send {
		return Send{}, ErrUnavailable
	}
	for _, prior := range s.Sends {
		if provider != "" && prior.ProviderID == provider {
			state, provider = "unknown", ""
			break
		}
	}
	send.ProviderID, send.State = provider, state
	s.Sends[r.ID] = send
	if state == "accepted" {
		s.Outbox["out/"+r.ID] = x.Task
	}
	if f.save(s) != nil {
		return Send{}, ErrUnavailable
	}
	return s.status(send), nil
}

func (a Agent) claim(x Access, r Request) (Send, bool, error) {
	f := a.Fixture
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.load()
	if err != nil {
		return Send{}, false, err
	}
	now := f.now().Unix()
	s.sweep(now)
	recipient, t, err := a.owned(x, s)
	if err != nil {
		return Send{}, false, err
	}
	if prior, ok := s.Sends[r.ID]; ok {
		if prior.Request != r || prior.Owner != x {
			return Send{}, false, ErrConflict
		}
		if prior.State == "sending" && now-prior.At >= 120 {
			prior.State = "unknown"
			s.Sends[r.ID] = prior
			if f.save(s) != nil {
				return Send{}, false, ErrUnavailable
			}
		}
		return s.status(prior), false, nil
	}
	if t.Stopped || s.OptOut[digest(recipient)] || len(s.Inbox)+len(s.Receipts)+len(s.Sends) >= capacity {
		return Send{}, false, ErrUnavailable
	}
	if now >= t.Last+86400 {
		return Send{}, false, ErrWindow
	}
	for _, prior := range s.Sends {
		if prior.Owner.Task == x.Task && (s.status(prior).State == "unknown" || prior.State == "sending") {
			return Send{}, false, ErrUnavailable
		}
	}
	send := Send{x, r, recipient, "", "sending", now}
	s.Sends[r.ID] = send
	if f.save(s) != nil {
		return Send{}, false, ErrUnavailable
	}
	return send, true, nil
}
func (s snapshot) status(send Send) Send {
	if event, ok := s.Receipts[send.ProviderID]; ok && send.State == "accepted" {
		if event.Conflict || event.Recipient != send.Recipient {
			send.State = "unknown"
		} else {
			send.State = event.State
		}
	}
	return send
}
func (a Agent) post(ctx context.Context, send Send) (string, string) {
	body, _ := json.Marshal(map[string]string{"to": send.Recipient, "type": "text", "body": send.Request.Text, "request_id": send.Request.ID})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+a.Endpoint.String()+"/"+a.Fixture.binding.Phone+"/messages", bytes.NewReader(body))
	if err != nil {
		return "unknown", ""
	}
	req.Header.Set("Content-Type", "application/json")
	client := http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "unknown", ""
	}
	defer res.Body.Close()
	var payload struct {
		ID       string
		Rejected bool
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 4097))
	if err != nil || len(data) > 4096 || json.Unmarshal(data, &payload) != nil {
		return "unknown", ""
	}
	if res.StatusCode == 400 && payload.Rejected && payload.ID == "" {
		return "failed", ""
	}
	if res.StatusCode != 200 || payload.Rejected || !id.MatchString(payload.ID) {
		return "unknown", ""
	}
	return "accepted", payload.ID
}
