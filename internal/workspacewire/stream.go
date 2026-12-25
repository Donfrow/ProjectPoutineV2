// Package workspacewire defines the single browser upgrade accepted by the
// local portal and the tenant gateway. Tickets never appear in the URL.
package workspacewire

import (
	"encoding/base64"
	"net/http"
	"strings"
)

const Protocol = "ppv2.workspace.v1"

func Upgrade(r *http.Request, origin string) (string, bool) {
	one := func(k string) string {
		if h := r.Header.Values(k); len(h) == 1 {
			return h[0]
		}
		return ""
	}
	if r.Method != http.MethodGet || r.TLS == nil || r.ProtoMajor != 1 || r.ProtoMinor != 1 ||
		(r.URL.Path != "/api/agent/updates/stream" && r.URL.Path != "/api/supervisor/updates/stream") ||
		r.URL.RawPath != "" || r.URL.EscapedPath() != r.URL.Path || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		r.ContentLength != 0 || len(r.TransferEncoding) != 0 || len(r.Header.Values("Authorization")) != 0 ||
		one("Origin") != origin || !strings.EqualFold(one("Upgrade"), "websocket") ||
		one("Sec-WebSocket-Version") != "13" {
		return "", false
	}
	upgrade := false
	for _, v := range strings.Split(one("Connection"), ",") {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "upgrade":
			upgrade = true
		case "keep-alive":
		default:
			return "", false
		}
	}
	key, err := base64.StdEncoding.Strict().DecodeString(one("Sec-WebSocket-Key"))
	if err != nil || len(key) != 16 || !upgrade {
		return "", false
	}
	protocol, proof, ok := strings.Cut(one("Sec-WebSocket-Protocol"), ",")
	proof = strings.TrimSpace(proof)
	if !ok || protocol != Protocol || !strings.HasPrefix(proof, "ticket.") || len(proof) != 7+95 {
		return "", false
	}
	ticket := proof[7:]
	_, err = base64.RawURLEncoding.Strict().DecodeString(ticket)
	return ticket, err == nil
}
