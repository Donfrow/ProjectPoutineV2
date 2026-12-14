package voicewire

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/netip"
	"time"
)

const (
	CallbackPhysicalWrapName = "callback-physical-terminal-wrap.projectpoutine-v2.internal"
	CallbackPhysicalWrapPath = "/internal/voice/v1/callback-recipient/physical-wrap-up"
)

// CallbackPhysicalWrapPlan selects one already committed paired terminal receipt.
// Platform verifies the exact pair independently before projecting Wrap-up.
type CallbackPhysicalWrapPlan struct {
	Tenant       string    `json:"tenant"`
	Attempt      string    `json:"attempt"`
	Runtime      string    `json:"runtime"`
	GrantID      string    `json:"grantId"`
	Digest       string    `json:"digest"`
	Endpoint     string    `json:"endpoint"`
	ServerSHA256 string    `json:"serverSha256"`
	ClientSHA256 string    `json:"clientSha256"`
	Deadline     time.Time `json:"deadline"`
}

func (plan CallbackPhysicalWrapPlan) Valid(now time.Time) bool {
	endpoint, err := netip.ParseAddrPort(plan.Endpoint)
	return err == nil && endpoint.Addr().Is4() && endpoint.Addr().IsPrivate() && endpoint.Port() == 9443 &&
		endpoint.String() == plan.Endpoint && IsUUID(plan.Tenant) && IsUUID(plan.Attempt) &&
		IsUUID(plan.Runtime) && IsUUID(plan.GrantID) && validCallbackPrivatePin(plan.Digest) &&
		validCallbackPrivatePin(plan.ServerSHA256) && validCallbackPrivatePin(plan.ClientSHA256) &&
		plan.ServerSHA256 != plan.ClientSHA256 && validPrivateCallbackStationClock(plan.Deadline) &&
		plan.Deadline.After(now) && !plan.Deadline.After(now.Add(30*time.Second))
}

func NewCallbackPhysicalWrapClient(identity tls.Certificate, roots *x509.CertPool, plan CallbackPhysicalWrapPlan) (*http.Client, error) {
	return newCallbackPhysicalWrapClient(identity, roots, plan, plan.Endpoint)
}

func newCallbackPhysicalWrapClient(identity tls.Certificate, roots *x509.CertPool,
	plan CallbackPhysicalWrapPlan, address string) (*http.Client, error) {
	if !plan.Valid(time.Now()) {
		return nil, errors.New("invalid physical callback Wrap plan")
	}
	transport, err := newPinnedCallbackPrivateTransport(identity, roots, address, CallbackPhysicalWrapName,
		plan.ClientSHA256, plan.ServerSHA256, []string{CallbackPhysicalWrapPath})
	if err != nil {
		return nil, err
	}
	transport.wrap = &plan
	return newCallbackStationHTTPClient(transport), nil
}

var errCallbackWrapUnacknowledged = errors.New("physical callback Wrap did not receive the exact acknowledgment")

func ProjectCallbackPhysicalWrap(ctx context.Context, client *http.Client, plan CallbackPhysicalWrapPlan) (string, error) {
	if client == nil || !plan.Valid(time.Now()) {
		return "", errCallbackWrapUnacknowledged
	}
	transport, ok := client.Transport.(*callbackStationPrivateTransport)
	if !ok || transport == nil || transport.wrap == nil || *transport.wrap != plan {
		return "", errCallbackWrapUnacknowledged
	}
	ctx, cancel := context.WithDeadline(ctx, plan.Deadline)
	defer cancel()
	input := struct {
		Tenant  string `json:"tenant"`
		Attempt string `json:"attempt"`
		Runtime string `json:"runtime"`
		GrantID string `json:"grantId"`
		Digest  string `json:"digest"`
	}{plan.Tenant, plan.Attempt, plan.Runtime, plan.GrantID, plan.Digest}
	var reply struct {
		Outcome string `json:"outcome"`
	}
	if _, err := postCallbackPrivateJSON(ctx, client, CallbackPhysicalWrapName, CallbackPhysicalWrapPath, input, &reply, 512); err != nil ||
		(reply.Outcome != "stored" && reply.Outcome != "replayed") {
		return "", errCallbackWrapUnacknowledged
	}
	return reply.Outcome, nil
}
