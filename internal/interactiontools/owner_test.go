package interactiontools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"projectpoutinev2/internal/guardedweb"
)

var actor = Access{"tenant", "interaction", "task", "leg", "v1", "sid", "agent"}

const button = "12345678-aaaa-cccc-eeee-123456789abc"
const banner = "12345678-aaaa-cccc-eeee-123456789abd"

func grants() Facts {
	return Facts{Access: actor, Role: "agent", State: "Active", CanEdit: true, CanPress: true,
		Variables: []Variable{{"city", "City", "text", true, true, true, false}, {"pin", "PIN", "text", true, true, true, true}},
		Button:    Button{ID: button, Version: "1", Banner: banner, Message: "Ready"}}
}
func lab(t *testing.T, dir string, f *Facts, now *time.Time) *Owner {
	t.Helper()
	o, err := Open(dir, func() time.Time { return *now }, func(Access) (Facts, error) { return *f, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { o.Close() })
	return o
}
func TestReportedValues(t *testing.T) {
	now := time.Now()
	f := grants()
	dir := t.TempDir()
	o := lab(t, dir, &f, &now)
	rows, err := o.Read(actor)
	if err != nil || len(rows) != 1 || rows[0].Set || rows[0].Cleared {
		t.Fatal("unset projection")
	}
	blank := ""
	if _, err := o.Write(actor, "pin", &blank, 0); err != ErrDenied {
		t.Fatal("secure write")
	}
	other := actor
	other.Tenant = "wrong"
	if _, err := o.Read(other); err != ErrDenied {
		t.Fatal("wrong scope")
	}
	for range 2 {
		v, err := o.Write(actor, "city", &blank, 0)
		if err != nil || !v.Set || v.Sequence != 1 {
			t.Fatal("blank replay")
		}
	}
	var success atomic.Int32
	var wg sync.WaitGroup
	for _, val := range []string{"a", "b"} {
		wg.Go(func() {
			if _, err := o.Write(actor, "city", &val, 1); err == nil {
				success.Add(1)
			}
		})
	}
	wg.Wait()
	if success.Load() != 1 {
		t.Fatal("concurrent edits")
	}
	v, err := o.Write(actor, "city", nil, 2)
	if err != nil || v.Set || !v.Cleared || v.Sequence != 3 {
		t.Fatal("clear")
	}
	o.Close()
	f.Role = "reporting"
	f.Variables[0].Name = "Town"
	o = lab(t, dir, &f, &now)
	history, err := o.History(actor, 0)
	rows, _ = o.Read(actor)
	if err != nil || len(history) != 3 || history[0].Value.Name != "City" || rows[0].Name != "Town" || !rows[0].Cleared {
		t.Fatal("historical rename")
	}
}
func TestButton(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var data map[string]string
		if json.NewDecoder(r.Body).Decode(&data) != nil || data["value"] != "city" || r.Header.Get("X-Request-ID") == "" {
			t.Error("wrong body")
		}
		w.WriteHeader(503)
	}))
	defer server.Close()
	now := time.Now()
	f := grants()
	dir := t.TempDir()
	c, err := guardedweb.New(actor.Tenant, server.URL, server.Certificate())
	if err != nil {
		t.Fatal(err)
	}
	f.Button.Connector = c
	f.Button.Source = "pin"
	o := lab(t, dir, &f, &now)
	press := func() (Effect, error) { return o.Press(context.Background(), actor, button, "1", "press") }
	if _, err := press(); err != ErrDenied {
		t.Fatal("secure source")
	}
	f.Button.Source = "city"
	text := "city"
	if _, err := o.Write(actor, "city", &text, 0); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if effect, err := press(); err != nil || effect.State != "unknown" {
				t.Error("unknown claim")
			}
		})
	}
	wg.Wait()
	o.Close()
	o = lab(t, dir, &f, &now)
	if _, err := press(); err != nil || calls.Load() != 1 {
		t.Fatal("duplicate effect")
	}
	banners, err := o.Banners(actor)
	if err != nil || len(banners) != 1 || banners[0].Message != "Ready" {
		t.Fatal("missing banner")
	}
	now = now.Add(8 * time.Hour)
	if b, _ := o.Banners(actor); len(b) != 0 {
		t.Fatal("expired banner")
	}
	f.CanPress = false
	if _, err := press(); err != ErrDenied {
		t.Fatal("revoked replay")
	}
	f.CanPress = true
	f.Access.Generation = "v2"
	if _, err := press(); err != ErrDenied {
		t.Fatal("stale owner")
	}
}
func finished() Facts {
	f := grants()
	f.Role = "service:workflow"
	f.State = "Completed"
	c := Completion{Revision: "rev", Final: true, Consent: true, AgentReleased: true, CallerPresent: true, Bridged: true, Origin: "inbound", Channel: "voice", Disconnect: "near_end", Disposition: "done"}
	c.Layers[0].Survey = []Workflow{{"survey", "2"}}
	c.Layers[1].Near = []Workflow{{"followup", "1"}, {"followup", "1"}}
	c.Layers[2].Near = []Workflow{{"wrong", "1"}}
	c.Layers[3].Wrap = map[string][]Workflow{"done": {{"thanks", "2"}}}
	f.Completion = c
	return f
}
func TestFinalLeg(t *testing.T) {
	f := finished()
	now := time.Now()
	dir := t.TempDir()
	o := lab(t, dir, &f, &now)
	f.Completion.Final = false
	if _, err := o.Complete(actor); err != ErrDenied {
		t.Fatal("intermediate transfer")
	}
	f.Completion.Final = true
	f.Access.Task = "next"
	f.Access.Leg = "second"
	var wg sync.WaitGroup
	operations := make(chan string, 8)
	for range 8 {
		wg.Go(func() {
			p, err := o.Complete(f.Access)
			if err != nil || len(p.Runs) != 3 || p.Survey != "held" || p.Runs[1].Layer != "queue" {
				t.Error("bad plan")
				return
			}
			operations <- p.Runs[0].Operation
		})
	}
	wg.Wait()
	close(operations)
	var claims atomic.Int32
	for range 8 {
		wg.Go(func() {
			if r, err := o.ClaimNext(f.Access); err == nil && r.Trigger == "survey" {
				claims.Add(1)
			}
		})
	}
	wg.Wait()
	if claims.Load() != 1 {
		t.Fatal("duplicate survey authority")
	}
	o.Close()
	o = lab(t, dir, &f, &now)
	if _, err := o.ClaimNext(f.Access); err != ErrConflict {
		t.Fatal("restart reclaimed live survey")
	}
	p, err := o.Complete(f.Access)
	if err != nil || len(p.Runs) != 3 {
		t.Fatal("missing plan")
	}
	for op := range operations {
		if op != p.Runs[0].Operation {
			t.Fatal("duplicate plan")
		}
	}
	if o.Finish(f.Access, p.Runs[1].Operation, "complete") != ErrConflict {
		t.Fatal("out of order")
	}
	now = now.Add(time.Minute * 10)
	if o.Finish(f.Access, p.Runs[0].Operation, "complete") != ErrConflict {
		t.Fatal("late survey")
	}
	if r, err := o.ClaimNext(f.Access); err != nil || r.Operation != p.Runs[1].Operation {
		t.Fatal("post-survey claim")
	}
	for range 2 {
		if o.Finish(f.Access, p.Runs[1].Operation, "failed") != nil {
			t.Fatal("replay")
		}
	}
	if r, err := o.ClaimNext(f.Access); err != nil || r.Operation != p.Runs[2].Operation {
		t.Fatal("wrap claim")
	}
	if o.Finish(f.Access, p.Runs[2].Operation, "complete") != nil {
		t.Fatal("next trigger")
	}
	f.Completion.Revision = "rev2"
	if _, err := o.Complete(f.Access); err != ErrConflict {
		t.Fatal("changed completion")
	}
}
func TestSurveyExclusions(t *testing.T) {
	for _, change := range []func(*Completion){
		func(c *Completion) { c.Consent = false },
		func(c *Completion) { c.AgentReleased = false },
		func(c *Completion) { c.Origin = "callback" },
		func(c *Completion) { c.Bridged = false },
		func(c *Completion) { c.Disconnect = "far_end" },
	} {
		now := time.Now()
		f := finished()
		change(&f.Completion)
		o := lab(t, t.TempDir(), &f, &now)
		if p, err := o.Complete(actor); err != nil || p.Survey != "ineligible" {
			t.Fatal("ineligible survey")
		}
	}
}
