package whatsapp

import (
	"context"
	"errors"
	"sort"
	"strings"
	"unicode/utf8"
)

// AssignmentGuard performs an authoritative session and assignment check and
// serializes the callback with routing transitions. Task is connector-owned.
type AssignmentGuard func(task string, run func(Assignment) error) error

type ReplyStatus struct {
	RequestID string `json:"requestId"`
	Status    string `json:"status"`
	Text      string `json:"text"`
	At        int64  `json:"at"`
}
type Delivery struct {
	Revision string        `json:"revision"`
	CanReply bool          `json:"canReply"`
	Reason   string        `json:"reason"`
	Replies  []ReplyStatus `json:"replies"`
}

var ErrThrottle = errors.New("WhatsApp replies limited")

func correlation(send Send) string {
	return "pp." + digest(send.Owner.Tenant, send.Owner.Connection, send.Owner.Task, send.Request.ID)
}

// A signed status with a matching opaque correlation can recover a lost HTTP
// response, even across process replacement. Never guess by recipient or time.
func (s snapshot) reconcile(opaque, provider, recipient string) bool {
	key := s.Outbox["correlation/"+opaque]
	if key == "" {
		return true
	}
	send, ok := s.Sends[key]
	if !ok || correlation(send) != opaque || provider == "" {
		return false
	}
	conflict := send.Recipient != recipient || send.ProviderID != "" && send.ProviderID != provider || send.State == "failed"
	for other, v := range s.Sends {
		if other != key && v.ProviderID == provider {
			conflict = true
		}
	}
	if conflict {
		send.State = "conflict"
		s.Sends[key] = send
		return false
	}
	if send.State == "conflict" {
		return false
	}
	send.State, send.ProviderID = "accepted", provider
	s.Sends[key] = send
	s.Outbox["out/"+key] = send.Owner.Task
	return true
}

func (s snapshot) eligibility(recipient string, t conversation, now int64, enabled bool, except string) string {
	if !enabled {
		return "receive-only"
	}
	if t.Stopped || s.OptOut[digest(recipient)] {
		return "stopped"
	}
	if now >= t.Last+86400 {
		return "expired"
	}
	count := 0
	for key, prior := range s.Sends {
		if key == except {
			continue
		}
		if prior.Recipient == recipient {
			switch s.status(prior).State {
			case "sending", "unknown", "conflict":
				return "unconfirmed"
			}
		}
		if prior.At >= now {
			count++
		}
	}
	// Previously admitted work must not invalidate itself or compete for a
	// second slot at dispatch. STOP, closure and ownership still win.
	if except == "" {
		if len(s.Inbox)+len(s.Receipts)+len(s.Sends) >= capacity-1 {
			return "capacity"
		}
		if count >= 5 || now < s.PauseUntil {
			return "throttled"
		}
		for _, prior := range s.Sends {
			if prior.Recipient == recipient && now < prior.At+6 {
				return "throttled"
			}
		}
	}
	return ""
}

func (s snapshot) view(x Access, recipient string, t conversation, now int64, enabled bool) Delivery {
	reason := s.eligibility(recipient, t, now, enabled, "")
	v := Delivery{Revision: x.Generation, CanReply: reason == "", Reason: reason, Replies: []ReplyStatus{}}
	for _, r := range s.Sends {
		if r.Owner.Task == x.Task && r.Recipient == recipient {
			v.Replies = append(v.Replies, ReplyStatus{r.Request.ID, s.status(r).State, r.Request.Text, r.At})
		}
	}
	sort.Slice(v.Replies, func(i, j int) bool {
		a, b := v.Replies[i], v.Replies[j]
		return a.At < b.At || a.At == b.At && a.RequestID < b.RequestID
	})
	if len(v.Replies) > 50 {
		v.Replies = v.Replies[len(v.Replies)-50:]
	}
	return v
}

func (f *Fixture) withAssignment(link string, guard AssignmentGuard, run func(snapshot, Access, string, conversation, int64) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.active || guard == nil || link == "" || link == claiming {
		return ErrUnavailable
	}
	s, err := f.load()
	if err != nil {
		return err
	}
	s.sweep(f.now().Unix())
	for recipient, t := range s.Threads {
		if t.Task == "" || s.Outbox["link/"+t.Task] != link {
			continue
		}
		return guard(t.Task, func(a Assignment) error {
			x := a.Access
			if x.Task != t.Task || x.Tenant != f.binding.Tenant || x.Connection != f.binding.Connection || x.User == "" || x.Session == "" || x.Generation == "" ||
				a.State != "active" && a.State != "wrap_up" {
				return ErrUnavailable
			}
			return run(s, x, recipient, t, f.now().Unix())
		})
	}
	return ErrUnavailable
}

// Delivery serves a bounded status read or one idempotent text reply. Persist
// intent before contacting the operator-pinned endpoint. Check once again
// under the router and inbox fences immediately before releasing any bytes.
func (f *Fixture) Delivery(ctx context.Context, link string, guard AssignmentGuard, provider Sender, request *Request) (Delivery, error) {
	if request != nil && (request.Kind != "text" || !id.MatchString(request.ID) || strings.TrimSpace(request.Text) == "" || !utf8.ValidString(request.Text) || utf8.RuneCountInString(request.Text) > 4096) {
		return Delivery{}, ErrUnavailable
	}
	var view Delivery
	var pending Send
	err := f.withAssignment(link, guard, func(s snapshot, x Access, recipient string, t conversation, now int64) error {
		view = s.view(x, recipient, t, now, provider != nil)
		if request == nil {
			return nil
		}
		if prior, ok := s.Sends[request.ID]; ok {
			if prior.Owner != x || prior.Request != *request {
				return ErrConflict
			}
			return nil
		}
		switch view.Reason {
		case "":
		case "expired":
			return ErrWindow
		case "throttled":
			return ErrThrottle
		default:
			return ErrConflict
		}
		pending = Send{Owner: x, Request: *request, Recipient: recipient, State: "sending", At: now}
		s.Sends[request.ID] = pending
		s.Outbox["correlation/"+correlation(pending)] = request.ID
		return f.save(s)
	})
	if err != nil {
		return Delivery{}, err
	}
	if pending.State == "" {
		return view, nil
	}
	outcome := provider(ctx, pending, func(write func() error) error {
		return f.withAssignment(link, guard, func(s snapshot, x Access, recipient string, t conversation, now int64) error {
			if x != pending.Owner || recipient != pending.Recipient || pending != s.Sends[request.ID] ||
				s.eligibility(recipient, t, now, true, request.ID) != "" || now < s.PauseUntil {
				return ErrUnavailable
			}
			return write()
		})
	})
	if err = f.finish(pending, outcome); err != nil {
		return Delivery{}, err
	}
	return f.Delivery(ctx, link, guard, provider, nil)
}

func (f *Fixture) finish(pending Send, outcome Outcome) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, err := f.load()
	if err != nil {
		return err
	}
	prior := s.Sends[pending.Request.ID]
	if prior.Owner != pending.Owner || prior.Request != pending.Request || prior.At != pending.At {
		return ErrUnavailable
	}
	if outcome.RetrySeconds > 0 {
		s.PauseUntil = max(s.PauseUntil, f.now().Unix()+outcome.RetrySeconds)
	}
	if outcome.Status == "accepted" {
		s.reconcile(correlation(prior), outcome.ProviderID, prior.Recipient)
	} else if prior.State == "sending" {
		prior.State = outcome.Status
		s.Sends[prior.Request.ID] = prior
	} else if prior.State == "accepted" && outcome.Status == "failed" {
		prior.State = "conflict"
		s.Sends[prior.Request.ID] = prior
	}
	return f.save(s)
}
