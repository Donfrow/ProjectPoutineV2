package customapi

import (
	"context"
	"sync/atomic"
	"testing"

	"projectpoutinev2/internal/routing"
)

func TestConflictedRouteDenied(t *testing.T) {
	var now atomic.Int64
	var enabled atomic.Bool
	now.Store(epoch)
	enabled.Store(true)
	f, url := serve(t, t.TempDir(), &now, &enabled)
	e := message(1)
	deliver(t, url, lab, batch(e), 200)
	e.Text = "changed"
	deliver(t, url, lab, batch(e), 409)
	if id, err := f.DispatchOne(context.Background(), &routing.Store{}, "unused"); err != nil || id != "" {
		t.Fatal("conflict was routed")
	}
	enabled.Store(false)
	if _, err := f.DispatchOne(context.Background(), &routing.Store{}, "unused"); err == nil {
		t.Fatal("inactive route")
	}
}
