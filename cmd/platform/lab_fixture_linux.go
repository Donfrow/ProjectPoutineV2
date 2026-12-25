//go:build connectorlab

package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"os"
	"strings"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/mailbox/mailboxtest"
	"projectpoutinev2/internal/routing"
)

const fixtureSocket = labRoot + "/simulator.sock"

func labReceipts() (labProof, error) {
	var p labProof
	// A stale proof cannot establish simulator continuity after a container
	// restart. Only the original process owns this socket.
	conn, err := net.DialTimeout("unix", fixtureSocket, time.Second)
	if err != nil {
		return p, err
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if n, err := conn.Read(b[:]); err != nil || n != 1 || b[0] != 1 {
		return p, errors.New("simulator unavailable")
	}
	raw, err := os.ReadFile(labRoot + "/proof.json")
	if err != nil {
		return p, err
	}
	err = json.Unmarshal(raw, &p)
	return p, err
}

func fixtureSave(name string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(labRoot, ".publishing-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), labRoot+"/"+name)
}

func fixtureSeed() (labConfig, error) {
	var config labConfig
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	connect := func(role string) (*sql.DB, error) {
		return sql.Open("pgx", "host=/var/run/postgresql dbname=ppv2_lab user="+role+" sslmode=disable")
	}
	op, err := connect("v2_operator")
	if err != nil {
		return config, err
	}
	defer op.Close()
	login, err := connect("v2_identity")
	if err != nil {
		return config, err
	}
	defer login.Close()
	db, err := connect("v2_routing")
	if err != nil {
		return config, err
	}
	defer db.Close()
	router := routing.New(db)
	config.Control = rand.Text() + rand.Text()
	for i, slug := range []string{"alpha", "beta", "mail"} {
		t := labTenant{Slug: slug, Password: rand.Text(), Account: slug, Binding: fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)}
		var key [32]byte
		rand.Read(key[:])
		t.KeyHex = hex.EncodeToString(key[:])
		tenant, err := identity.New(op).CreateTenant(ctx, identity.TenantInput{Slug: slug, Name: "Synthetic " + slug, Email: "admin@example.org", DisplayName: "Lab Admin", Password: t.Password}, []byte(config.Control))
		if err != nil {
			return config, err
		}
		t.ID = tenant.ID
		agent, err := identity.New(login).CreateAgent(ctx, t.ID, identity.AccountInput{Email: "agent@example.org", DisplayName: "Lab Agent", Password: t.Password})
		if err != nil {
			return config, err
		}
		q, err := router.CreateQueue(ctx, t.ID, "Support")
		if err != nil {
			return config, err
		}
		t.Queue = q.ID
		t.Agent = agent.ID
		if benchEnabled {
			station, e := identity.New(login).CreateAgent(ctx, t.ID, identity.AccountInput{Email: "station@example.org", DisplayName: "Station agent", Password: t.Password})
			if e != nil {
				return config, e
			}
			t.Station = station.ID
			for role, dest := range map[string]*string{"quality": &t.Quality, "reporting": &t.Reporting} {
				staff, err := identity.New(login).CreateStaff(ctx, t.ID, identity.AccountInput{Email: role + "@example.org", DisplayName: "Lab " + role, Password: t.Password}, role)
				if err != nil {
					return config, err
				}
				*dest = staff.ID
			}
			if i == 0 {
				t.PeerPassword = rand.Text()
				peer, err := identity.New(login).CreateStaff(ctx, t.ID, identity.AccountInput{
					Email: "peer@example.org", DisplayName: "Independent reviewer", Password: t.PeerPassword,
				}, "quality")
				if err != nil {
					return config, err
				}
				t.QualityPeer = peer.ID
			}
		}
		if err = router.AddMember(ctx, t.ID, t.Queue, agent.ID); err != nil {
			return config, err
		}
		config.Tenants = append(config.Tenants, t)
	}
	return config, nil
}

func labFixture() error {
	// Do not reset the IMAP source or replace evidence after a failure.
	marker, err := os.OpenFile(labRoot+"/fixture.created", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	if err = marker.Close(); err != nil {
		return err
	}
	c, err := fixtureSeed()
	if err != nil {
		return err
	}
	lab, err := mailboxtest.New(c.Tenants[2].ID, "")
	if err != nil {
		return err
	}
	defer lab.Close()
	proof := labProof{}
	if err = fixtureSave("proof.json", proof); err != nil {
		return err
	}
	lab.Observe(func(fetched, sent int, recipient, message string) {
		proof.Fetched, proof.Sent = fetched, sent
		if message != "" {
			proof.MessageID, proof.Recipient = "", ""
			m, e := mail.ReadMessage(strings.NewReader(message))
			if e == nil && m.Header.Get("To") == recipient && recipient == "sender@example.org" {
				proof.MessageID = m.Header.Get("Message-ID")
				proof.Recipient = recipient
			}
		}
		if fixtureSave("proof.json", proof) != nil {
			// No stale simulator proof after a publication failure.
			os.Exit(1)
		}
	})
	lab.DropAck()
	m := lab.Config
	lab.Inbox(11, mailboxtest.Mail{UID: 1, Arrival: m.Baseline, Raw: "From: sender@example.org\r\nMessage-ID: <1@example.org>\r\nSubject: Help\r\n\r\nhello"})
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: lab.Certificate})
	var bindings []map[string]any
	for _, t := range c.Tenants {
		b := map[string]any{"tenant": t.ID, "id": t.Binding, "queue": t.Queue}
		if t.Slug == "mail" {
			b["mail"] = map[string]any{"address": "inbox@example.org", "user": m.User, "password": m.Password, "imap": m.IMAP, "imapServerName": "example.com", "smtp": m.SMTP, "smtpServerName": "example.com", "baseline": m.Baseline, "caPEM": string(ca)}
		} else {
			b["customApi"] = map[string]string{"account": t.Account, "taskType": "support", "keyHex": t.KeyHex}
		}
		bindings = append(bindings, b)
	}
	if err = fixtureSave("connectors.json", map[string]any{"version": 1, "bindings": bindings}); err != nil {
		return err
	}
	listener, err := net.Listen("unix", fixtureSocket)
	if err != nil {
		return err
	}
	defer listener.Close()
	if err = fixtureSave("lab.json", c); err != nil {
		return err
	}
	for {
		conn, err := listener.Accept()
		if err != nil {
			return err
		}
		if benchEnabled {
			// A synthetic UIDVALIDITY change replays the original and introduces
			// a forged parent. Never reset the actual connector cursor here.
			if _, e := os.Stat(labRoot + "/rollover"); e == nil {
				lab.Inbox(12, mailboxtest.Mail{UID: 2, Arrival: m.Baseline, Raw: "From: sender@example.org\r\nMessage-ID: <1@example.org>\r\nSubject: Help\r\n\r\nhello"},
					mailboxtest.Mail{UID: 3, Arrival: m.Baseline, Raw: "From: stranger@example.org\r\nMessage-ID: <fake@example.org>\r\nIn-Reply-To: <1@example.org>\r\nSubject: Help\r\n\r\nspoof"})
			}
		}
		conn.SetWriteDeadline(time.Now().Add(time.Second))
		conn.Write([]byte{1})
		conn.Close()
	}
}
