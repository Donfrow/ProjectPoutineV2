//go:build linux && amd64 && callbackstationqa

package main

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestStationTerminalCustodyParkHoldBeforeACK(t *testing.T) {
	if os.Getenv("V2_CALLBACK_CUSTODY_PARK_HOLD_BEFORE_ACK") != "1" {
		t.Skip("isolated physical custody SIGKILL fixture is disabled")
	}
	err := captureStationTerminalCustodyPark(t.Context(), os.Stdout, false, func() error {
		timer := time.NewTimer(25 * time.Second)
		defer timer.Stop()
		select {
		case <-t.Context().Done():
		case <-timer.C:
		}
		return errors.New("physical custody fixture expired before verified SIGKILL")
	})
	t.Fatalf("physical custody writer exited without verified SIGKILL: %v", err)
}
