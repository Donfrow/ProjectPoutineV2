//go:build connectorlab && workbench

package main

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"projectpoutinev2/internal/customapi"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/mailbox"
	"time"
)

func benchDigital(app *application, r *http.Request, s identity.Session, t labTenant, a []string) (any, error) {
	if s.Role != "admin" || t.ID != s.TenantID {
		return nil, errConnector
	}
	ctx := r.Context()
	if len(a) == 1 && a[0] == "burst" {
		return benchBurst(app, r, s, t, a)
	}
	if len(a) == 1 && a[0] == "rollover" && t.Slug == "mail" {
		box := app.tenantMailbox(ctx, t.ID)
		if box == nil {
			return nil, errConnector
		}
		if err := fixtureSave("rollover", true); err != nil {
			return nil, err
		}
		if _, err := labReceipts(); err != nil {
			return nil, err
		}
		if err := box.Poll(ctx); err != nil {
			return nil, err
		}
		raw, err := os.ReadFile(labRoot + "/state/" + t.Binding + "/mail.json")
		var saved struct {
			Epoch, Cursor uint32
			Receipts      map[string]mailbox.Receipt
			Messages      []mailbox.Message
			Routed        map[string]string
		}
		if err != nil || json.Unmarshal(raw, &saved) != nil || saved.Epoch != 12 || saved.Cursor != 3 ||
			saved.Receipts["<fake@example.org>"].Outcome != "quarantined" ||
			saved.Receipts["<1@example.org>"].Outcome != "accepted" || len(saved.Messages) != 1 || len(saved.Routed) != 1 {
			return nil, errConnector
		}
		return labFields{"epoch": saved.Epoch, "cursor": saved.Cursor, "messages": len(saved.Messages), "routed": len(saved.Routed), "spoof": "quarantined"}, nil
	}
	if len(a) != 2 || t.Slug != "alpha" {
		return nil, errConnector
	}
	f, ok := app.connectors[0].inbox.(*customapi.Fixture)
	if !ok {
		return nil, errConnector
	}
	b := customapi.Binding{Tenant: t.ID, Connector: t.Binding, Account: t.Account, TaskType: "support"}
	receipt, st, err := f.Lookup(b, a[1])
	if err != nil {
		return nil, err
	}
	if a[0] == "delivered" {
		cert, err := os.ReadFile(labRoot + "/ca.pem")
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(cert) {
			return nil, errConnector
		}
		tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
		defer tr.CloseIdleConnections()
		h := labHTTP{client: &http.Client{Transport: tr, Timeout: 2 * time.Second}}
		for _, state := range []string{"delivered", "sent"} {
			e := customapi.Event{ID: a[1], Customer: receipt.Event.Customer, Kind: "status", At: time.Now().Unix(), Status: state}
			data, _ := json.Marshal(customapi.Envelope{Version: 1, Recipient: t.Account, Events: []customapi.Event{e}})
			if err := h.signed(t, data, false, 200); err != nil {
				return nil, err
			}
		}
		_, st, err = f.Lookup(b, a[1])
		if err != nil || st.Status != "delivered" {
			return nil, errConnector
		}
	} else if a[0] != "receipt" {
		return nil, errConnector
	}
	return labFields{"id": a[1], "status": st.Status, "received": receipt.Event.At}, nil
}

// Check the admission limit against an independent binding so legitimate
// account traffic does not compete with the burst.
func benchBurst(app *application, r *http.Request, s identity.Session, t labTenant, a []string) (any, error) {
	if s.Role != "admin" || len(a) != 1 || t.ID != s.TenantID {
		return nil, errConnector
	}
	b := customapi.Binding{Tenant: t.ID, Connector: t.Binding, Account: t.Account, TaskType: "support"}
	now := time.Now()
	key := make([]byte, 32)
	rand.Read(key)
	t.KeyHex = hex.EncodeToString(key)
	dir, err := os.MkdirTemp(labRoot, "burst-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	f, err := customapi.Open(dir, b, key, func() time.Time { return now }, func(x customapi.Binding) bool { return b == x })
	if err != nil {
		return nil, err
	}
	defer f.Close()
	srv := httptest.NewTLSServer(f)
	defer srv.Close()
	h := labHTTP{client: srv.Client()}
	for batch, size := range []int{32, 32, 1} {
		events := make([]customapi.Event, size)
		for i := range events {
			events[i] = customapi.Event{Kind: "message", ID: fmt.Sprintf("probe-%d-%d", batch, i), At: now.Unix(), Customer: "synthetic", Text: "test"}
		}
		data, _ := json.Marshal(customapi.Envelope{Version: 1, Recipient: t.Account, Events: events})
		code := 200
		if batch == 2 {
			code = 429
		}
		if err := h.signedAt(srv.URL, t, data, false, code); err != nil {
			return nil, err
		}
	}
	return labFields{"admitted": 64, "overflow": 429}, nil
}
