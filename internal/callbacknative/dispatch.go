// Package callbacknative defines the private dispatch boundary between the
// reservation worker and the colocated switch receiver.
package callbacknative

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const Path = "/internal/voice/v1/callback-service/dispatch"
const ClientName = "callback-service.projectpoutine-v2.internal"
const ServerName = "callback-native.projectpoutine-v2.svc.cluster.local"

var extension = regexp.MustCompile("^[0-9]{2,12}$")

// ValidTarget accepts canonical private SIP extensions only. No DNS, headers,
// dialplan fragments, carrier prefixes or user-supplied transport parameters.
func ValidTarget(s string) bool {
	if len(s) > 40 || !strings.HasPrefix(s, "sip:") {
		return false
	}
	user, host, ok := strings.Cut(s[4:], "@")
	addr, err := netip.ParseAddrPort(host)
	return ok && extension.MatchString(user) && err == nil && addr.Addr().Is4() && addr.Addr().IsPrivate() && addr.Port() == 5060 && addr.String() == host
}

type Dispatch struct {
	Tenant       string    `json:"tenant"`
	Station      string    `json:"station"`
	Worker       string    `json:"worker"`
	Attempt      string    `json:"attempt"`
	Epoch        int64     `json:"epoch"`
	StationLeg   string    `json:"stationLeg"`
	RecipientLeg string    `json:"recipientLeg"`
	SwitchCore   string    `json:"switchCore"`
	Deadline     time.Time `json:"deadline"`
	Target       string    `json:"target"`
}

type Scope struct {
	Tenant, Station, Target string
	ClientPin               [32]byte
}

// Both sides of the dispatch connection independently pin the permitted
// destinations. A single existing target is also a valid one-entry list.
func TargetAllowed(list, target string) bool {
	if len(list) > 16384 || !ValidTarget(target) {
		return false
	}
	items := strings.Split(list, "\n")
	if len(items) > 512 {
		return false
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if !ValidTarget(item) || seen[item] {
			return false
		}
		seen[item] = true
	}
	return seen[target]
}

func ValidTargets(list string) bool {
	first, _, _ := strings.Cut(list, "\n")
	return TargetAllowed(list, first)
}

func (s Scope) Valid() bool {
	return voicewire.IsUUID(s.Tenant) && voicewire.IsUUID(s.Station) && s.Tenant != s.Station && ValidTargets(s.Target) && s.ClientPin != [32]byte{}
}
func (d Dispatch) Valid(s Scope, now time.Time) bool {
	if !s.Valid() || s.Tenant != d.Tenant || s.Station != d.Station || !TargetAllowed(s.Target, d.Target) || d.Epoch < 1 || !d.Deadline.After(now) || d.Deadline.After(now.Add(30*time.Second)) {
		return false
	}
	seen := map[string]bool{}
	for _, id := range []string{d.Tenant, d.Station, d.Worker, d.Attempt, d.StationLeg, d.RecipientLeg, d.SwitchCore} {
		if !voicewire.IsUUID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}
func (s Scope) Verify(cs tls.ConnectionState) bool {
	if cs.Version != tls.VersionTLS13 || len(cs.VerifiedChains) == 0 || len(cs.PeerCertificates) == 0 {
		return false
	}
	leaf := cs.PeerCertificates[0]
	return !leaf.IsCA && len(leaf.DNSNames) == 1 && leaf.DNSNames[0] == ClientName &&
		len(leaf.ExtKeyUsage) == 1 && leaf.ExtKeyUsage[0] == x509.ExtKeyUsageClientAuth &&
		len(leaf.UnknownExtKeyUsage)+len(leaf.IPAddresses)+len(leaf.EmailAddresses)+len(leaf.URIs) == 0 &&
		sha256.Sum256(leaf.Raw) == s.ClientPin
}

// Handler limits local concurrency. The database consume operation inside
// execute is the durable fence across retries, process death and replicas.
func Handler(scope Scope, execute func(context.Context, Dispatch) bool) http.Handler {
	busy := make(chan struct{}, 1)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.TLS == nil || !scope.Verify(*r.TLS) {
			w.WriteHeader(403)
			return
		}
		if r.Method != "POST" || r.RequestURI != Path || r.Header.Get("Content-Type") != "application/json" || len(r.Header.Values("Content-Type")) != 1 || r.Header.Get("Content-Encoding") != "" {
			w.WriteHeader(400)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1536))
		var d Dispatch
		if err != nil || !wirejson.Decode(body, &d) || !d.Valid(scope, time.Now()) {
			w.WriteHeader(400)
			return
		}
		select {
		case busy <- struct{}{}:
			defer func() { <-busy }()
		default:
			w.WriteHeader(409)
			return
		}
		ctx, cancel := context.WithDeadline(r.Context(), d.Deadline)
		defer cancel()
		if !execute(ctx, d) {
			w.WriteHeader(409)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"attempt": d.Attempt, "epoch": d.Epoch, "status": "accepted"})
	})
}
