package servicehealth

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Serve is for monitor-only hosts without an existing shutdown loop.
// Send a stop on normal pod termination so a rollout doesn't leave stale
// replicas behind. Preserve the original listener when monitoring is off.
func Serve(name string, ready func(context.Context) bool, server *http.Server, listen func() error) error {
	if os.Getenv("V2_SERVICE_HEALTH_DB") == "" && os.Getenv("V2_POD_UID") == "" &&
		os.Getenv("V2_POD_NAME") == "" && os.Getenv("V2_HEALTH_SUPERVISED") == "" {
		return listen()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	wait, err := Start(ctx, name, nil, ready, nil, nil)
	if err != nil {
		return err
	}
	defer func() { stop(); wait() }()
	done := make(chan error, 1)
	go func() { done <- listen() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		drain, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := server.Shutdown(drain); err != nil {
			_ = server.Close()
			return err
		}
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
