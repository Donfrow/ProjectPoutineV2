package routing

import (
	"context"
	"testing"
)

func TestConnectorReserved(t *testing.T) {
	s := &Store{}
	const queue = "10000000-0000-4000-8000-000000000001"
	for _, v := range []string{"WhatsApp:spoof", "customapi:spoof", "MAILBOX:spoof"} {
		if _, err := s.Enqueue(context.Background(), queue, queue, v, "injected"); err != ErrConflict {
			t.Fatalf("unreserved %s", v)
		}
	}
	if s.ConnectorQueue(context.Background(), "foreign", queue) {
		t.Fatal("invalid tenant")
	}
}
