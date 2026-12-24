package interactiontools

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"projectpoutinev2/internal/guardedweb"
)

type Effect struct {
	Owner                             Access
	Operation, Button, Version, State string
	At                                time.Time
}
type Banner struct {
	ID, Message string
	Expires     time.Time
}

func (b Button) valid() bool {
	if !uuid.MatchString(b.ID) || !key.MatchString(b.Version) || b.Banner == "" && b.Connector == nil {
		return false
	}
	if b.Banner != "" && !uuid.MatchString(b.Banner) || b.Banner == "" && b.Message != "" || b.Connector == nil && b.Source != "" {
		return false
	}
	return len(b.Message) <= 4096 && utf8.ValidString(b.Message) && !strings.ContainsRune(b.Message, 0)
}
func (o *Owner) claim(a Access, id, version, request string) (Effect, *guardedweb.Client, map[string]string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	f, s, err := o.load(a)
	b := f.Button
	if err != nil || s.Final != nil || !f.active() || f.Role != "agent" || !f.CanPress || !key.MatchString(request) || !b.valid() || b.ID != id || b.Version != version {
		return Effect{}, nil, nil, ErrDenied
	}
	if prior, ok := s.Effects[request]; ok {
		if prior.Owner != a || prior.Button != id || prior.Version != version {
			return Effect{}, nil, nil, ErrConflict
		}
		return prior, nil, nil, nil
	}
	if len(s.Effects) >= 1000 {
		return Effect{}, nil, nil, ErrDenied
	}
	payload := map[string]string{}
	if b.Source != "" {
		variable, ok := f.find(b.Source)
		val := s.current(variable)
		if !ok || !val.Set {
			return Effect{}, nil, nil, ErrDenied
		}
		payload["value"] = val.Text
	}
	at := o.now().UTC()
	effect := Effect{a, stable(a.Tenant, a.Interaction, request), id, version, "complete", at}
	if b.Connector != nil {
		// Persist the ambiguous outcome before network I/O. A crash or lost
		// acknowledgment can never turn a replay into a second POST.
		effect.State = "unknown"
	}
	if b.Banner != "" {
		if b.Message == "" {
			delete(s.Banners, b.Banner)
		} else {
			text := []rune(b.Message)
			s.Banners[b.Banner] = Banner{b.Banner, string(text[:min(len(text), 200)]), at.Add(8 * time.Hour)}
		}
	}
	s.Effects[request] = effect
	if o.save(a, s) != nil {
		return Effect{}, nil, nil, ErrDenied
	}
	return effect, b.Connector, payload, nil
}
func (o *Owner) Press(ctx context.Context, a Access, id, version, request string) (Effect, error) {
	effect, connector, payload, err := o.claim(a, id, version, request)
	if err != nil || connector == nil {
		return effect, err
	}
	_, postErr := connector.Post(ctx, a.Tenant, effect.Operation, payload, nil)
	o.mu.Lock()
	defer o.mu.Unlock()
	f, s, err := o.load(a)
	if err != nil || s.Effects[request] != effect || !f.active() || !f.CanPress || f.Role != "agent" || s.Final != nil {
		return Effect{}, ErrDenied
	}
	if postErr == nil {
		effect.State = "complete"
	} else if errors.Is(postErr, guardedweb.ErrRejected) || errors.Is(postErr, guardedweb.ErrDenied) {
		effect.State = "failed"
	}
	s.Effects[request] = effect
	if o.save(a, s) != nil {
		return Effect{}, ErrDenied
	}
	return effect, nil
}
func (o *Owner) Banners(a Access) ([]Banner, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	f, s, err := o.load(a)
	if err != nil || f.Role != "agent" || !f.active() || s.Final != nil {
		return nil, ErrDenied
	}
	out := []Banner{}
	now := o.now()
	for _, b := range s.Banners {
		if now.Before(b.Expires) {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
