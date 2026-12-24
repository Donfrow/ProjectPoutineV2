package mailbox_test

import (
	"crypto/x509"
	"encoding/json"
	"os"
	"path/filepath"
	"projectpoutinev2/internal/mailbox"
	lab "projectpoutinev2/internal/mailbox/mailboxtest"
	"strings"
	"testing"
	"time"
)

func TestMailboxLoopback(t *testing.T) {
	ctx := t.Context()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	l, err := lab.New("acme", "anna")
	check(err)
	defer l.Close()
	c := l.Config
	at := c.Baseline
	dir := t.TempDir()
	box, e := mailbox.Open(dir, c)
	check(e)
	defer func() { box.Close() }()
	if _, err = mailbox.Open(dir, c); err != mailbox.Busy {
		t.Fatal("competing writer")
	}
	const sender = "sam@example.invalid"
	first := lab.Mail{UID: 3, Arrival: at, Verified: sender, Raw: "From: " + sender + "\r\nMessage-ID: <original@example.invalid>\r\nSubject: one\r\n\r\nhello"}
	early := first
	early.UID = 1
	early.Arrival = at.Add(-time.Second)
	l.Inbox(42, early, first)
	check(box.Poll(ctx))
	fetched, _ := l.Results()
	if len(fetched) != 1 || fetched[0] != 3 {
		t.Fatal("baseline")
	}
	task := box.FirstTask(ctx)
	if task == "" {
		t.Fatal("no task")
	}
	check(box.Close())
	box, e = mailbox.Open(dir, c)
	check(e)
	next := lab.Mail{UID: 7, Arrival: at, Verified: sender, Raw: "From: " + sender + "\r\nMessage-ID: <second@example.invalid>\r\nIn-Reply-To: <original@example.invalid>\r\nSubject: two\r\n\r\nagain"}
	spoof := next
	spoof.UID = 8
	spoof.Verified = "spoof@example.invalid"
	spoof.Raw = strings.Replace(next.Raw, "second", "spoof", 1)
	change := first
	change.UID = 12
	change.Raw += "changed"
	first.UID = 2
	l.Inbox(43, first, next, spoof, change)
	check(box.Poll(ctx))
	check(box.Poll(ctx))
	view, err := box.Read(ctx, "acme", "anna", task)
	check(err)
	if len(view) != 2 || view[1].Parent != view[0].ID {
		t.Fatal("untrusted messages joined")
	}
	verify := func(cursor uint32, count int) {
		raw, err := os.ReadFile(filepath.Join(dir, "mail.json"))
		check(err)
		var s struct {
			Cursor, Epoch uint32
			Receipts      map[string]mailbox.Receipt
			Outbox        []mailbox.Intent
		}
		check(json.Unmarshal(raw, &s))
		if s.Epoch != 43 || s.Cursor != cursor || len(s.Outbox) != 2 || len(s.Receipts) != count || s.Receipts["43/12"].Outcome != "conflict" || s.Receipts["<spoof@example.invalid>"].Outcome != "quarantined" {
			t.Fatal("incorrect durable state", s)
		}
	}
	verify(12, 4)
	l.Inbox(43, lab.Mail{UID: 18, Arrival: at, Verified: sender, Raw: "bogus"})
	for range 2 {
		if box.Poll(ctx) != mailbox.Invalid {
			t.Fatal("poison accepted")
		}
		verify(12, 4)
	}
	check(box.Poll(ctx))
	verify(18, 5)
	send := func(req, body string, current func() bool) (mailbox.Reply, error) {
		return box.Send(ctx, "acme", "anna", task, req, body, "", current)
	}
	calls := 0
	if _, err = send("a", "welcome", func() bool { calls++; return calls == 1 }); err != mailbox.Denied {
		t.Fatal("revocation")
	}
	active := func() bool { return true }
	l.DropAck()
	r, err := send("a", "welcome", active)
	check(err)
	if r.Status != "unknown" || r.Parent != nextID {
		t.Fatal("DATA acknowledgment")
	}
	check(box.Close())
	box, e = mailbox.Open(dir, c)
	check(e)
	replay, err := send("a", "welcome", active)
	check(err)
	if replay != r {
		t.Fatal("replay")
	}
	if _, err = send("a", "changed", active); err != mailbox.Conflict {
		t.Fatal("changed text")
	}
	if _, err = send("b", "another", active); err != mailbox.Conflict {
		t.Fatal("unknown not fenced")
	}
	if box.Reconcile(ctx, "acme", r.MessageID, "other@example.invalid") == nil {
		t.Fatal("wrong receipt")
	}
	check(box.Reconcile(ctx, "acme", r.MessageID, sender))
	replay, err = send("a", "welcome", active)
	check(err)
	_, sent := l.Results()
	if replay.Status != "sent" || len(sent) != 1 || !strings.Contains(sent[0], "In-Reply-To: "+nextID) {
		t.Fatal("reconcile")
	}
}

const nextID = "<second@example.invalid>"

func TestCommitAndTLS(t *testing.T) {
	l, err := lab.New("acme", "anna")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	c := l.Config
	dir := t.TempDir()
	c.Roots = x509.NewCertPool()
	b, e := mailbox.Open(dir, c)
	if e != nil {
		t.Fatal(e)
	}
	if b.Poll(t.Context()) == nil {
		t.Fatal("unverified cert")
	}
	b.Close()
	b, e = mailbox.Open(dir, l.Config)
	if e != nil {
		t.Fatal(e)
	}
	defer b.Close()
	l.Inbox(1)
	if b.Poll(t.Context()) != nil {
		t.Fatal("initial poll")
	}
	path := filepath.Join(dir, "mail.json")
	if os.Rename(path, path+".saved") != nil || os.Mkdir(path, 0700) != nil {
		t.Fatal("inject failure")
	}
	l.Inbox(1, lab.Mail{UID: 8, Arrival: l.Config.Baseline, Verified: "a@e.invalid", Raw: "From: a@e.invalid\r\nMessage-ID: <a@e.invalid>\r\n\r\nhello"})
	if b.Poll(t.Context()) == nil || b.FirstTask(t.Context()) != "" {
		t.Fatal("uncommitted state")
	}
	if os.Remove(path) != nil || os.Rename(path+".saved", path) != nil {
		t.Fatal("restore")
	}
	if b.Poll(t.Context()) != nil || b.FirstTask(t.Context()) == "" {
		t.Fatal("cursor advanced despite failure")
	}
}
