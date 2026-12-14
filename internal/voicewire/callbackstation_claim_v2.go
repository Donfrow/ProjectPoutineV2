package voicewire

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const (
	CallbackStationBrowserReadyLimit = 5 * time.Second
	CallbackStationClaimV2Path       = "/internal/voice/v2/callback-station/claim"
	CallbackStationExecutorDNS       = "callback-station-executor.projectpoutine-v2.internal"
	maxStationClaimV2AckBytes        = 1024
)

type CallbackStationClaimV2Request struct {
	Tenant  string `json:"tenant"`
	Attempt string `json:"attempt"`
	Runtime string `json:"runtime"`
	Request string `json:"request"`
}

func (req CallbackStationClaimV2Request) Valid() bool {
	return IsUUID(req.Tenant) && IsUUID(req.Attempt) && IsUUID(req.Runtime) && IsUUID(req.Request)
}

type CallbackStationClaimV2Response struct {
	Outcome           string     `json:"outcome"`
	Tenant            string     `json:"tenant,omitempty"`
	Attempt           string     `json:"attempt,omitempty"`
	Runtime           string     `json:"runtime,omitempty"`
	Request           string     `json:"request,omitempty"`
	Binding           string     `json:"binding,omitempty"`
	Queue             string     `json:"queue,omitempty"`
	SwitchCore        string     `json:"switchCore,omitempty"`
	AdapterBoot       string     `json:"adapterBoot,omitempty"`
	ObservationID     string     `json:"observationId,omitempty"`
	TokenDigest       string     `json:"tokenDigest,omitempty"`
	IssuedAt          *time.Time `json:"issuedAt,omitempty"`
	Deadline          *time.Time `json:"deadline,omitempty"`
	BrowserReadyUntil *time.Time `json:"browserReadyUntil,omitempty"`
}

var errStationClaimV2Unacknowledged = errors.New("station claim did not receive an exact durable acknowledgment")

// ClaimCallbackStationV2 posts one claim through the fixed private client.
// Only a stored response carries authority. A replay contains its outcome alone.
func ClaimCallbackStationV2(ctx context.Context, client *http.Client, input CallbackStationClaimV2Request) (CallbackStationClaimV2Response, error) {
	if client == nil || !input.Valid() {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	transport, ok := client.Transport.(*callbackStationPrivateTransport)
	if !ok || transport == nil || transport.leaf == nil {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	leaf, now := transport.leaf, time.Now()
	if len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != CallbackStationExecutorDNS || len(leaf.IPAddresses) != 0 ||
		len(leaf.EmailAddresses) != 0 || len(leaf.URIs) != 0 || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	body, err := json.Marshal(input)
	if err != nil {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+ServerName+CallbackStationClaimV2Path, bytes.NewReader(body))
	if err != nil {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	res, err := newCallbackStationHTTPClient(transport).Do(req)
	if err != nil {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !verifiedStationClaimTLS(res.TLS) || len(res.Header.Values("Content-Type")) != 1 ||
		res.Header.Get("Content-Type") != "application/json" || res.Header.Get("Content-Encoding") != "" {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, maxStationClaimV2AckBytes+1))
	if err != nil || ctx.Err() != nil {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	return decodeCallbackStationClaimV2(data, input, time.Now())
}

func verifiedStationClaimTLS(state *tls.ConnectionState) bool {
	if state == nil || state.Version != tls.VersionTLS13 || state.ServerName != ServerName ||
		len(state.PeerCertificates) == 0 || state.PeerCertificates[0] == nil {
		return false
	}
	leaf := state.PeerCertificates[0]
	for _, chain := range state.VerifiedChains {
		if len(chain) > 0 && chain[0] != nil && bytes.Equal(chain[0].Raw, leaf.Raw) {
			return true
		}
	}
	return false
}

func decodeCallbackStationClaimV2(data []byte, input CallbackStationClaimV2Request, now time.Time) (CallbackStationClaimV2Response, error) {
	var result CallbackStationClaimV2Response
	if len(data) > maxStationClaimV2AckBytes || !wirejson.Decode(data, &result) {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	canonical, err := json.Marshal(result)
	if err != nil || !bytes.Equal(data, append(canonical, '\n')) {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	if result == (CallbackStationClaimV2Response{Outcome: "replayed"}) {
		return result, nil
	}
	if result.Outcome != "stored" || result.Tenant != input.Tenant || result.Attempt != input.Attempt ||
		result.Runtime != input.Runtime || result.Request != input.Request || !IsUUID(result.Binding) || !IsUUID(result.Queue) ||
		!IsUUID(result.SwitchCore) || !IsUUID(result.AdapterBoot) || !IsUUID(result.ObservationID) ||
		result.IssuedAt == nil || result.Deadline == nil || !validPrivateCallbackStationClock(*result.IssuedAt) ||
		!validPrivateCallbackStationClock(*result.Deadline) || result.IssuedAt.After(now) || !result.Deadline.After(now) ||
		!result.IssuedAt.Before(*result.Deadline) {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	if limit := result.BrowserReadyUntil; limit != nil &&
		(!validPrivateCallbackStationClock(*limit) || !limit.After(now) || !limit.After(*result.IssuedAt) ||
			limit.After(*result.Deadline) || limit.Sub(*result.IssuedAt) > CallbackStationBrowserReadyLimit) {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	var zero [sha256.Size]byte
	digest, err := hex.DecodeString(result.TokenDigest)
	if err != nil || len(digest) != sha256.Size || bytes.Equal(digest, zero[:]) || hex.EncodeToString(digest) != result.TokenDigest {
		return CallbackStationClaimV2Response{}, errStationClaimV2Unacknowledged
	}
	return result, nil
}
