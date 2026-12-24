package customapi

import (
	"context"

	"projectpoutinev2/internal/routing"
)

// The v1 receive-only profile creates one durable route per inbound ID.
func (f *Fixture) DispatchOne(ctx context.Context, router *routing.Store, queue string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lease == nil || !f.enabled(f.b) || router == nil {
		return "", ErrUnavailable
	}
	s, err := f.load()
	if err != nil {
		return "", err
	}
	s.sweep(f.now().Unix())
	var next Receipt
	for id, r := range s.Messages {
		if s.Outbox["route/"+r.Task] != id || s.Conflicts["message/"+id] != 0 || s.Outbox["link/"+r.Task] != "" {
			continue
		}
		if next.Task == "" || r.Event.At < next.Event.At || r.Event.At == next.Event.At && id < next.Event.ID {
			next = r
		}
	}
	if next.Task == "" {
		return "", nil
	}
	item, _, err := router.ConnectorWork(ctx, f.b.Tenant, queue, "customapi", next.Task, true)
	if err != nil {
		return "", err
	}
	s.Outbox["link/"+next.Task] = item.ID
	if err = f.save(s); err != nil {
		return "", err
	}
	return item.ID, nil
}

func (f *Fixture) Transcript(ctx context.Context, router *routing.Store, queue, interactionID, agent string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.lease == nil || !f.enabled(f.b) || interactionID == "" {
		return nil, ErrUnavailable
	}
	s, err := f.load()
	if err != nil {
		return nil, err
	}
	s.sweep(f.now().Unix())
	for id, r := range s.Messages {
		if s.Outbox["link/"+r.Task] == interactionID && s.Conflicts["message/"+id] == 0 && router.ConnectorAssigned(ctx, f.b.Tenant, queue, "customapi", r.Task, interactionID, agent) {
			return []string{r.Event.Text}, nil
		}
	}
	return nil, ErrUnavailable
}
