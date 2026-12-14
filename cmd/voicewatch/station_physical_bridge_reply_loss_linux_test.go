//go:build callbackstationqa

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

func TestStationPhysicalBridgeNativeReplyLoss(t *testing.T) {
	if os.Getenv("V2_CALLBACK_PHYSICAL_BRIDGE_NATIVE_REPLY_LOSS_QA") != "1" {
		t.Skip("requires the disposable physical bridge broker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	executor := func(ctx context.Context, scope stationrelay.PhysicalBridgeScope, proof stationrelay.PhysicalBridgeProof,
		grant voicewire.CallbackPhysicalBridgeGrantResponse, creds stationrelay.PhysicalBridgeCredentials, spend func() error) error {
		err := stationrelay.ExecutePhysicalBridgeWithNativeReplyLossQA(ctx, scope, proof, grant, creds, spend)
		if errors.Is(err, stationrelay.ErrPhysicalBridgeNativeReplyLostQA) {
			fmt.Printf("STATION_PHYSICAL_BRIDGE_NATIVE_REPLY_LOST %s %s\n", scope.Proof.Attempt, grant.GrantID)
		}
		return err
	}
	if err := runStationPhysicalBridgeGrant(ctx, os.Stdout, executor); !errors.Is(err, stationrelay.ErrPhysicalBridgeNativeReplyLostQA) {
		t.Fatalf("native bridge reply loss was not observed after the complete scoped write: %v", err)
	}
}
