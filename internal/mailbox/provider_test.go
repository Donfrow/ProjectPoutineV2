package mailbox_test

import (
	"projectpoutinev2/internal/mailbox"
	lab "projectpoutinev2/internal/mailbox/mailboxtest"
	"strings"
	"testing"
)

func TestProviderMail(t *testing.T) {
	l, err := lab.New("tenant", "agent")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	cfg := l.Config
	cfg.Provider = true
	cfg.IMAPServerName = "example.com"
	cfg.SMTPServerName = "example.com"
	cfg.Address = "support@example.org"
	for _, change := range []func(*mailbox.Config){
		func(c *mailbox.Config) { c.IMAP = "localhost:993" },
		func(c *mailbox.Config) { c.IMAPServerName = "" },
		func(c *mailbox.Config) { c.SMTP = "127.0.0.1:0" },
		func(c *mailbox.Config) { c.User = "agent\r\nLOGIN" },
		func(c *mailbox.Config) { c.Password = "password\n" },
		func(c *mailbox.Config) { c.Address = "a@example.net\r\nBcc:x@example.org" },
	} {
		bad := cfg
		change(&bad)
		if mailbox.ValidateProvider(bad) == nil {
			t.Fatal("unsafe provider accepted")
		}
	}
	ctx := t.Context()
	open := func(c mailbox.Config) *mailbox.Store {
		box, e := mailbox.Open(t.TempDir(), c)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { box.Close() })
		return box
	}
	bad := cfg
	bad.IMAPServerName = "wrong.example.org"
	if open(bad).Poll(ctx) == nil {
		t.Fatal("wrong TLS name accepted")
	}
	first := lab.Mail{UID: 1, Arrival: cfg.Baseline, Raw: "Received: a\r\nReceived: b\r\nFrom: Sender <person+tag@example.net>\r\nMessage-ID: <one@example.net>\r\nSubject: test\r\nContent-Type: text/plain; charset=\"UTF-8\"\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\nhello=21"}
	l.Inbox(4, first)
	bad = cfg
	bad.SMTPServerName = "wrong.example.org"
	badSMTP := open(bad)
	if err = badSMTP.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = badSMTP.Send(ctx, "tenant", "agent", badSMTP.FirstTask(ctx), "reply-bad", "hello", "response", func() bool { return true }); err != mailbox.Denied {
		t.Fatal("wrong SMTP certificate name accepted")
	}
	box := open(cfg)
	if err = box.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	task := box.FirstTask(ctx)
	msgs, err := box.Read(ctx, "tenant", "agent", task)
	if err != nil || len(msgs) != 1 || msgs[0].Text != "hello!" || msgs[0].From != "person+tag@example.net" {
		t.Fatal("plain text mail", err)
	}
	if _, sent := l.Results(); len(sent) != 0 {
		t.Fatal("automatic reply")
	}
	reply, err := box.Send(ctx, "tenant", "agent", task, "reply-1", "hello", "response", func() bool { return true })
	if err != nil || reply.Status != "sent" {
		t.Fatal(err, reply.Status)
	}
	follow := func(uid uint32, ref, from string) lab.Mail {
		return lab.Mail{UID: uid, Arrival: cfg.Baseline, Raw: "From: " + from + "\r\nIn-Reply-To: " + ref + "\r\nMessage-ID: <next" + string(rune('a'+uid)) + "@example.net>\r\n\r\nresponse"}
	}
	l.Inbox(4, follow(2, msgs[0].ID, msgs[0].From), follow(3, reply.MessageID, "other@example.net"), follow(4, reply.MessageID, msgs[0].From))
	if err = box.Poll(ctx); err != nil {
		t.Fatal(err)
	}
	msgs, err = box.Read(ctx, "tenant", "agent", task)
	if err != nil || len(msgs) != 2 || msgs[1].Parent != reply.MessageID {
		t.Fatal("untrusted thread", err)
	}
	if _, sent := l.Results(); len(sent) != 1 || !strings.Contains(sent[0], "To: person+tag@example.net") || !strings.Contains(sent[0], "MIME-Version: 1.0") {
		t.Fatal("SMTP reply")
	}
	cfg.SMTP = ""
	cfg.SMTPServerName = ""
	if err = mailbox.ValidateProvider(cfg); err != nil {
		t.Fatal("poll only", err)
	}
}
