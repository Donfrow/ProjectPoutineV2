// Package mailboxtest supplies a private, TLS-only IMAP and SMTP stand-in.
package mailboxtest

import (
	"bufio"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"fmt"
	"net"
	"net/http/httptest"
	"net/textproto"
	"projectpoutinev2/internal/mailbox"
	"strings"
	"sync"
	"time"
)

type Mail struct {
	UID           uint32
	Arrival       time.Time
	Verified, Raw string
}
type Lab struct {
	Config mailbox.Config
	// Certificate is the DER public certificate of both loopback listeners.
	Certificate []byte
	observe     func(fetched, sent int, recipient, message string)
	mu          sync.Mutex
	epoch       uint32
	messages    []Mail
	fetched     []uint32
	sent        []string
	drop        bool
	listeners   []net.Listener
}

// Observe installs a synchronous fixture observer. It runs inside the lab
// lock before a fetch response or SMTP acknowledgement (including ACK loss).
// The observer must not call back into the lab.
func (l *Lab) Observe(fn func(fetched, sent int, recipient, message string)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.observe = fn
}

func (l *Lab) Close() {
	for _, v := range l.listeners {
		v.Close()
	}
}
func (l *Lab) Inbox(epoch uint32, m ...Mail) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.epoch = epoch
	l.messages = m
}
func (l *Lab) DropAck() { l.mu.Lock(); defer l.mu.Unlock(); l.drop = true }
func (l *Lab) Results() ([]uint32, []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]uint32(nil), l.fetched...), append([]string(nil), l.sent...)
}
func New(tenant, agent string) (*Lab, error) {
	cert := httptest.NewTLSServer(nil)
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	cfg := &tls.Config{Certificates: cert.TLS.Certificates, MinVersion: tls.VersionTLS12}
	cert.Close()
	l := &Lab{Config: mailbox.Config{Tenant: tenant, Mailbox: "fixture", Address: "team@fixture.invalid", User: "fixture", Password: "fixture-only", Baseline: time.Now(), Roots: roots, Assigned: func(task, who string) bool { return agent == who }}}
	l.Certificate = cfg.Certificates[0].Certificate[0]
	for _, smtp := range []bool{false, true} {
		ln, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
		if err != nil {
			l.Close()
			return nil, err
		}
		l.listeners = append(l.listeners, ln)
		if smtp {
			l.Config.SMTP = ln.Addr().String()
		} else {
			l.Config.IMAP = ln.Addr().String()
		}
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go l.serve(c, smtp)
			}
		}()
	}
	return l, nil
}
func (l *Lab) serve(c net.Conn, smtp bool) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(6 * time.Second))
	r := textproto.NewReader(bufio.NewReader(c))
	if smtp {
		fmt.Fprint(c, "220 fixture ready\r\n")
	} else {
		fmt.Fprint(c, "* OK fixture\r\n")
	}
	auth := false
	var recipient string
	for {
		line, err := r.ReadLine()
		if err != nil {
			return
		}
		tag, cmd, _ := strings.Cut(line, " ")
		if smtp {
			switch {
			case tag == "EHLO":
				fmt.Fprint(c, "250-fixture\r\n250 AUTH PLAIN\r\n")
			case line == "AUTH PLAIN "+base64.StdEncoding.EncodeToString([]byte("\x00fixture\x00fixture-only")):
				auth = true
				fmt.Fprint(c, "235 OK\r\n")
			case !auth:
				return
			case tag == "MAIL" || tag == "RCPT":
				if tag == "MAIL" {
					recipient = ""
				} else if strings.HasPrefix(cmd, "TO:<") && strings.HasSuffix(cmd, ">") {
					recipient = cmd[4 : len(cmd)-1]
				}
				fmt.Fprint(c, "250 OK\r\n")
			case tag == "DATA":
				fmt.Fprint(c, "354 send\r\n")
				b, err := r.ReadDotBytes()
				if err != nil {
					return
				}
				l.mu.Lock()
				l.sent = append(l.sent, string(b))
				if l.observe != nil {
					l.observe(len(l.fetched), len(l.sent), recipient, string(b))
				}
				drop := l.drop
				l.mu.Unlock()
				if drop {
					return
				}
				fmt.Fprint(c, "250 OK\r\n")
			default:
				return
			}
			continue
		}
		if cmd == "LOGIN fixture fixture-only" || cmd == `LOGIN "fixture" "fixture-only"` {
			auth = true
		}
		if !auth {
			return
		}
		l.mu.Lock()
		if strings.HasPrefix(cmd, "UID SEARCH UID ") && strings.Contains(cmd, " SINCE ") {
			cmd = "UID SEARCH ALL"
		}
		switch cmd {
		case "SELECT INBOX":
			fmt.Fprintf(c, "* %d EXISTS\r\n* OK [UIDVALIDITY %d] stable\r\n", len(l.messages), l.epoch)
		case "UID SEARCH ALL":
			fmt.Fprint(c, "* SEARCH")
			for _, v := range l.messages {
				fmt.Fprintf(c, " %d", v.UID)
			}
			fmt.Fprint(c, "\r\n")
		default:
			for i, v := range l.messages {
				if strings.HasPrefix(cmd, fmt.Sprintf("UID FETCH %d ", v.UID)) {
					if strings.Contains(cmd, "BODY.PEEK") {
						l.fetched = append(l.fetched, v.UID)
						if l.observe != nil {
							l.observe(len(l.fetched), len(l.sent), "", "")
						}
						fmt.Fprintf(c, "* %d FETCH (UID %d BODY[] {%d}\r\n%s)\r\n", i+1, v.UID, len(v.Raw), v.Raw)
					} else if strings.HasSuffix(cmd, "(UID INTERNALDATE RFC822.SIZE)") {
						fmt.Fprintf(c, "* %d FETCH (RFC822.SIZE %d INTERNALDATE %q UID %d)\r\n", i+1, len(v.Raw), v.Arrival.Format("_2-Jan-2006 15:04:05 -0700"), v.UID)
					} else {
						fmt.Fprintf(c, "* %d FETCH (UID %d INTERNALDATE %q X-VERIFIED-FROM %q RFC822.SIZE %d)\r\n", i+1, v.UID, v.Arrival.Format("_2-Jan-2006 15:04:05 -0700"), v.Verified, len(v.Raw))
					}
				}
			}
		}
		l.mu.Unlock()
		fmt.Fprintf(c, "%s OK done\r\n", tag)
	}
}
