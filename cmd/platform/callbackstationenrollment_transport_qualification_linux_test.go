//go:build callbackenrollmenttransportqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

type enrollmentTestKeypair struct {
	Certificate []byte `json:"certificate"`
	Key         []byte `json:"key"`
}

type enrollmentTransportFixture struct {
	CA       []byte                `json:"ca"`
	Pin      [sha256.Size]byte     `json:"pin"`
	Identity enrollmentTestKeypair `json:"identity"`
	Unpinned enrollmentTestKeypair `json:"unpinned"`
}

func TestCallbackStationEnrollmentTransportAcrossPods(t *testing.T) {
	mode := os.Getenv("V2_ENROLLMENT_TRANSPORT_QA_MODE")
	if mode == "" {
		t.Skip("requires isolated enrollment receiver and client Pods")
	}
	root := os.Getenv("V2_ENROLLMENT_TRANSPORT_QA_ROOT")
	if root != "/probe" && (root != "/station-db" || mode != "prepare") {
		t.Fatal("unexpected disposable enrollment file scope")
	}
	switch mode {
	case "prepare":
		enrollmentTransportPrepare(t, root)
	case "listen":
		enrollmentTransportListen(t, root)
	case "authorized":
		enrollmentTransportAuthorized(t, root)
	case "denied":
		address := enrollmentTransportIP(t, "V2_ENROLLMENT_TRANSPORT_QA_IP", "9443")
		probe, err := net.DialTimeout("tcp4", address, time.Second)
		if err == nil {
			probe.Close()
			t.Fatal("an unselected Pod connected to enrollment ClusterIP")
		}
		fmt.Println("ENROLLMENT_TRANSPORT_NETWORK_DENIED")
	default:
		t.Fatal("unknown disposable enrollment transport operation")
	}
}

func enrollmentTransportPrepare(t *testing.T, root string) {
	t.Helper()
	keypair := func(identity tls.Certificate) enrollmentTestKeypair {
		t.Helper()
		key, err := x509.MarshalPKCS8PrivateKey(identity.PrivateKey)
		if err != nil {
			t.Fatal("could not encode disposable identity")
		}
		return enrollmentTestKeypair{
			Certificate: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: identity.Certificate[0]}),
			Key:         pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
		}
	}
	server := newStationServiceFixtureTLS(t)
	ca, launcher, unpinned := newCallbackFixtureClients(t, callbackStationEnrollmentName)
	pin := sha256.Sum256(launcher.Certificate[0])
	receiver := enrollmentTransportFixture{CA: ca.Raw, Pin: pin, Identity: keypair(server.server)}
	client := enrollmentTransportFixture{CA: server.ca.Raw, Identity: keypair(launcher), Unpinned: keypair(unpinned)}
	for name, fixture := range map[string]enrollmentTransportFixture{"receiver.json": receiver, "client.json": client} {
		raw, err := json.Marshal(fixture)
		if err != nil || os.WriteFile(filepath.Join(root, name), raw, 0600) != nil {
			t.Fatal("could not stage disposable credential bundle")
		}
	}
	if err := os.WriteFile(filepath.Join(root, "leaf.sha256"), []byte(hex.EncodeToString(pin[:])), 0600); err != nil {
		t.Fatal("could not stage disposable enrollment leaf pin")
	}
}

func enrollmentTransportIP(t *testing.T, variable, port string) string {
	t.Helper()
	text := os.Getenv(variable)
	ip, err := netip.ParseAddr(text)
	if err != nil || !ip.Is4() || !ip.IsPrivate() || ip.String() != text {
		t.Fatal("expected a canonical disposable private IPv4 address")
	}
	return net.JoinHostPort(text, port)
}

func enrollmentTransportInputs(t *testing.T, root, bundle string) (enrollmentTransportFixture, callbackStationEnrollmentRequest, *x509.Certificate) {
	t.Helper()
	var credentials enrollmentTransportFixture
	var scope callbackStationEnrollmentRequest
	for name, destination := range map[string]any{bundle: &credentials, "scope.json": &scope} {
		data, err := os.ReadFile(filepath.Join(root, name))
		if err != nil || !wirejson.Decode(bytes.TrimSpace(data), destination) {
			t.Fatal("could not read disposable receipt input")
		}
	}
	ca, err := x509.ParseCertificate(credentials.CA)
	if !scope.valid() || err != nil || !ca.IsCA {
		t.Fatal("invalid disposable receipt scope or root")
	}
	return credentials, scope, ca
}

func enrollmentTransportListen(t *testing.T, root string) {
	t.Helper()
	fixture, scope, ca := enrollmentTransportInputs(t, root, "receiver.json")
	database, password := os.Getenv("V2_ENROLLMENT_QA_DATABASE"), os.Getenv("V2_ENROLLMENT_QA_EXECUTOR_PASSWORD")
	if !regexp.MustCompile(`^ppv2_enrollment_qa_[a-f0-9]{12}$`).MatchString(database) ||
		!regexp.MustCompile(`^[a-f0-9]{64}$`).MatchString(password) {
		t.Fatal("disposable enrollment database authority is invalid")
	}
	dsn := &url.URL{Scheme: "postgres", User: url.UserPassword(callbackStationEnrollmentRole, password),
		Host: enrollmentTransportIP(t, "V2_ENROLLMENT_TRANSPORT_QA_POSTGRES_IP", "5432"),
		Path: "/" + database, RawQuery: "sslmode=disable&connect_timeout=2"}
	connection, err := pgx.ParseConfig(dsn.String())
	if err != nil {
		t.Fatal("could not configure disposable executor")
	}
	db := stdlib.OpenDB(*connection)
	defer db.Close()
	check, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	verified, err := beginCallbackStationServiceTransaction(check, db, callbackStationEnrollmentRole)
	if err == nil {
		_ = verified.Rollback()
	}
	cancel()
	if err != nil {
		t.Fatal("isolated receiver could not authenticate its exact executor role")
	}
	transport := &callbackStationEnrollmentTransport{db: db, clientCA: ca, leaf: fixture.Pin,
		tenant: scope.Tenant, generation: scope.Generation}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	keypair, err := tls.X509KeyPair(fixture.Identity.Certificate, fixture.Identity.Key)
	if err != nil {
		t.Fatal("could not load disposable server identity")
	}
	listener, err := net.Listen("tcp4", ":9443")
	if err != nil {
		t.Fatal("could not listen on the disposable enrollment receiver")
	}
	server := &http.Server{ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 4 * time.Second,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots,
			Certificates: []tls.Certificate{keypair}, VerifyConnection: transport.verifyConnection, NextProtos: []string{"http/1.1"}},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Enrollment-QA-Drop") != "1" {
				transport.ServeHTTP(w, r)
				return
			}
			record := httptest.NewRecorder()
			transport.ServeHTTP(record, r)
			if record.Code != http.StatusOK || strings.TrimSpace(record.Body.String()) != `{"outcome":"stored"}` {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			conn, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				return
			}
			fmt.Println("ENROLLMENT_TRANSPORT_COMMITTED_REPLY_DROPPED")
			conn.Close()
		})}
	ctx, stop := context.WithTimeout(t.Context(), 45*time.Second)
	defer stop()
	go func() { <-ctx.Done(); _ = server.Close() }()
	fmt.Println("ENROLLMENT_TRANSPORT_READY")
	if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
		t.Fatal("disposable receipt receiver exited unexpectedly")
	}
}

func enrollmentTransportAuthorized(t *testing.T, root string) {
	t.Helper()
	fixture, scope, ca := enrollmentTransportInputs(t, root, "client.json")
	address := enrollmentTransportIP(t, "V2_ENROLLMENT_TRANSPORT_QA_IP", "9443")
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	newClient := func(identity enrollmentTestKeypair) *http.Client {
		t.Helper()
		keypair, err := tls.X509KeyPair(identity.Certificate, identity.Key)
		if err != nil {
			t.Fatal("could not load disposable launcher identity")
		}
		dial := &tls.Dialer{NetDialer: &net.Dialer{Timeout: time.Second},
			Config: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: voicewire.ServerName,
				Certificates: []tls.Certificate{keypair}, NextProtos: []string{"http/1.1"}}}
		network := &http.Transport{DisableKeepAlives: true, DialTLSContext: func(ctx context.Context, network, target string) (net.Conn, error) {
			if network != "tcp" || target != voicewire.ServerName+":443" {
				return nil, errors.New("unexpected disposable enrollment dial target")
			}
			return dial.DialContext(ctx, "tcp4", address)
		}}
		t.Cleanup(network.CloseIdleConnections)
		return &http.Client{Transport: network, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}}
	}
	request := func(client *http.Client, input callbackStationEnrollmentRequest, drop bool) (int, string, error) {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost,
			"https://"+voicewire.ServerName+callbackStationEnrollmentPath, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		req.GetBody = nil
		req.Header.Set("Content-Type", "application/json")
		if drop {
			req.Header.Set("X-Enrollment-QA-Drop", "1")
		}
		reply, err := client.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer reply.Body.Close()
		body, err := io.ReadAll(io.LimitReader(reply.Body, 513))
		return reply.StatusCode, strings.TrimSpace(string(body)), err
	}
	if _, _, err := request(newClient(fixture.Unpinned), scope, false); err == nil {
		t.Fatal("unpinned enrollment leaf passed private TLS")
	}
	client := newClient(fixture.Identity)
	if _, _, err := request(client, scope, true); !errors.Is(err, io.EOF) {
		t.Fatal("the first enrollment request did not lose its response before HTTP bytes")
	}
	if status, body, err := request(client, scope, false); err != nil || status != http.StatusOK || body != `{"outcome":"replayed"}` {
		t.Fatal("exact private enrollment replay did not return only its durable outcome")
	}
	scope.Tenant = "90000000-0000-4000-8000-000000000009"
	if status, body, err := request(client, scope, false); err != nil || status != http.StatusNotFound || body != "" {
		t.Fatal("private enrollment did not reject crossed tenant before the database")
	}
	fmt.Println("ENROLLMENT_TRANSPORT_CLUSTERIP_REPLAY_PASSED")
}
