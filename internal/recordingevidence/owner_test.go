package recordingevidence_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	rec "projectpoutinev2/internal/recordingevidence"
	"testing"
	"time"
)

func TestOwner(t *testing.T) {
	req, f, now := recordingFixture(rec.Quality)
	root := t.TempDir()
	dir := filepath.Join(root, "private")
	open := func() *rec.Owner {
		o, err := rec.NewOwner(dir, func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	o := open()
	deny := func() {
		t.Helper()
		if data, err := o.Play(req); data != nil || err != rec.ErrUnavailable {
			t.Fatal("unauthorized recording")
		}
	}
	o.SetAccess(f)
	if err := o.Register(f.Segment, f.Consent, f.Media.RetainedUntil); err != nil {
		t.Fatal(err)
	}
	deny()
	if err := o.Finalize(req.Scope, []byte("audio")); err != nil {
		t.Fatal(err)
	}
	if o.Finalize(req.Scope, []byte("different")) == nil {
		t.Fatal("overwritten")
	}
	play := func() {
		t.Helper()
		b, err := o.Play(req)
		if err != nil || string(b) != "audio" {
			t.Fatal(err)
		}
		b[0] = 0
	}
	play()
	o.Close()
	o = open()
	deny()
	o.SetAccess(f)
	play()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("expected one recording")
	}
	path := filepath.Join(dir, entries[0].Name())
	check := func(n int) {
		raw, err := os.ReadFile(path)
		var r struct{ Listens []rec.AuditIdentity }
		if err != nil || json.Unmarshal(raw, &r) != nil || len(r.Listens) != n || r.Listens[0].UserID != reviewer || bytes.Contains(raw, []byte("different")) {
			t.Fatal("bad audit")
		}
	}
	check(2)
	o.FailReplaceForTest()
	deny()
	o.Close()
	o = open()
	o.SetAccess(f)
	check(2)
	f.Listen.Allowed = false
	o.SetAccess(f)
	deny()
	f.Listen.Allowed = true
	o.SetAccess(f)
	now = now.Add(time.Minute)
	deny()
	now = now.Add(-time.Minute)
	done := make(chan []byte)
	go func() { b, _ := o.Play(req); done <- b }()
	if err = o.Purge(req.Scope); err != nil {
		t.Fatal(err)
	}
	b := <-done
	if string(b) == "audio" {
		check(3)
	} else if b == nil {
		check(2)
	} else {
		t.Fatal("partial read")
	}
	deny()
	o.Close()
	o = open()
	o.SetAccess(f)
	deny()
	if o.Finalize(req.Scope, []byte("audio")) == nil || o.Register(f.Segment, f.Consent, f.Media.RetainedUntil) == nil {
		t.Fatal("resurrected")
	}
}

func TestOwnerTransferAndRevocation(t *testing.T) {
	req, f, now := recordingFixture(rec.Agent)
	dir := t.TempDir()
	open := func() *rec.Owner {
		o, err := rec.NewOwner(dir, func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		o.SetAccess(f)
		return o
	}
	o := open()
	if err := o.Register(f.Segment, f.Consent, f.Media.RetainedUntil); err != nil {
		t.Fatal(err)
	}
	o.FailReplaceForTest()
	if err := o.Finalize(req.Scope, []byte("failed")); err == nil {
		t.Fatal("write succeeded")
	}
	o.Close()
	o = open()
	deny := func() {
		t.Helper()
		if b, err := o.Play(req); err != rec.ErrUnavailable || b != nil {
			t.Fatal("unexpected playback")
		}
	}
	deny()
	if err := o.Finalize(req.Scope, []byte("leg")); err != nil {
		t.Fatal(err)
	}
	if b, err := o.Play(req); err != nil || string(b) != "leg" {
		t.Fatal("original agent denied")
	}
	transferredFacts := f
	transferredFacts.Assignment.QueueID = transferred
	transferredFacts.Assignment.LegID = other
	o.SetAccess(transferredFacts)
	deny()
	transferredFacts.Session.UserID = reviewer
	transferredFacts.Assignment.AgentID = reviewer
	o.SetAccess(transferredFacts)
	deny()
	o.SetAccess(f)
	req.TenantID = otherTenant
	deny()
	req.TenantID = tenant
	if err := o.RevokeConsent(req.Scope); err != nil {
		t.Fatal(err)
	}
	deny()
	o.Close()
	o = open()
	deny()
}
