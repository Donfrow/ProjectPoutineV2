// Package protecteddigits implements the isolated, parked-leg collection
// boundary. Never mount this receiver on a public or platform mux.
package protecteddigits

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const clientURI = "spiffe://v2.invalid/freeswitch/secure-digits"
const maxOperations = 256

var unavailable = errors.New("protected collection unavailable")
var uuid = regexp.MustCompile("^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")

type Scope struct {
	Tenant, Task, Call, Leg, Session string
	Epoch                            uint64
}
type State struct {
	Scope
	Principal, Role                                string
	Active, Parked, SensitiveDTMF, CriticalLogging bool
	Recording, Bridged, Transcribing, MediaBug     bool
}

// Lookup returns current authenticated workflow and gateway facts, including
// an epoch that changes on transfer, revocation or tenant lifecycle change.
// The media owner keeps protections active to hangup and terminates a failed
// collection. This receiver never has authority to unmask the call.
type Lookup func(Scope) (State, error)
type Event struct {
	Operation string `json:"operation"`
	Sealed    []byte `json:"digitsSealed"`
}
type operation struct {
	scope      Scope
	until      time.Time
	key        *rsa.PublicKey
	claimed    bool
	publishing bool
	sealed     []byte
}

type Receiver struct {
	mu     sync.Mutex
	lookup Lookup
	now    func() time.Time
	ops    map[string]*operation
	keys   map[[32]byte]bool
	calls  map[string]bool
}

func New(lookup Lookup, now func() time.Time) *Receiver {
	return &Receiver{lookup: lookup, now: now, ops: make(map[string]*operation), keys: make(map[[32]byte]bool), calls: make(map[string]bool)}
}
func (r *Receiver) current(x Scope) bool {
	if r.lookup == nil || r.now == nil || x.Epoch == 0 {
		return false
	}
	for _, v := range []string{x.Tenant, x.Task, x.Call, x.Leg, x.Session} {
		if !uuid.MatchString(v) || v == "00000000-0000-0000-0000-000000000000" {
			return false
		}
	}
	s, err := r.lookup(x)
	return err == nil && s.Scope == x && s.Principal == "service:workflow" && s.Role == "service" && s.Active && s.Parked && s.SensitiveDTMF && s.CriticalLogging && !s.Recording && !s.Bridged && !s.Transcribing && !s.MediaBug
}

// Begin accepts only an already protected leg and a one-shot workflow public
// key. A disposable gateway refuses further admissions after its bounded run.
func (r *Receiver) Begin(x Scope, der []byte) (string, error) {
	if len(der) > 1024 {
		return "", unavailable
	}
	key, err := x509.ParsePKCS1PublicKey(der)
	if err != nil || key.N.BitLen() != 2048 || key.E != 65537 {
		return "", unavailable
	}
	hash := sha256.Sum256(x509.MarshalPKCS1PublicKey(key))
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.keys) >= maxOperations || r.calls[x.Call] || r.keys[hash] || !r.current(x) {
		return "", unavailable
	}
	id := rand.Text()
	r.keys[hash] = true
	r.calls[x.Call] = true
	r.ops[id] = &operation{scope: x, until: r.now().Add(15 * time.Second), key: key}
	return id, nil
}

// Release requires the exact trusted execution-complete event, separately
// from the untrusted callback. A failed bus may retry with ciphertext only,
// using the operation as its deduplication key.
func (r *Receiver) Release(x Scope, id string, complete bool, publish func(Event) error) error {
	r.mu.Lock()
	op := r.ops[id]
	if op == nil || op.scope != x || publish == nil || op.publishing {
		r.mu.Unlock()
		return unavailable
	}
	if !complete || !r.now().Before(op.until) {
		delete(r.ops, id)
		r.mu.Unlock()
		return unavailable
	}
	if len(op.sealed) == 0 || !r.current(x) {
		r.mu.Unlock()
		return unavailable
	}
	op.publishing = true
	event := Event{id, append([]byte(nil), op.sealed...)}
	r.mu.Unlock()
	err := publish(event)
	r.mu.Lock()
	defer r.mu.Unlock()
	op.publishing = false
	if err != nil {
		return unavailable
	}
	delete(r.ops, id)
	return nil
}

func sealLabel(x Scope, id string) []byte {
	b, _ := json.Marshal(struct {
		Scope
		Operation string
	}{x, id})
	return b
}

func (r *Receiver) ServeHTTP(w http.ResponseWriter, q *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	reject := func() { w.WriteHeader(http.StatusForbidden) }
	if q.TLS == nil || len(q.TLS.VerifiedChains) == 0 || len(q.TLS.PeerCertificates) == 0 || q.Method != "POST" || q.URL.RawQuery != "" || q.URL.ForceQuery || q.URL.RawPath != "" || q.ProtoMajor != 1 || len(q.Header.Values("X-Call-ID")) != 1 {
		reject()
		return
	}
	peer := q.TLS.PeerCertificates[0]
	if len(peer.URIs) != 1 || peer.URIs[0].String() != clientURI {
		reject()
		return
	}
	path := strings.Split(q.URL.Path, "/")
	if len(path) != 3 || path[0] != "" || (path[1] != "claim" && path[1] != "result") {
		reject()
		return
	}
	id := path[2]
	// ReadFull conflates a normal short body with a truncated HTTP frame.
	// Require a clean EOF before accepting even an otherwise valid prefix.
	buf, err := io.ReadAll(io.LimitReader(q.Body, 17))
	defer clear(buf)
	n := len(buf)
	// A malformed or oversized result consumes a claimed operation too.
	completeBody := err == nil && (q.ContentLength < 0 || q.ContentLength == int64(n))
	r.mu.Lock()
	defer r.mu.Unlock()
	op := r.ops[id]
	if op == nil || q.Header.Get("X-Call-ID") != op.scope.Call || !r.current(op.scope) || !r.now().Before(op.until) {
		reject()
		return
	}
	if path[1] == "claim" {
		if op.claimed || !completeBody || n != 0 {
			reject()
			return
		}
		op.claimed = true
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintf(w, "%s\n16\n10000\ntrue\n/voice-runtime/prompts/secure.wav\n#\n", op.scope.Call)
		return
	}
	if !op.claimed || op.key == nil {
		reject()
		return
	}
	key := op.key
	op.key = nil
	valid := completeBody && n > 0 && n <= 16 && len(q.Header.Values("X-Outcome")) == 1 && q.Header.Get("X-Outcome") == "ok"
	for _, b := range buf[:n] {
		valid = valid && b >= '0' && b <= '9'
	}
	if !valid {
		delete(r.ops, id)
		reject()
		return
	}
	sealed, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, key, buf[:n], sealLabel(op.scope, id))
	if err != nil {
		delete(r.ops, id)
		reject()
		return
	}
	op.sealed = sealed
	w.WriteHeader(http.StatusAccepted)
}

// Use dedicated CA pools for this link. ClientConfig additionally pins the
// gateway leaf and leaves normal hostname and chain verification enabled.
func ServerConfig(cert tls.Certificate, roots *x509.CertPool) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, NextProtos: []string{"http/1.1"}}
}
func ClientConfig(cert tls.Certificate, roots *x509.CertPool, pin [32]byte) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, RootCAs: roots, ServerName: "127.0.0.1", NextProtos: []string{"http/1.1"}, VerifyConnection: func(c tls.ConnectionState) error {
		if roots == nil || len(c.VerifiedChains) == 0 || len(c.PeerCertificates) == 0 || sha256.Sum256(c.PeerCertificates[0].Raw) != pin {
			return unavailable
		}
		return nil
	}}
}
