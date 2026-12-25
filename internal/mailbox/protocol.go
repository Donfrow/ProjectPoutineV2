package mailbox

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (s *Store) connect(ctx context.Context, endpoint, name string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil || !s.cfg.Provider && host != "127.0.0.1" {
		return nil, Denied
	}
	if s.cfg.Provider {
		if !validPin(endpoint, name) {
			return nil, Denied
		}
		host = name
	}
	d := tls.Dialer{Config: &tls.Config{RootCAs: s.cfg.Roots, ServerName: host, MinVersion: tls.VersionTLS12}, NetDialer: &net.Dialer{Timeout: 3 * time.Second}}
	c, err := d.DialContext(ctx, "tcp", endpoint)
	if err != nil {
		return nil, Denied
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	context.AfterFunc(ctx, func() { c.Close() })
	return c, nil
}

var epochPattern = regexp.MustCompile("^\\* OK \\[UIDVALIDITY ([0-9]+)\\]")
var metaPattern = regexp.MustCompile("^\\* [0-9]+ FETCH \\(UID ([0-9]+) INTERNALDATE \"([^\"]+)\" X-VERIFIED-FROM \"([^\"]*)\" RFC822.SIZE ([0-9]+)\\)$")

func (s *Store) Poll(ctx context.Context) error {
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.leave()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	c, err := s.connect(ctx, s.cfg.IMAP, s.cfg.IMAPServerName)
	if err != nil {
		return err
	}
	defer c.Close()
	r := bufio.NewReaderSize(c, 8192)
	read := func() string {
		b, err := r.ReadSlice('\n')
		if err != nil || len(b) < 2 {
			return ""
		}
		return strings.TrimSuffix(string(b), "\r\n")
	}
	tag := 0
	send := func(cmd string) string {
		tag++
		k := fmt.Sprintf("A%d", tag)
		fmt.Fprintf(c, "%s %s\r\n", k, cmd)
		return k + " OK "
	}
	if !strings.HasPrefix(read(), "* OK ") {
		return Denied
	}
	user, pass := s.cfg.User, s.cfg.Password
	if s.cfg.Provider {
		user, pass = imapQuote(user), imapQuote(pass)
	}
	finish := send("LOGIN " + user + " " + pass)
	if !strings.HasPrefix(read(), finish) {
		return Denied
	}
	finish = send("SELECT INBOX")
	var epoch uint64
	selected := false
	for range 16 {
		line := read()
		if strings.HasPrefix(line, finish) {
			selected = true
			break
		}
		if !strings.HasPrefix(line, "* ") {
			return Denied
		}
		if m := epochPattern.FindStringSubmatch(line); m != nil {
			epoch, err = strconv.ParseUint(m[1], 10, 32)
			if err != nil {
				return Invalid
			}
		}
	}
	if epoch == 0 || !selected {
		return Invalid
	}
	if uint32(epoch) != s.state.Epoch {
		x := s.copy()
		x.Epoch = uint32(epoch)
		x.Cursor = 0
		if err = s.commit(x); err != nil {
			return err
		}
	}
	search := "UID SEARCH ALL"
	if s.cfg.Provider {
		if s.state.Cursor == ^uint32(0) {
			return nil
		}
		search = fmt.Sprintf("UID SEARCH UID %d:* SINCE %s", s.state.Cursor+1, s.cfg.Baseline.UTC().Add(-24*time.Hour).Format("02-Jan-2006"))
	}
	finish = send(search)
	list := strings.Fields(read())
	if len(list) < 2 || list[0] != "*" || list[1] != "SEARCH" || !strings.HasPrefix(read(), finish) {
		return Invalid
	}
	var last uint64
	var count int
	for _, n := range list[2:] {
		u, err := strconv.ParseUint(n, 10, 32)
		if err != nil || u <= last || strconv.FormatUint(u, 10) != n {
			return Invalid
		}
		last = u
		uid := uint32(u)
		if uid <= s.state.Cursor {
			continue
		}
		count++
		if count > 50 {
			break
		}
		var m []string
		if s.cfg.Provider {
			finish = send("UID FETCH " + n + " (UID INTERNALDATE RFC822.SIZE)")
			m = providerMetadata(read())
		} else {
			finish = send("UID FETCH " + n + " (UID INTERNALDATE X-VERIFIED-FROM RFC822.SIZE)")
			m = metaPattern.FindStringSubmatch(read())
		}
		if m == nil || m[1] != n || !strings.HasPrefix(read(), finish) {
			return Invalid
		}
		at, err := time.Parse("_2-Jan-2006 15:04:05 -0700", m[2])
		if err != nil {
			return Invalid
		}
		if at.Before(s.cfg.Baseline.Truncate(time.Second)) {
			x := s.copy()
			x.Cursor = uid
			if err = s.commit(x); err != nil {
				return err
			}
			continue
		}
		size, err := strconv.ParseUint(m[4], 10, 32)
		if err != nil {
			return Invalid
		}
		var raw []byte
		if size <= 10<<20 {
			finish = send("UID FETCH " + n + " (UID BODY.PEEK[])")
			line := read()
			_, tail, _ := strings.Cut(line, " FETCH ")
			if tail != "(UID "+n+" BODY[] {"+m[4]+"}" {
				return Invalid
			}
			raw = make([]byte, size)
			if _, err = io.ReadFull(r, raw); err != nil || read() != ")" || !strings.HasPrefix(read(), finish) {
				return Invalid
			}
		}
		seen, err := s.accept(ctx, uid, raw, m[3])
		if err != nil {
			return err
		}
		if s.state.Cursor != uid {
			return Invalid
		}
		if seen && !s.cfg.Provider {
			send("UID STORE " + n + " +FLAGS.SILENT (\\Seen)")
			read()
		}
	}
	return nil
}

func (s *Store) Send(ctx context.Context, tenant, agent, task, request, text, subject string, current func() bool) (Reply, error) {
	if err := s.enter(ctx); err != nil {
		return Reply{}, err
	}
	defer s.leave()
	if tenant != s.cfg.Tenant || current == nil {
		return Reply{}, Denied
	}
	task = s.resolveTask(task)
	revision := s.assignment(ctx, task, agent)
	if revision == 0 || !current() {
		return Reply{}, Denied
	}
	if s.cfg.SMTP == "" {
		return Reply{}, Disabled
	}
	if !key.MatchString(request) || !safe(text, 16384) || strings.TrimSpace(text) == "" || !safe(subject, 250) || strings.ContainsAny(subject, "\r\n") {
		return Reply{}, Invalid
	}
	var m Message
	for _, v := range s.state.Messages {
		if v.Task == task {
			m = v
		}
	}
	if m.ID == "" {
		return Reply{}, Denied
	}
	k := digest(task, agent, request)
	if old, ok := s.state.Replies[k]; ok {
		if old.Text != text || old.Subject != subject {
			return Reply{}, Conflict
		}
		return old, nil
	}
	if s.state.pendingDelivery(task) {
		return Reply{}, Conflict
	}
	_, domain, _ := strings.Cut(s.cfg.Address, "@")
	reply := Reply{task, agent, request, text, subject, m.ID, m.From, "<" + digest(s.state.Identity, k) + "@" + domain + ">", "unknown"}
	if s.cfg.Provider {
		// A provider follow-up needs an opaque reference actually issued to
		// this recipient. Replays read the persisted intent above.
		reply.MessageID = "<" + rand.Text() + "@" + domain + ">"
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	conn, err := s.connect(ctx, s.cfg.SMTP, s.cfg.SMTPServerName)
	if err != nil {
		return Reply{}, Denied
	}
	defer conn.Close()
	name := "127.0.0.1"
	if s.cfg.Provider {
		name = s.cfg.SMTPServerName
	}
	client, err := smtp.NewClient(conn, name)
	if err != nil {
		return Reply{}, Denied
	}
	if client.Auth(smtp.PlainAuth("", s.cfg.User, s.cfg.Password, name)) != nil {
		return Reply{}, Denied
	}
	if !current() || s.assignment(ctx, task, agent) != revision {
		return Reply{}, Denied
	}
	x := s.copy()
	x.Replies[k] = reply
	if x.LastReply == nil {
		x.LastReply = make(map[string]string)
	}
	x.LastReply[digest(task, agent)] = k
	if err = s.commit(x); err != nil {
		return Reply{}, err
	}
	if subject == "" {
		subject = "Re: " + m.Subject
	}
	headers := ""
	if s.cfg.Provider {
		subject, headers, text = providerContent(subject, text)
	}
	if !current() || s.assignment(ctx, task, agent) != revision || client.Mail(s.cfg.Address) != nil || client.Rcpt(m.From) != nil {
		reply.Status = "failed"
	} else {
		w, err := client.Data()
		if err != nil || !current() || s.assignment(ctx, task, agent) != revision {
			reply.Status = "failed"
		} else {
			if _, err := fmt.Fprintf(w, "%sFrom: %s\r\nTo: %s\r\nSubject: %s\r\nMessage-ID: %s\r\nIn-Reply-To: %s\r\nReferences: %s\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n", headers, s.cfg.Address, m.From, subject, reply.MessageID, m.ID, m.ID, text); err != nil {
				return reply, nil
			}
			if err := w.Close(); err != nil {
				var rejection *textproto.Error
				if !errors.As(err, &rejection) || rejection.Code < 400 || rejection.Code > 599 {
					return reply, nil
				}
				reply.Status = "failed"
			} else {
				reply.Status = "sent"
			}
		}
	}
	y := s.copy()
	y.Replies[k] = reply
	if err = s.commit(y); err != nil {
		// SMTP may already have accepted DATA. Only the original unknown
		// intent is durable. Return it to keep the exact request recoverable.
		return s.state.Replies[k], nil
	}
	return reply, nil
}

// Reconcile accepts a trusted receipt from the private SMTP fixture.
func (s *Store) Reconcile(ctx context.Context, tenant, messageID, recipient string) error {
	if err := s.enter(ctx); err != nil {
		return err
	}
	defer s.leave()
	if tenant != s.cfg.Tenant {
		return Denied
	}
	x := s.copy()
	for k, r := range x.Replies {
		if r.MessageID != messageID || r.To != recipient {
			continue
		}
		switch r.Status {
		case "sent":
			return nil // the reply to an earlier reconciliation may have been lost
		case "unknown":
			r.Status = "sent"
			x.Replies[k] = r
			return s.commit(x)
		}
	}
	return Denied
}
