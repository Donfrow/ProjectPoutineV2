package main

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"projectpoutinev2/internal/customapi"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/mailbox"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/statebackup"
	"projectpoutinev2/internal/whatsapp"
	"projectpoutinev2/internal/wirejson"
)

type connectorFile struct {
	Version           int             `json:"version"`
	Bindings          []connectorSpec `json:"bindings"`
	AgentToolsTenants []string        `json:"agentToolsTenants"`
}
type connectorSpec struct {
	Tenant string `json:"tenant"`
	Queue  string `json:"queue"`
	ID     string `json:"id"`
	Mail   *struct {
		Address        string    `json:"address"`
		User           string    `json:"user"`
		Password       string    `json:"password"`
		IMAP           string    `json:"imap"`
		SMTP           string    `json:"smtp"`
		IMAPServerName string    `json:"imapServerName"`
		SMTPServerName string    `json:"smtpServerName"`
		CA             string    `json:"caPEM"`
		Baseline       time.Time `json:"baseline"`
	} `json:"mail"`
	WhatsApp *struct {
		Business    string                `json:"business"`
		Phone       string                `json:"phone"`
		Secret      string                `json:"secret"`
		VerifyToken string                `json:"verifyToken"`
		Cloud       *whatsapp.CloudConfig `json:"cloud"`
	} `json:"whatsapp"`
	Custom *struct {
		Account  string `json:"account"`
		TaskType string `json:"taskType"`
		Key      string `json:"keyHex"`
	} `json:"customApi"`
}
type connectorInbox interface {
	http.Handler
	io.Closer
	DispatchOne(context.Context, *routing.Store, string) (string, error)
	Transcript(context.Context, *routing.Store, string, string, string) ([]string, error)
}
type connector struct {
	connection                string
	whatsAppSender            whatsapp.Sender
	tenant, queue, kind, path string
	box                       *mailbox.Store
	smtp                      bool
	inbox                     connectorInbox
	status                    atomic.Value
	done                      chan struct{}
}

var errConnector = errors.New("connector unavailable")

func (app *application) loadConnectors(file, root string) error {
	if file == "" && root == "" {
		return nil
	}
	if app.system || app.stateLease != nil || !filepath.IsAbs(file) || !filepath.IsAbs(root) || len(app.connectors) > 0 || app.tools != nil {
		return errConnector
	}
	f, e := os.Open(file)
	if e != nil {
		return errConnector
	}
	defer f.Close()
	raw, e := io.ReadAll(io.LimitReader(f, 256*1024+1))
	var cfg connectorFile
	if e != nil || len(raw) > 256*1024 || !utf8.Valid(raw) || !wirejson.Decode(raw, &cfg) || cfg.Version != 1 || cfg.Bindings == nil || len(cfg.Bindings) > 32 {
		return errConnector
	}
	if os.MkdirAll(root, 0700) != nil {
		return errConnector
	}
	app.stateLease, e = statebackup.Lock(root)
	if e != nil {
		return errConnector
	}
	seen := map[string]bool{}
	for _, s := range cfg.Bindings {
		c, err := app.openConnector(root, s)
		if err != nil {
			app.closeConnectors()
			return errConnector
		}
		app.connectors = append(app.connectors, c)
		// A workspace resolves a single inbox of each kind. Never let two
		// tenants consume the same provider account in this installation.
		account := ""
		var keys []string
		switch c.kind {
		case "mail":
			account = strings.ToLower(s.Mail.Address)
			// LOGIN selects INBOX independent of the From address or alias.
			for _, source := range []string{s.Mail.IMAP, s.Mail.IMAPServerName} {
				keys = append(keys, "inbox:"+strings.ToLower(source)+"\x00"+strings.ToLower(s.Mail.User))
			}
		case "whatsapp":
			account = s.WhatsApp.Phone
		case "customApi":
			account = s.Custom.Account
		}
		for _, k := range append(keys, "tenant:"+c.tenant+":"+c.kind, "account:"+c.kind+":"+account) {
			if seen[k] {
				app.closeConnectors()
				return errConnector
			}
			seen[k] = true
		}
	}
	if err := app.openLocalTools(root, cfg.AgentToolsTenants); err != nil {
		app.closeConnectors()
		return errConnector
	}
	return nil
}

func (app *application) openConnector(root string, s connectorSpec) (*connector, error) {
	if !ids(s.Tenant, s.Queue, s.ID) {
		return nil, errConnector
	}
	c := &connector{tenant: s.Tenant, queue: s.Queue, connection: s.ID, done: make(chan struct{})}
	c.status.Store("starting")
	var account string
	switch {
	case s.Mail != nil && s.WhatsApp == nil && s.Custom == nil:
		c.kind = "mail"
		account = s.Mail.Address
	case s.WhatsApp != nil && s.Mail == nil && s.Custom == nil:
		c.kind = "whatsapp"
		account = s.WhatsApp.Business + "/" + s.WhatsApp.Phone
	case s.Custom != nil && s.Mail == nil && s.WhatsApp == nil:
		c.kind = "customApi"
		account = s.Custom.Account + "/" + s.Custom.TaskType
	default:
		return nil, errConnector
	}
	// A reused ID must never repoint persisted work at a new queue or tenant.
	dir := filepath.Join(root, s.ID)
	if os.MkdirAll(dir, 0700) != nil {
		return nil, errConnector
	}
	name := filepath.Join(dir, "binding.sha256")
	want := fmt.Sprintf("%x", sha256.Sum256([]byte(c.kind+"\n"+s.Tenant+"\n"+s.Queue+"\n"+account)))
	if b, err := os.ReadFile(name); err == nil {
		if string(b) != want {
			return nil, errConnector
		}
	} else if errors.Is(err, os.ErrNotExist) {
		entries, e := os.ReadDir(dir)
		if e != nil || len(entries) > 0 {
			return nil, errConnector
		}
		marker, e := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return nil, errConnector
		}
		_, e = marker.WriteString(want)
		if e == nil {
			e = marker.Sync()
		}
		if marker.Close() != nil || e != nil {
			return nil, errConnector
		}
	} else {
		return nil, errConnector
	}
	var err error
	switch c.kind {
	case "mail":
		m := s.Mail
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM([]byte(m.CA)) {
			return nil, errConnector
		}
		cfg := mailbox.Config{Provider: true, Tenant: s.Tenant, Mailbox: s.ID, Queue: s.Queue, Address: m.Address, User: m.User, Password: m.Password, IMAP: m.IMAP, SMTP: m.SMTP, IMAPServerName: m.IMAPServerName, SMTPServerName: m.SMTPServerName, Baseline: m.Baseline, Router: app.router, Roots: roots}
		if mailbox.ValidateProvider(cfg) != nil || m.Baseline.IsZero() {
			return nil, errConnector
		}
		c.smtp = m.SMTP != ""
		c.box, err = mailbox.Open(dir, cfg)
	case "whatsapp":
		w := s.WhatsApp
		if w.Cloud != nil {
			if len(w.Secret)+len(w.VerifyToken)+len(w.Cloud.Token) > 8192 || w.Secret == w.Cloud.Token || w.VerifyToken == w.Cloud.Token || w.Secret == w.VerifyToken {
				return nil, errConnector
			}
			c.whatsAppSender, err = whatsapp.NewSender(*w.Cloud, w.Phone)
			if err != nil {
				return nil, errConnector
			}
		}
		c.path = "/webhooks/whatsapp/" + s.Tenant + "/" + s.ID
		c.inbox, err = whatsapp.Open(dir, whatsapp.Binding{Tenant: s.Tenant, Connection: s.ID, Business: w.Business, Phone: w.Phone}, w.Secret, w.VerifyToken, time.Now)
	case "customApi":
		a := s.Custom
		key, e := hex.DecodeString(a.Key)
		if e != nil || len(key) != 32 {
			return nil, errConnector
		}
		b := customapi.Binding{Tenant: s.Tenant, Connector: s.ID, Account: a.Account, TaskType: a.TaskType}
		c.path = b.Path()
		c.inbox, err = customapi.Open(dir, b, key, time.Now, func(x customapi.Binding) bool {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			return b == x && c.enabled(ctx, app)
		})
	}
	if err != nil {
		return nil, errConnector
	}
	return c, nil
}
func (app *application) closeConnectors() {
	if app.toolPolicy != nil {
		app.tools.Close()
		app.tools = nil
		app.toolPolicy = nil
	}
	for _, c := range app.connectors {
		if c.box != nil {
			c.box.Close()
		} else {
			c.inbox.Close()
		}
	}
	app.connectors = nil
	if app.stateLease != nil {
		app.stateLease.Close()
		app.stateLease = nil
	}
}
func (c *connector) enabled(ctx context.Context, app *application) bool {
	return app.identity.ActiveTenant(ctx, c.tenant) && app.router.ConnectorQueue(ctx, c.tenant, c.queue)
}
func (c *connector) cycle(parent context.Context, app *application) string {
	ctx, cancel := context.WithTimeout(parent, 15*time.Second)
	defer cancel()
	if !c.enabled(ctx, app) {
		return "binding unavailable"
	}
	status := "ready"
	if c.box != nil && c.box.Poll(ctx) != nil {
		status = "mail polling failed"
	}
	// Drain committed work even if the upstream server is temporarily down.
	for i := 0; i < 16; i++ {
		if !c.enabled(ctx, app) {
			return "binding unavailable"
		}
		var id string
		var err error
		if c.box != nil {
			id, err = c.box.DispatchOne(ctx)
		} else {
			id, err = c.inbox.DispatchOne(ctx, app.router, c.queue)
		}
		if err != nil {
			return "routing delayed"
		}
		if id == "" {
			return status
		}
	}
	return "draining backlog"
}
func (c *connector) run(ctx context.Context, app *application) {
	defer close(c.done)
	for ctx.Err() == nil {
		state := c.cycle(ctx, app)
		c.status.Store(state)
		delay := 3 * time.Second
		if c.box != nil {
			delay = 30 * time.Second
		}
		if state == "draining backlog" {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
func (app *application) tenantMailbox(ctx context.Context, tenant string) *mailbox.Store {
	for _, c := range app.connectors {
		if c.tenant == tenant && c.box != nil && c.enabled(ctx, app) {
			return c.box
		}
	}
	return app.mailbox
}
func (app *application) connectorWebhook(w http.ResponseWriter, r *http.Request) {
	// Signed, non-browser endpoints only. No session or bearer fallback.
	if r.URL.RawPath != "" || len(r.Header.Values("Cookie")) != 0 || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Authorization")) != 0 {
		http.Error(w, "forbidden", 403)
		return
	}
	for _, c := range app.connectors {
		if c.inbox == nil || c.path != r.URL.Path {
			continue
		}
		if r.Method != http.MethodPost && !(c.kind == "whatsapp" && r.Method == http.MethodGet) {
			w.WriteHeader(405)
			return
		}
		if r.Method == http.MethodPost && r.URL.RawQuery != "" {
			w.WriteHeader(400)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if !c.enabled(ctx, app) {
			w.WriteHeader(503)
			return
		}
		c.inbox.ServeHTTP(w, r.WithContext(ctx))
		return
	}
	http.NotFound(w, r)
}
func (app *application) connectorRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/connectors", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		states := map[string]string{"mail": "not configured", "whatsapp": "not configured", "customApi": "not configured"}
		for _, c := range app.connectors {
			if c.tenant != s.TenantID {
				continue
			}
			status := c.status.Load().(string)
			if c.box != nil && !c.smtp {
				status += " (receive only)"
			}
			states[c.kind] = status
		}
		write(w, 200, states)
	}))
	if len(app.connectors) == 0 {
		return
	}
	for _, method := range []string{"GET", "POST"} {
		mux.HandleFunc(method+" /api/agent/connectors/whatsapp/{task}/replies", app.authorized("agent", app.whatsAppReplies))
	}
	mux.HandleFunc("GET /api/agent/connectors/{kind}/{task}", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		for _, c := range app.connectors {
			if c.tenant != s.TenantID || c.kind != r.PathValue("kind") || c.inbox == nil || !ids(r.PathValue("task")) || !c.enabled(r.Context(), app) {
				continue
			}
			rows, err := c.inbox.Transcript(r.Context(), app.router, c.queue, r.PathValue("task"), s.UserID)
			if err == nil && len(rows) > 0 {
				write(w, 200, rows)
				return
			}
		}
		writeError(w, routing.ErrNotFound)
	}))
}
