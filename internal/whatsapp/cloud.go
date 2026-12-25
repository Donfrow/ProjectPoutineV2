package whatsapp

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const graphHost = "graph.facebook.com"

// CloudConfig is read from the operator's mounted secret, never a browser DTO.
// The HTTPS authority and port cannot be changed by a binding.
type CloudConfig struct {
	Version string `json:"version"`
	IP      string `json:"ipv4"`
	Token   string `json:"accessToken"`
	CA      string `json:"caPEM"`
}

var graphVersion = regexp.MustCompile(`^v[1-9][0-9]{0,2}\.0$`)
var bearer = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]+$`)
var providerID = regexp.MustCompile(`^[A-Za-z0-9.:_+/=-]{1,512}$`)

func publicAddress(ip netip.Addr) bool {
	if !ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, subnet := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4"} {
		if netip.MustParsePrefix(subnet).Contains(ip) {
			return false
		}
	}
	return true
}

type Outcome struct {
	Status, ProviderID string
	RetrySeconds       int64
}

// Sender writes at most one POST. The supplied gate orders the short wire write
// against assignment changes, STOP and logout. No database locks during the
// network handshake or while waiting for a provider response.
type Sender func(context.Context, Send, func(func() error) error) Outcome

func NewSender(c CloudConfig, phone string) (Sender, error) {
	ip, err := netip.ParseAddr(c.IP)
	pool := x509.NewCertPool()
	if err != nil || !publicAddress(ip) || !number.MatchString(phone) || !graphVersion.MatchString(c.Version) || len(c.Token) < 32 || len(c.Token) > 8192 || !bearer.MatchString(c.Token) || !pool.AppendCertsFromPEM([]byte(c.CA)) {
		return nil, ErrUnavailable
	}
	return cloudSender(c.Version, phone, c.Token, net.JoinHostPort(ip.String(), "443"), &tls.Config{ServerName: graphHost, MinVersion: tls.VersionTLS12, RootCAs: pool}), nil
}

func cloudSender(version, phone, token, address string, cfg *tls.Config) Sender {
	return func(parent context.Context, send Send, gate func(func() error) error) Outcome {
		unknown := Outcome{Status: "unknown"}
		ctx, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		body, _ := json.Marshal(map[string]any{
			"messaging_product": "whatsapp", "recipient_type": "individual", "to": send.Recipient, "type": "text",
			"text":                     map[string]any{"body": send.Request.Text, "preview_url": false},
			"biz_opaque_callback_data": correlation(send),
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+graphHost+"/"+version+"/"+phone+"/messages", bytes.NewReader(body))
		if err != nil {
			return Outcome{Status: "failed"}
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		req.Close = true
		var payload bytes.Buffer
		if req.Write(&payload) != nil {
			return Outcome{Status: "failed"}
		}
		// HTTP/1.1 on one direct connection. No environment proxy, DNS, redirects,
		// idle connection reuse or retry after an ambiguous acknowledgement.
		dial := tls.Dialer{Config: cfg}
		conn, err := dial.DialContext(ctx, "tcp4", address)
		if err != nil {
			return Outcome{Status: "failed"}
		}
		defer conn.Close()
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stop()
		deadline, _ := ctx.Deadline()
		if conn.SetDeadline(deadline) != nil {
			return Outcome{Status: "failed"}
		}
		attempted := false
		err = gate(func() error {
			if ctx.Err() != nil || conn.SetWriteDeadline(time.Now().Add(500*time.Millisecond)) != nil {
				return ErrUnavailable
			}
			attempted = true
			_, err := conn.Write(payload.Bytes())
			return err
		})
		if err != nil {
			if !attempted {
				return Outcome{Status: "failed"}
			}
			return unknown
		}
		resp, err := http.ReadResponse(bufio.NewReader(io.LimitReader(conn, 64<<10)), req)
		if err != nil {
			return unknown
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, (16<<10)+1))
		var data struct {
			Product  string `json:"messaging_product"`
			Contacts []struct {
				ID string `json:"wa_id"`
			} `json:"contacts"`
			Messages []struct {
				ID string `json:"id"`
			} `json:"messages"`
			Error *struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		// Preserve unknown forward-compatible metadata while rejecting duplicate keys.
		var fields map[string]json.RawMessage
		if err != nil || len(raw) > 16<<10 || !wirejson.Decode(raw, &fields) || json.Unmarshal(raw, &data) != nil {
			return unknown
		}
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != 408 && data.Error != nil && data.Error.Code > 0 && len(data.Messages) == 0 {
			rejected := Outcome{Status: "failed"}
			if resp.StatusCode == 429 {
				wait, err := strconv.ParseInt(resp.Header.Get("Retry-After"), 10, 32)
				if err != nil || wait < 1 {
					wait = 60
				}
				rejected.RetrySeconds = min(wait, 86400)
			}
			return rejected
		}
		if resp.StatusCode != 200 || data.Error != nil || data.Product != "whatsapp" || len(data.Messages) != 1 || !providerID.MatchString(data.Messages[0].ID) ||
			!strings.HasPrefix(data.Messages[0].ID, "wamid.") || len(data.Contacts) != 1 || data.Contacts[0].ID != send.Recipient {
			return unknown
		}
		return Outcome{Status: "accepted", ProviderID: data.Messages[0].ID}
	}
}
