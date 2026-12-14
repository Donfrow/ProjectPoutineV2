package voicewire

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const (
	CallbackStationPairPath   = "/internal/voice/v2/callback-station/evidence"
	CallbackStationWitnessDNS = "callback-station-witness.projectpoutine-v2.internal"
	callbackStationAddress    = "127.0.0.1:9443"
	maxStationPairAckBytes    = 512
)

type CallbackStationPairScope struct {
	Tenant        string `json:"tenant"`
	Attempt       string `json:"attempt"`
	Runtime       string `json:"runtime"`
	SwitchCore    string `json:"switchCore"`
	AdapterBoot   string `json:"adapterBoot"`
	ObservationID string `json:"observationId"`
}

func (scope CallbackStationPairScope) Valid() bool {
	return IsUUID(scope.Tenant) && IsUUID(scope.Attempt) && IsUUID(scope.Runtime) && IsUUID(scope.SwitchCore) &&
		IsUUID(scope.AdapterBoot) && IsUUID(scope.ObservationID)
}

type CallbackStationPair struct {
	Tenant        string                  `json:"tenant"`
	Attempt       string                  `json:"attempt"`
	Runtime       string                  `json:"runtime"`
	SwitchCore    string                  `json:"switchCore"`
	AdapterBoot   string                  `json:"adapterBoot"`
	ObservationID string                  `json:"observationId"`
	Leg           string                  `json:"leg"`
	CommitAt      time.Time               `json:"commitAt"`
	Park          CallbackStationPairFact `json:"park"`
	Terminal      CallbackStationPairFact `json:"terminal"`
}

type CallbackStationPairFact struct {
	Sequence int64     `json:"sequence"`
	RawAt    time.Time `json:"rawAt"`
}

type CallbackStationPairAck struct {
	Outcome    string    `json:"outcome"`
	Digest     string    `json:"digest"`
	RecordedAt time.Time `json:"recordedAt"`
}

func (pair CallbackStationPair) Valid() bool {
	scope := CallbackStationPairScope{
		Tenant: pair.Tenant, Attempt: pair.Attempt, Runtime: pair.Runtime,
		SwitchCore: pair.SwitchCore, AdapterBoot: pair.AdapterBoot, ObservationID: pair.ObservationID,
	}
	return scope.Valid() && IsUUID(pair.Leg) && pair.Park.Sequence > 0 && pair.Terminal.Sequence > pair.Park.Sequence &&
		validPrivateCallbackStationClock(pair.CommitAt) && validPrivateCallbackStationClock(pair.Park.RawAt) &&
		validPrivateCallbackStationClock(pair.Terminal.RawAt)
}

func validPrivateCallbackStationClock(at time.Time) bool {
	return at.UnixMicro() > 0 && at.Year() <= 9999 && at == at.UTC().Truncate(time.Microsecond)
}

type callbackStationPrivateTransport struct {
	*http.Transport
	leaf       *x509.Certificate
	paths      []string
	enrollment *CallbackStationEnrollmentPlan
	wrap       *CallbackPhysicalWrapPlan
}

func (transport *callbackStationPrivateTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if len(transport.paths) != 0 {
		if request.Method != http.MethodPost || request.URL.Scheme != "https" ||
			request.URL.Host != ServerName || request.Host != ServerName ||
			request.URL.User != nil || request.URL.Opaque != "" || request.URL.RawPath != "" ||
			request.URL.RawQuery != "" || request.URL.ForceQuery || request.URL.Fragment != "" ||
			request.GetBody != nil || !slices.Contains(transport.paths, request.URL.EscapedPath()) {
			if request.Body != nil {
				_ = request.Body.Close()
			}
			return nil, errors.New("unexpected private callback request")
		}
	}
	return transport.Transport.RoundTrip(request)
}

func newCallbackStationHTTPClient(transport *callbackStationPrivateTransport) *http.Client {
	return &http.Client{
		Transport: transport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// NewCallbackStationPrivateClient establishes a fresh direct TLS connection to
// the private local voice listener. The provided leaf determines its authority.
func NewCallbackStationPrivateClient(identity tls.Certificate, roots *x509.CertPool) (*http.Client, error) {
	return newCallbackStationPrivateClient(identity, roots, callbackStationAddress, false)
}

// NewCallbackPhysicalEndPrivateClient uses a pinned ClusterIP for the dedicated
// End worker. The IP only selects the TCP destination. The original ingress DNS
// name remains the TLS server identity and HTTP host.
func NewCallbackPhysicalEndPrivateClient(identity tls.Certificate, roots *x509.CertPool, address string) (*http.Client, error) {
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil || !endpoint.Addr().Is4() || !endpoint.Addr().IsPrivate() || endpoint.Port() != 9443 || endpoint.String() != address {
		return nil, errors.New("invalid private callback End endpoint")
	}
	return newCallbackStationPrivateClient(identity, roots, address, true)
}

func newCallbackStationPrivateClient(identity tls.Certificate, roots *x509.CertPool, address string, endOnly bool) (*http.Client, error) {
	if roots == nil || len(identity.Certificate) == 0 || identity.PrivateKey == nil {
		return nil, errors.New("invalid private callback station TLS identity")
	}
	leaf, err := x509.ParseCertificate(identity.Certificate[0])
	if err != nil {
		return nil, errors.New("invalid private callback station TLS leaf")
	}
	config := &tls.Config{
		MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13,
		ServerName: ServerName, RootCAs: roots, Certificates: []tls.Certificate{identity},
		NextProtos: []string{"http/1.1"},
	}
	var paths []string
	if endOnly {
		if !CallbackStationLeafHasPurpose(leaf, CallbackPhysicalEndWorkerName) ||
			len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
			return nil, errors.New("private callback End TLS identity has the wrong purpose")
		}
		config.VerifyConnection = func(state tls.ConnectionState) error {
			if !verifiedStationClaimTLS(&state) || !CallbackStationLeafHasPurpose(state.PeerCertificates[0], ServerName) {
				return errors.New("private callback End server TLS identity did not match")
			}
			return nil
		}
		paths = []string{CallbackPhysicalEndDispatchPath, CallbackPhysicalEndClaimPath, CallbackPhysicalConnectedEndClaimPath}
	}
	return newCallbackStationHTTPClient(newCallbackStationDirectTransport(config, leaf, address, paths)), nil
}

func newCallbackStationDirectTransport(config *tls.Config, leaf *x509.Certificate, address string,
	paths []string) *callbackStationPrivateTransport {
	dialer := tls.Dialer{NetDialer: &net.Dialer{Timeout: time.Second}, Config: config}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	transport := &http.Transport{
		Protocols: protocols,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("private callback station requires TLS")
		},
		DialTLSContext: func(ctx context.Context, network, target string) (net.Conn, error) {
			if network != "tcp" || target != ServerName+":443" {
				return nil, errors.New("unexpected private callback station dial target")
			}
			ctx, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			return dialer.DialContext(ctx, "tcp4", address)
		},
		ResponseHeaderTimeout:  4 * time.Second,
		MaxResponseHeaderBytes: 4 << 10,
		DisableKeepAlives:      true,
		DisableCompression:     true,
	}
	return &callbackStationPrivateTransport{Transport: transport, leaf: leaf, paths: paths}
}

var errStationPairUnacknowledged = errors.New("station pair did not receive an exact durable acknowledgment")

// SubmitCallbackStationPair posts one pair and returns only an exact durable ACK.
func SubmitCallbackStationPair(ctx context.Context, client *http.Client, pair CallbackStationPair) (CallbackStationPairAck, error) {
	if client == nil || !pair.Valid() {
		return CallbackStationPairAck{}, errStationPairUnacknowledged
	}
	body, err := json.Marshal(pair)
	if err != nil {
		return CallbackStationPairAck{}, errStationPairUnacknowledged
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+ServerName+CallbackStationPairPath, bytes.NewReader(body))
	if err != nil {
		return CallbackStationPairAck{}, errStationPairUnacknowledged
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return CallbackStationPairAck{}, errStationPairUnacknowledged
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || len(res.Header.Values("Content-Type")) != 1 || res.Header.Get("Content-Type") != "application/json" ||
		res.Header.Get("Content-Encoding") != "" {
		return CallbackStationPairAck{}, errStationPairUnacknowledged
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxStationPairAckBytes+1))
	var ack CallbackStationPairAck
	if err != nil || len(data) > maxStationPairAckBytes || !wirejson.Decode(data, &ack) ||
		(ack.Outcome != "stored" && ack.Outcome != "replayed") || !validPrivateCallbackStationClock(ack.RecordedAt) ||
		ack.RecordedAt.Before(pair.CommitAt) || ack.RecordedAt.Before(pair.Park.RawAt) || ack.RecordedAt.Before(pair.Terminal.RawAt) {
		return CallbackStationPairAck{}, errStationPairUnacknowledged
	}
	canonical, err := json.Marshal(ack)
	digest := sha256.Sum256(body)
	if err != nil || !bytes.Equal(data, append(canonical, '\n')) || ack.Digest != hex.EncodeToString(digest[:]) {
		return CallbackStationPairAck{}, errStationPairUnacknowledged
	}
	return ack, nil
}
