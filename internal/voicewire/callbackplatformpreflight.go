package voicewire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const (
	CallbackPlatformPreflightPath  = "/internal/voice/v2/callback-station/platform-preflight"
	CallbackPlatformPreflightStage = "trunk_lookup_failed"
	maxPlatformPreflightAckBytes   = 1024
)

type CallbackPlatformPreflightReport struct {
	Tenant     string    `json:"tenant"`
	Attempt    string    `json:"attempt"`
	Runtime    string    `json:"runtime"`
	Request    string    `json:"request"`
	SwitchCore string    `json:"switchCore"`
	ObservedAt time.Time `json:"observedAt"`
	Stage      string    `json:"stage"`
}

func (input CallbackPlatformPreflightReport) Valid() bool {
	return IsUUID(input.Tenant) && IsUUID(input.Attempt) && IsUUID(input.Runtime) && IsUUID(input.Request) &&
		IsUUID(input.SwitchCore) && validPrivateCallbackStationClock(input.ObservedAt) && input.Stage == CallbackPlatformPreflightStage
}

var errPlatformPreflightUnacknowledged = errors.New("callback platform preflight did not receive an exact durable acknowledgment")

// ReportCallbackPlatformPreflight sends only a confirmed pre-claim fault through
// the existing exact executor identity. It never requests or returns native authority.
func ReportCallbackPlatformPreflight(ctx context.Context, client *http.Client, input CallbackPlatformPreflightReport) (CallbackPlatformFaultOutcome, error) {
	if client == nil || !input.Valid() {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	transport, ok := client.Transport.(*callbackStationPrivateTransport)
	if !ok || transport == nil || transport.leaf == nil {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	leaf, now := transport.leaf, time.Now()
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != CallbackStationExecutorDNS || len(leaf.IPAddresses) != 0 ||
		len(leaf.EmailAddresses) != 0 || len(leaf.URIs) != 0 || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) ||
		(len(transport.paths) != 0 && !slices.Contains(transport.paths, CallbackStationClaimV2Path)) {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	body, err := json.Marshal(input)
	if err != nil {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+ServerName+CallbackPlatformPreflightPath, bytes.NewReader(body))
	if err != nil {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	// Preserve the claim client's allowlist. This invocation alone is narrowed
	// to the preflight path and retains the same authenticated TLS transport.
	reportTransport := *transport
	reportTransport.paths = []string{CallbackPlatformPreflightPath}
	res, err := newCallbackStationHTTPClient(&reportTransport).Do(req)
	if err != nil {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !verifiedStationClaimTLS(res.TLS) || len(res.Header.Values("Content-Type")) != 1 ||
		res.Header.Get("Content-Type") != "application/json" || res.Header.Get("Content-Encoding") != "" {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxPlatformPreflightAckBytes+1))
	if err != nil || ctx.Err() != nil {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	return decodeCallbackPlatformPreflightAcknowledgment(data, input.ObservedAt)
}

func decodeCallbackPlatformPreflightAcknowledgment(data []byte, observedAt time.Time) (CallbackPlatformFaultOutcome, error) {
	var outcome CallbackPlatformFaultOutcome
	if len(data) > maxPlatformPreflightAckBytes || !wirejson.Decode(data, &outcome) || !outcome.Valid() || outcome.OccurredAt.Before(observedAt) {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	canonical, err := json.Marshal(outcome)
	if err != nil || !bytes.Equal(data, append(canonical, '\n')) {
		return CallbackPlatformFaultOutcome{}, errPlatformPreflightUnacknowledged
	}
	return outcome, nil
}
