//go:build connectorlab

package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/wirejson"
)

const labListen = "127.0.0.1:8443"

// Generate a new certificate only after obtaining the exclusive listener and
// state lease. A failed replacement must not overwrite the live server's pin.
func labServerCert() (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: serial, NotBefore: now.Add(-time.Minute), NotAfter: now.AddDate(1, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	f, err := os.CreateTemp(labRoot, ".ca-")
	if err != nil {
		return tls.Certificate{}, err
	}
	defer os.Remove(f.Name())
	err = pem.Encode(f, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(f.Name(), labRoot+"/ca.pem")
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, err
}

// This build starts only the services needed for the synthetic accounts.
var labPublicRoute = regexp.MustCompile("^(GET /(healthz|api/admin/connectors|api/agent/(email|connectors/customApi)/[a-f0-9-]{36})|POST /(api/(login|logout|agent/(availability|next|accept|wrap|complete|email/[a-f0-9-]{36}/replies))|webhooks/custom-api/[a-f0-9-]{36}/[a-f0-9-]{36}))$")

func labHandler(app *application, config labConfig, instance string, stop func()) http.Handler {
	secret := config.Control
	normal := app.routes()
	lookup := http.NewServeMux()
	benchRegister(lookup, app, config)
	lookup.HandleFunc("GET /api/agent/email/{task}/replies/{request}", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		box := app.tenantMailbox(r.Context(), s.TenantID)
		if box == nil {
			w.WriteHeader(404)
			return
		}
		id, status, err := box.LabReply(r.Context(), s.TenantID, s.UserID, r.PathValue("task"), r.PathValue("request"))
		if err != nil {
			w.WriteHeader(404)
			return
		}
		write(w, 200, map[string]string{"messageId": id, "status": status})
	}))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Host != app.host || r.URL.RawPath != "" || r.URL.RawQuery != "" {
			w.WriteHeader(403)
			return
		}
		route := r.Method + " " + r.URL.Path
		if _, pattern := lookup.Handler(r); pattern != "" {
			lookup.ServeHTTP(w, r)
			return
		}
		if labPublicRoute.MatchString(route) {
			normal.ServeHTTP(w, r)
			return
		}
		if len(r.Header.Values("X-Lab-Control")) != 1 || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Lab-Control")), []byte(secret)) != 1 || r.Header.Get("Cookie") != "" {
			w.WriteHeader(403)
			return
		}
		switch route {
		case "GET /lab/status":
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			ready := true
			for _, c := range app.connectors {
				ready = ready && c.status.Load() == "ready" && c.enabled(ctx, app)
			}
			write(w, 200, map[string]any{"instance": instance, "ready": ready})
		case "POST /lab/stop":
			w.WriteHeader(204)
			stop()
		case "POST /lab/reconcile":
			var input struct {
				MessageID string `json:"messageId"`
				Recipient string `json:"recipient"`
			}
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
			if err != nil || !wirejson.Decode(raw, &input) || input.MessageID == "" || input.Recipient == "" {
				w.WriteHeader(409)
				return
			}
			// The control caller cannot establish receipt by assertion. Only
			// the independent fixture can supply the matching delivery record.
			proof, err := labReceipts()
			mail := app.connectors[2]
			if err != nil || proof.Sent < 1 || proof.MessageID != input.MessageID || proof.Recipient != input.Recipient ||
				!mail.enabled(r.Context(), app) || mail.box.Reconcile(r.Context(), mail.tenant, input.MessageID, input.Recipient) != nil {
				w.WriteHeader(409)
				return
			}
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
		}
	})
}

func labServe(c labConfig) error {
	if len(c.Control) < 32 || len(c.Tenants) != 3 {
		return errors.New("invalid lab profile")
	}
	ln, err := net.Listen("tcp4", labListen)
	if err != nil {
		return err
	}
	defer ln.Close()
	const dsn = "host=/var/run/postgresql dbname=ppv2_lab sslmode=disable user="
	auth, err := sql.Open("pgx", dsn+"v2_identity")
	if err != nil {
		return err
	}
	defer auth.Close()
	work, err := sql.Open("pgx", dsn+"v2_routing")
	if err != nil {
		return err
	}
	defer work.Close()
	app := &application{host: labListen, origin: "https://" + labListen, identity: identity.New(auth), router: routing.New(work), routingDB: work, databases: []*sql.DB{auth, work}, hashSlots: make(chan struct{}, 4)}
	if err := app.loadConnectors(labRoot+"/connectors.json", labRoot+"/state"); err != nil {
		return err
	}
	defer app.closeConnectors()
	if len(app.connectors) != 3 || app.connectors[0].kind != "customApi" || app.connectors[1].kind != "customApi" || app.connectors[2].box == nil {
		return errors.New("invalid lab bindings")
	}
	for i, conn := range app.connectors {
		if conn.tenant != c.Tenants[i].ID || conn.queue != c.Tenants[i].Queue {
			return errors.New("unexpected lab destination")
		}
	}
	cert, err := labServerCert()
	if err != nil {
		return err
	}
	var id [16]byte
	rand.Read(id[:])
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	workerDone := make(chan struct{})
	go func() { defer close(workerDone); benchCallbackWorker(ctx, c) }()
	server := http.Server{Handler: labHandler(app, c, hex.EncodeToString(id[:]), stop),
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 16384,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}}
	for _, conn := range app.connectors {
		go conn.run(ctx, app)
	}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(ln, "", ""); stop() }()
	<-ctx.Done()
	drain, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(drain); err != nil {
		server.Close()
	}
	for _, conn := range app.connectors {
		<-conn.done
	}
	<-workerDone
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
