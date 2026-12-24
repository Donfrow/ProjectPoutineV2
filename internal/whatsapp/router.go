package whatsapp

import (
	"context"
	"sort"
	"strings"

	"projectpoutinev2/internal/routing"
)

func earlier(a, b Message) bool  { return a.At < b.At || a.At == b.At && a.ID < b.ID }
func stopMessage(m Message) bool { return strings.EqualFold(strings.TrimSpace(m.Content), "STOP") }

const claiming = "claiming"

// Resolve follow-ups against the current Router owner. Never expose a new
// message on a completed assignment, even after losing the first enqueue ACK.
func (s snapshot) follow(thread conversation, sender, state string) (string, error) {
	var first Message
	for id, m := range s.Inbox {
		if m.Task == thread.Task && s.Outbox["pending/"+id] == thread.Task && !m.Conflict && !stopMessage(m) && (first.ID == "" || earlier(m, first)) {
			first = m
		}
	}
	prior := thread.Task
	switch state {
	case "pending", "offered", "active", "wrap_up":
	case "completed":
		delete(s.Outbox, "link/"+prior)
		delete(s.Outbox, "route/"+prior)
		thread.Task = ""
		if first.ID != "" {
			thread.Task = digest(s.Binding.Tenant, s.Binding.Connection, sender, first.ID)
			s.Outbox["route/"+thread.Task] = first.ID
		}
		s.Threads[sender] = thread
	default:
		return "", ErrUnavailable
	}
	for id, m := range s.Inbox {
		if m.Task != prior || s.Outbox["pending/"+id] != prior {
			continue
		}
		delete(s.Outbox, "pending/"+id)
		if thread.Task != prior {
			m.Task = thread.Task
			s.Inbox[id] = m
			s.Outbox["in/"+id] = thread.Task
		}
	}
	return thread.Task, nil
}

func (f *Fixture) DispatchOne(ctx context.Context, router *routing.Store, queue string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.active || router == nil {
		return "", ErrUnavailable
	}
	s, err := f.load()
	if err != nil {
		return "", err
	}
	s.sweep(f.now().Unix())
	var next Message
	for id, m := range s.Inbox {
		if m.Task == "" || m.Conflict || s.Threads[m.Sender].Task != m.Task || s.Outbox["route/"+m.Task] == "" {
			continue
		}
		link := s.Outbox["link/"+m.Task]
		linked := link != "" && link != claiming
		if linked && s.Outbox["pending/"+id] == "" || !linked && stopMessage(m) {
			continue
		}
		if next.ID == "" || earlier(m, next) {
			next = m
		}
	}
	if next.ID == "" {
		return "", nil
	}
	task := next.Task
	if link := s.Outbox["link/"+task]; link != "" && link != claiming {
		item, _, err := router.ConnectorWork(ctx, f.binding.Tenant, queue, "whatsapp", task, false)
		if err != nil || item.ID != link {
			return "", ErrUnavailable
		}
		task, err = s.follow(s.Threads[next.Sender], next.Sender, item.State)
		if err != nil || f.save(s) != nil {
			return "", ErrUnavailable
		}
		if task == "" {
			return "", nil
		}
		if task == next.Task {
			return link, nil
		}
	}
	// Fence later arrivals before the Router call. Even if the commit reply
	// is lost, those messages must check the original interaction's state.
	s.Outbox["link/"+task] = claiming
	if err = f.save(s); err != nil {
		return "", err
	}
	item, _, err := router.ConnectorWork(ctx, f.binding.Tenant, queue, "whatsapp", task, true)
	if err != nil {
		return "", err
	}
	s.Outbox["link/"+task] = item.ID
	if err = f.save(s); err != nil {
		return "", err
	}
	return item.ID, nil
}

func (f *Fixture) Transcript(ctx context.Context, router *routing.Store, queue, interactionID, agent string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.active || interactionID == "" {
		return nil, ErrUnavailable
	}
	s, err := f.load()
	if err != nil {
		return nil, err
	}
	s.sweep(f.now().Unix())
	for _, thread := range s.Threads {
		task := thread.Task
		if task == "" || s.Outbox["link/"+task] != interactionID {
			continue
		}
		if !router.ConnectorAssigned(ctx, f.binding.Tenant, queue, "whatsapp", task, interactionID, agent) {
			return nil, ErrUnavailable
		}
		var messages []Message
		for id, m := range s.Inbox {
			if m.Task == task && !m.Conflict && s.Outbox["pending/"+id] == "" {
				messages = append(messages, m)
			}
		}
		sort.Slice(messages, func(i, j int) bool { return earlier(messages[i], messages[j]) })
		var transcript []string
		for _, m := range messages {
			transcript = append(transcript, m.Content)
		}
		if len(transcript) > 0 {
			return transcript, nil
		}
	}
	return nil, ErrUnavailable
}
