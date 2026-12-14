package voicewire

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"net/http"
	"net/netip"
	"time"
)

const (
	CallbackStationEnrollmentName        = "callback-station-enrollment.projectpoutine-v2.internal"
	CallbackStationEnrollmentPath        = "/internal/voice/v1/callback-station/enrollment/prepare"
	CallbackStationEnrollmentLookupPath  = "/internal/voice/v1/callback-station/enrollment/lookup"
	CallbackStationEnrollmentPromotePath = "/internal/voice/v1/callback-station/enrollment/promote"
)

// CallbackStationEnrollmentPlan describes one approved, already reserved attempt.
// PostgreSQL independently checks the original prearmed Reserve request.
type CallbackStationEnrollmentPlan struct {
	Tenant         string    `json:"tenant"`
	Attempt        string    `json:"attempt"`
	Request        string    `json:"request"`
	ReserveRequest string    `json:"reserveRequest"`
	Generation     string    `json:"generation"`
	Pod            string    `json:"pod"`
	Core           string    `json:"core"`
	AdapterBoot    string    `json:"adapterBoot"`
	Endpoint       string    `json:"endpoint"`
	ServerSHA256   string    `json:"serverSha256"`
	ClientSHA256   string    `json:"clientSha256"`
	Deadline       time.Time `json:"deadline"`
}

func (plan CallbackStationEnrollmentPlan) Valid(now time.Time) bool {
	for _, id := range []string{plan.Tenant, plan.Attempt, plan.Request, plan.ReserveRequest,
		plan.Generation, plan.Pod, plan.Core, plan.AdapterBoot} {
		if !IsUUID(id) {
			return false
		}
	}
	endpoint, err := netip.ParseAddrPort(plan.Endpoint)
	return err == nil && endpoint.Addr().Is4() && endpoint.Addr().IsPrivate() && endpoint.Port() == 9443 &&
		endpoint.String() == plan.Endpoint && plan.Request != plan.ReserveRequest && plan.ServerSHA256 != plan.ClientSHA256 &&
		validCallbackPrivatePin(plan.ServerSHA256) && validCallbackPrivatePin(plan.ClientSHA256) &&
		validPrivateCallbackStationClock(plan.Deadline) && plan.Deadline.After(now) &&
		!plan.Deadline.After(now.Add(30*time.Second))
}

func validCallbackPrivatePin(pin string) bool {
	var bytes [sha256.Size]byte
	if len(pin) != hex.EncodedLen(len(bytes)) {
		return false
	}
	length, err := hex.Decode(bytes[:], []byte(pin))
	return err == nil && length == len(bytes) && bytes != ([sha256.Size]byte{}) && hex.EncodeToString(bytes[:]) == pin
}

func NewCallbackStationEnrollmentClient(identity tls.Certificate, roots *x509.CertPool,
	plan CallbackStationEnrollmentPlan) (*http.Client, error) {
	return newCallbackStationEnrollmentClient(identity, roots, plan, plan.Endpoint)
}

func newCallbackStationEnrollmentClient(identity tls.Certificate, roots *x509.CertPool,
	plan CallbackStationEnrollmentPlan, address string) (*http.Client, error) {
	if !plan.Valid(time.Now()) {
		return nil, errors.New("invalid callback enrollment client configuration")
	}
	transport, err := newPinnedCallbackPrivateTransport(identity, roots, address, CallbackStationEnrollmentName,
		plan.ClientSHA256, plan.ServerSHA256,
		[]string{CallbackStationEnrollmentLookupPath, CallbackStationEnrollmentPath, CallbackStationEnrollmentPromotePath})
	if err != nil {
		return nil, err
	}
	transport.enrollment = &plan
	return newCallbackStationHTTPClient(transport), nil
}

func newPinnedCallbackPrivateTransport(identity tls.Certificate, roots *x509.CertPool, address, purpose,
	clientPin, serverPin string, paths []string) (*callbackStationPrivateTransport, error) {
	if roots == nil || len(identity.Certificate) != 1 || identity.PrivateKey == nil {
		return nil, errors.New("invalid pinned private callback client configuration")
	}
	leaf, err := x509.ParseCertificate(identity.Certificate[0])
	if err != nil || !CallbackStationLeafHasPurpose(leaf, purpose) || leaf.IsCA ||
		len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(leaf.UnknownExtKeyUsage) != 0 ||
		callbackPrivateCertificateSHA256(leaf) != clientPin {
		return nil, errors.New("private callback client TLS identity differs from the plan")
	}
	config := &tls.Config{
		MinVersion: tls.VersionTLS13, MaxVersion: tls.VersionTLS13, ServerName: ServerName, RootCAs: roots,
		Certificates: []tls.Certificate{identity}, NextProtos: []string{"http/1.1"},
		VerifyConnection: func(state tls.ConnectionState) error {
			if !verifiedStationClaimTLS(&state) || !CallbackStationLeafHasPurpose(state.PeerCertificates[0], ServerName) ||
				callbackPrivateCertificateSHA256(state.PeerCertificates[0]) != serverPin {
				return errors.New("private callback server TLS identity differs from the plan")
			}
			return nil
		},
	}
	return newCallbackStationDirectTransport(config, leaf, address, paths), nil
}

func callbackPrivateCertificateSHA256(cert *x509.Certificate) string {
	digest := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(digest[:])
}

var errCallbackEnrollmentUnacknowledged = errors.New("callback enrollment did not receive the exact acknowledgment")

// EnrollCallbackStation never issues a native command. Exact replay uses the
// original protected plan, including the enrollment request and deadline.
func EnrollCallbackStation(ctx context.Context, client *http.Client, plan CallbackStationEnrollmentPlan) (string, error) {
	if client == nil || !plan.Valid(time.Now()) {
		return "", errCallbackEnrollmentUnacknowledged
	}
	transport, ok := client.Transport.(*callbackStationPrivateTransport)
	if !ok || transport == nil || transport.enrollment == nil || *transport.enrollment != plan {
		return "", errCallbackEnrollmentUnacknowledged
	}
	ctx, cancel := context.WithDeadline(ctx, plan.Deadline)
	defer cancel()
	lookup := struct {
		Tenant      string `json:"tenant"`
		Generation  string `json:"generation"`
		Pod         string `json:"pod"`
		Core        string `json:"core"`
		AdapterBoot string `json:"adapterBoot"`
	}{plan.Tenant, plan.Generation, plan.Pod, plan.Core, plan.AdapterBoot}
	var found struct {
		Attempt string `json:"attempt"`
	}
	if _, err := postCallbackPrivateJSON(ctx, client, CallbackStationEnrollmentName,
		CallbackStationEnrollmentLookupPath, lookup, &found, 512); err != nil || found.Attempt != plan.Attempt {
		return "", errCallbackEnrollmentUnacknowledged
	}
	request := struct {
		Tenant      string `json:"tenant"`
		Attempt     string `json:"attempt"`
		Request     string `json:"request"`
		Generation  string `json:"generation"`
		Pod         string `json:"pod"`
		Core        string `json:"core"`
		AdapterBoot string `json:"adapterBoot"`
	}{plan.Tenant, plan.Attempt, plan.Request, plan.Generation, plan.Pod, plan.Core, plan.AdapterBoot}
	for _, phase := range []struct{ path, first string }{
		{CallbackStationEnrollmentPath, "stored"},
		{CallbackStationEnrollmentPromotePath, "promoted"},
	} {
		if ctx.Err() != nil || !time.Now().Before(plan.Deadline) {
			return "", errCallbackEnrollmentUnacknowledged
		}
		var reply struct {
			Outcome string `json:"outcome"`
		}
		if _, err := postCallbackPrivateJSON(ctx, client, CallbackStationEnrollmentName,
			phase.path, request, &reply, 512); err != nil || (reply.Outcome != phase.first && reply.Outcome != "replayed") {
			return "", errCallbackEnrollmentUnacknowledged
		}
		if phase.path == CallbackStationEnrollmentPromotePath {
			return reply.Outcome, nil
		}
	}
	return "", errCallbackEnrollmentUnacknowledged
}
