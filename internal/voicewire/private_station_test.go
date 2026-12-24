package voicewire

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"testing"
)

func TestPrivatePlanClientHasOneRolePath(t *testing.T) {
	roots, issue := physicalEndTestCertificates(t)
	t.Setenv(callbackWorkerIngressEnv, "10.40.0.19:9443")
	pin := sha256.Sum256(issue(ServerName, x509.ExtKeyUsageServerAuth).Certificate[0])
	t.Setenv(callbackWorkerServerPinEnv, hex.EncodeToString(pin[:]))
	for role, path := range map[string]string{CallbackStationExecutorDNS: PrivateStationPlanPath, CallbackBrowserLinkAdapterName: PrivateBrowserPlanPath} {
		id := issue(role, x509.ExtKeyUsageClientAuth)
		c, e := PrivatePlanClient(id, roots, role)
		if e != nil {
			t.Fatal(e)
		}
		routes := c.Transport.(*callbackStationPrivateTransport).paths
		if len(routes) != 1 || routes[0] != path {
			t.Fatal("worker paths too broad")
		}
		c.CloseIdleConnections()
		if _, e := PrivatePlanClient(id, roots, CallbackStationWitnessDNS); e == nil {
			t.Fatal("wrong plan identity")
		}
	}
	t.Setenv(callbackWorkerIngressEnv, "")
	t.Setenv(callbackWorkerServerPinEnv, "")
	if _, e := PrivatePlanClient(issue(CallbackStationExecutorDNS, x509.ExtKeyUsageClientAuth), roots, CallbackStationExecutorDNS); e == nil {
		t.Fatal("missing direct pin")
	}
}

func TestPrivatePollBackoff(t *testing.T) {
	if PlanPollDelay(0).Milliseconds() != 200 || PlanPollDelay(1).Milliseconds() != 400 || PlanPollDelay(100).Milliseconds() != 6400 {
		t.Fatal("unbounded idle polling")
	}
	for _, status := range []int{200, 204, 401, 403, 404, 409} {
		if PlanUnavailable(status) {
			t.Fatal(status)
		}
	}
	for _, status := range []int{502, 503, 504} {
		if !PlanUnavailable(status) {
			t.Fatal(status)
		}
	}
}
