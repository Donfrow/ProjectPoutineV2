//go:build callbackstationqa

package routing_test

import (
	"net"
	"os"
	"testing"

	"projectpoutinev2/internal/redismatch"
	"projectpoutinev2/internal/routing"
)

func TestCallbackPlatformRetryPilotIntegration(t *testing.T) {
	if os.Getenv("V2_CALLBACK_PLATFORM_RETRY_QA") != "1" {
		t.Skip("requires the disposable platform callback retry pilot")
	}
	address, password := os.Getenv("V2_CALLBACK_DEFERRAL_REDIS_ADDR"), os.Getenv("V2_CALLBACK_DEFERRAL_REDIS_PASSWORD")
	host, port, err := net.SplitHostPort(address)
	if err != nil || host != "127.0.0.1" || port == "" || password == "" {
		t.Fatal("expected the disposable Redis matcher on IPv4 loopback")
	}
	matcher := redismatch.New(address, password)
	t.Cleanup(func() { _ = matcher.Close() })
	routing.QualifyCallbackPlatformRetry(t, matcher)
}
