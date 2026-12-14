//go:build callbackstationqa

package main

import (
	"context"
	"fmt"
	"os"
	"testing"

	"projectpoutinev2/internal/stationrelay"
)

func TestStationPhysicalConnectedNativeReplyLoss(t *testing.T) {
	if os.Getenv("V2_CALLBACK_PHYSICAL_CONNECTED_NATIVE_REPLY_LOSS_QA") != "1" {
		t.Skip("requires the disposable physical connected broker")
	}
	witnessed := false
	execute := func(ctx context.Context, command stationrelay.PhysicalConnectedCommand, eslPassword string,
		key [32]byte, spend func() error) error {
		var err error
		witnessed, err = stationrelay.ExecutePhysicalConnectedWithNativeReplyLossQA(ctx, command, eslPassword, key, spend)
		if witnessed && err != nil {
			fmt.Printf("STATION_PHYSICAL_CONNECTED_NATIVE_REPLY_LOST %s %s\n", command.Attempt, command.LeaseID)
		}
		return err
	}
	err := runStationPhysicalConnected(t.Context(), os.Stdout, execute)
	if !witnessed || err == nil || err.Error() != "connected media native promotion is unconfirmed" {
		t.Fatalf("expected the original broker to fail after a witnessed native acknowledgment was withheld: %v", err)
	}
}
