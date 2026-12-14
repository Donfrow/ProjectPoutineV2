//go:build linux && amd64 && callbackstationqa

package main

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestStationTerminalCustodyRecipientProofHold(t *testing.T) {
	mode := os.Getenv("V2_CALLBACK_RECIPIENT_PROOF_HOLD")
	if mode == "" {
		t.Skip("requires the isolated physical recipient proof SIGKILL fixture")
	}
	hold := func() error {
		timer := time.NewTimer(25 * time.Second)
		defer timer.Stop()
		select {
		case <-t.Context().Done():
		case <-timer.C:
		}
		return errors.New("physical recipient proof fixture ended before verified SIGKILL")
	}
	var hooks terminalCustodyProofHooks
	switch mode {
	case "pre-rename":
		hooks.preRename = hold
	case "pre-ack":
		hooks.preACK = hold
	default:
		t.Fatal("invalid physical recipient proof fixture mode")
	}
	err := captureStationTerminalCustodyProofMode(t.Context(), os.Stdout, true, true, true, nil, hooks)
	t.Fatalf("physical recipient proof writer exited without verified SIGKILL: %v", err)
}
