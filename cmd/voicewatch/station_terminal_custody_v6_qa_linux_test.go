//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
)

func TestStationTerminalCustodyV6Hold(t *testing.T) {
	ordinal := os.Getenv("V2_CALLBACK_PHYSICAL_TERMINAL_V6_HOLD")
	if ordinal == "" {
		t.Skip("requires the disposable physical V6 writer fault")
	}
	if (ordinal != "1" && ordinal != "2") || os.Getenv(physicalTerminalCustodyV6Env) != "1" {
		t.Fatal("invalid tagged physical V6 hold ordinal or custody mode")
	}
	want, _ := strconv.Atoi(ordinal)
	plan, _, err := loadTerminalCustodyPlan()
	if err != nil {
		t.Fatal(err)
	}
	hooks := terminalCustodyProofHooks{v6PreACK: func(ctx context.Context, ordinal int, receipt stationrelay.PhysicalTerminalCustodyV6Receipt, digest string) error {
		if ordinal != want {
			return nil
		}
		if ctx.Err() != nil || (receipt.Kind != stationrelay.PhysicalTerminalCustodyV6Station && receipt.Kind != stationrelay.PhysicalTerminalCustodyV6Recipient) ||
			receipt.Terminal.Sequence <= 0 || !validTerminalCustodyDigest(digest) {
			return errors.New("physical V6 writer missed the scoped pre-ack hold")
		}
		fmt.Printf("STATION_PHYSICAL_TERMINAL_V6_PRE_ACK %s %d %s %d %s\n", plan.Attempt, ordinal, receipt.Kind, receipt.Terminal.Sequence, digest)
		timer := time.NewTimer(25 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		return errors.New("physical V6 writer was not stopped during its pre-ack hold")
	}}
	err = captureStationTerminalCustodyProofMode(t.Context(), os.Stdout, true, true, true, nil, hooks)
	t.Fatalf("physical V6 writer exited without verified SIGKILL: %v", err)
}

type physicalTerminalV6Inspection struct {
	Attempt         string                                   `json:"attempt"`
	Core            string                                   `json:"core"`
	AnchorDigest    string                                   `json:"anchorDigest"`
	V5Digest        string                                   `json:"v5Digest"`
	V6Digest        string                                   `json:"v6Digest"`
	V5ProofDigest   string                                   `json:"v5ProofDigest"`
	V5GrantDigest   string                                   `json:"v5GrantDigest"`
	Station         *voicewire.CallbackPhysicalParkProofFact `json:"station,omitempty"`
	StationDigest   string                                   `json:"stationDigest,omitempty"`
	Recipient       *voicewire.CallbackPhysicalParkProofFact `json:"recipient,omitempty"`
	RecipientDigest string                                   `json:"recipientDigest,omitempty"`
	V5Station       *voicewire.CallbackPhysicalParkProofFact `json:"v5Station,omitempty"`
	V5Recipient     *voicewire.CallbackPhysicalParkProofFact `json:"v5Recipient,omitempty"`
}

func TestStationTerminalCustodyV6Inspect(t *testing.T) {
	attempt := os.Getenv("V2_CALLBACK_PHYSICAL_TERMINAL_V6_INSPECT_ATTEMPT")
	if attempt == "" {
		t.Skip("requires the exact original physical V6 fault attempt")
	}
	pin := os.Getenv("V2_CALLBACK_PHYSICAL_TERMINAL_V6_PIN")
	if os.Geteuid() != terminalCustodyUID || !voicewire.IsUUID(attempt) || !validTerminalCustodyDigest(pin) {
		t.Fatal("invalid physical V6 inspection scope")
	}
	dir, err := unix.Open(terminalCustodyDirectory, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		t.Fatal("open original physical V6 inspection directory:", err)
	}
	defer unix.Close(dir)
	var filesystem unix.Statfs_t
	if unix.Fstatfs(dir, &filesystem) != nil || filesystem.Flags&unix.ST_RDONLY == 0 {
		t.Fatal("physical V6 inspection requires a read-only journal mount")
	}
	journal, err := stationrelay.OpenPhysicalTerminalCustodyV6(terminalCustodyDirectory, nil, pin)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	state, err := journal.Snapshot()
	if err != nil || state.Disputed || state.Anchor.Bridge.Attempt != attempt {
		t.Fatalf("unexpected original physical V6 state: %v", err)
	}
	legacy, err := loadTerminalCustodyState(dir)
	if err != nil || legacy.Version != 5 || legacy.RecipientPark == nil || legacy.Anchor == nil ||
		legacy.Scope.Attempt != attempt || legacy.Scope.Core != state.Anchor.Bridge.SwitchCore ||
		legacy.Scope.Runtime != state.Anchor.Bridge.Runtime || legacy.Scope.Generation != state.Anchor.Bridge.AdapterBoot ||
		legacy.Scope.Recipient != state.Anchor.Bridge.Recipient || !legacy.Scope.CaptureUntil.Equal(state.Anchor.CaptureUntil) ||
		legacy.RecipientPark.Digest != state.Anchor.V5.ProofDigest || legacy.GrantDigest != state.Anchor.V5.V4GrantDigest ||
		legacy.Anchor.Digest != state.Anchor.V5.AnchorDigest {
		t.Fatalf("physical V6 fault could not verify the original V5 journal: %v", err)
	}
	result := physicalTerminalV6Inspection{Attempt: attempt, Core: legacy.Scope.Core, AnchorDigest: state.AnchorDigest,
		V5Digest:      physicalTerminalV6InspectionDigest(t, dir, terminalCustodyStateFile, terminalCustodyMaxState),
		V6Digest:      physicalTerminalV6InspectionDigest(t, dir, physicalTerminalPairSourceName, 8192),
		V5ProofDigest: legacy.RecipientPark.Digest, V5GrantDigest: legacy.GrantDigest}
	result.Station, result.StationDigest = physicalTerminalV6InspectionFact(state.Station)
	result.Recipient, result.RecipientDigest = physicalTerminalV6InspectionFact(state.Recipient)
	result.V5Station = physicalTerminalV5InspectionFact(legacy.Station)
	result.V5Recipient = physicalTerminalV5InspectionFact(legacy.Recipient)
	v5Slots, v6Slots := 0, 0
	for _, pair := range [][2]*voicewire.CallbackPhysicalParkProofFact{{result.V5Station, result.Station}, {result.V5Recipient, result.Recipient}} {
		if pair[0] != nil {
			v5Slots++
			if pair[1] == nil || *pair[0] != *pair[1] {
				t.Fatal("physical V6 changed the acknowledged original mirror fact")
			}
		}
		if pair[1] != nil {
			v6Slots++
		}
	}
	if v6Slots != v5Slots+1 {
		t.Fatal("physical V6 inspection did not find exactly one durable slot before its mirror acknowledgement")
	}
	body, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("STATION_PHYSICAL_TERMINAL_V6_INSPECT %s\n", body)
}

func physicalTerminalV6InspectionDigest(t *testing.T, dir int, name string, limit int64) string {
	t.Helper()
	file, err := terminalCustodyFile(dir, name, unix.O_RDONLY, limit)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	body, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || len(body) == 0 || int64(len(body)) > limit {
		t.Fatalf("read bounded custody journal: %v", err)
	}
	return terminalCustodyDigest(body)
}

func physicalTerminalV6InspectionFact(slot *stationrelay.PhysicalTerminalCustodyV6Record) (*voicewire.CallbackPhysicalParkProofFact, string) {
	if slot == nil {
		return nil, ""
	}
	return &slot.Receipt.Terminal, slot.Digest
}

func physicalTerminalV5InspectionFact(slot *terminalCustodyRecord) *voicewire.CallbackPhysicalParkProofFact {
	if slot == nil {
		return nil
	}
	fact := slot.Receipt.Terminal
	return &voicewire.CallbackPhysicalParkProofFact{Leg: fact.Leg, Sequence: fact.Sequence, RawAt: fact.RawAt}
}
