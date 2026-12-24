package whatsapp

import (
	"context"
	"testing"

	"projectpoutinev2/internal/routing"
)

func TestRouteFollowup(t *testing.T) {
	now := int64(epoch)
	dir := t.TempDir()
	f := openLab(t, dir, binding, &now)
	url := hook(t, f)
	expect(t, url, inboundText(binding, "stop", "STOP", now), 200)
	if id, err := f.DispatchOne(context.Background(), &routing.Store{}, "unused"); id != "" || err != nil {
		t.Fatal("STOP created work")
	}
	load := func() snapshot {
		s, e := f.load()
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	expect(t, url, inboundText(binding, "one", "first", now), 200)
	s := load()
	task := s.Threads["99"].Task
	s.Outbox["link/"+task] = claiming
	if task == "" || f.save(s) != nil || f.Close() != nil {
		t.Fatal("claim")
	}
	f = openLab(t, dir, binding, &now)
	url = hook(t, f)
	expect(t, url, inboundText(binding, "one", "first", now), 200)
	expect(t, url, inboundText(binding, "two", "next", now+1), 200)
	s = load()
	if s.Outbox["pending/one"] != "" || s.Outbox["pending/two"] != task {
		t.Fatal("ambiguous claim lost ownership")
	}
	if _, err := s.follow(s.Threads["99"], "99", "unavailable"); err == nil {
		t.Fatal("unknown state")
	}
	if id, err := s.follow(s.Threads["99"], "99", "active"); err != nil || id != task || s.Outbox["pending/two"] != "" {
		t.Fatal("live followup")
	}
	s = load()
	next, err := s.follow(s.Threads["99"], "99", "completed")
	if err != nil || next == task || next == "" || s.Outbox["route/"+next] != "two" || s.Inbox["one"].Task != task || s.Inbox["two"].Task != next || !s.Threads["99"].Stopped {
		t.Fatal("terminal followup or opt-out")
	}
	f.Deactivate()
	if _, err := f.DispatchOne(context.Background(), &routing.Store{}, "unused"); err == nil {
		t.Fatal("inactive route")
	}
}
