package voicewire

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"time"
)

const PrivateStationPlanPath = "/internal/voice/v1/callback-station/private-plan"
const PrivateBrowserPlanPath = "/internal/voice/v1/callback-browser/private-plan"

// Idle plan discovery has no authority to repeat a claim or a media action.
// Never retry a decoded plan, malformed response or authorization denial.
var ErrPlanUnavailable = errors.New("station plan service temporarily unavailable")

func PlanUnavailable(status int) bool {
	return status == http.StatusServiceUnavailable || status == http.StatusBadGateway || status == http.StatusGatewayTimeout
}

func PlanPollDelay(failures int) time.Duration {
	return 200 * time.Millisecond << min(max(failures, 0), 5)
}

type PrivatePlanRequest struct {
	Tenant  string `json:"tenant"`
	Runtime string `json:"runtime"`
}
type PrivateBrowserPlan struct {
	Browser  CallbackBrowserLinkScope `json:"browser"`
	Digest   string                   `json:"digest"`
	Deadline time.Time                `json:"deadline"`
}
type PrivateStationPlan struct {
	Browser     CallbackBrowserLinkScope      `json:"browser"`
	Station     CallbackStationClaimV2Request `json:"station"`
	Core        string                        `json:"core"`
	Observation string                        `json:"observation"`
	Binding     string                        `json:"binding"`
	Queue       string                        `json:"queue"`
	Capability  string                        `json:"capability"`
	Deadline    time.Time                     `json:"deadline"`
}

// This dedicated client cannot submit a claim or use any media transport.
func PrivatePlanClient(id tls.Certificate, roots *x509.CertPool, purpose string) (*http.Client, error) {
	path := PrivateStationPlanPath
	if purpose == CallbackBrowserLinkAdapterName {
		path = PrivateBrowserPlanPath
	} else if purpose != CallbackStationExecutorDNS {
		return nil, errors.New("invalid plan client")
	}
	client, err := newCallbackWorkerClient(id, roots, purpose, os.Getenv(callbackWorkerIngressEnv), os.Getenv(callbackWorkerServerPinEnv))
	if err != nil {
		return nil, err
	}
	transport, ok := client.Transport.(*callbackStationPrivateTransport)
	if !ok {
		return nil, errors.New("invalid plan transport")
	}
	transport.paths = []string{path}
	return client, nil
}
