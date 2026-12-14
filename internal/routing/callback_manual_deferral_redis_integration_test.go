//go:build callbackstationqa

package routing_test

import (
	"net"
	"os"
	"testing"

	"projectpoutinev2/internal/redismatch"
	"projectpoutinev2/internal/routing"
)

func TestCallbackManualDeferralPilotIntegration(t *testing.T) {
	if os.Getenv("V2_CALLBACK_MANUAL_DEFERRAL_PILOT_QA") != "1" {
		t.Skip("requires the disposable manual callback deferral pilot")
	}
	address, password := os.Getenv("V2_CALLBACK_DEFERRAL_REDIS_ADDR"), os.Getenv("V2_CALLBACK_DEFERRAL_REDIS_PASSWORD")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || password == "" {
		t.Fatal("expected the disposable Redis matcher on IPv4 loopback")
	}
	matcher := redismatch.New(address, password)
	t.Cleanup(func() { _ = matcher.Close() })
	routing.QualifyCallbackManualDeferral(t, matcher)
}
