package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
)

func TestStationManualRetirementRequiresExactExpiredOriginal(t *testing.T) {
	now := time.Date(2026, 12, 16, 1, 0, 0, 0, time.UTC)
	input := stationManualRetirementInput{
		Scope: stationrelay.Scope{
			Tenant: "333a0000-0000-0000-0000-000000000001", Attempt: "333a0000-0000-0000-0000-000000000002",
			Runtime: "333a0000-0000-0000-0000-000000000003", Core: "333a0000-0000-0000-0000-000000000004",
			Generation: "333a0000-0000-0000-0000-000000000005", Digest: strings.Repeat("ab", 32), StatusMAC: strings.Repeat("cd", 32),
			IssuedAt: now.Add(-30 * time.Second), Deadline: now.Add(-time.Second),
		},
		StationLeg: "333a0000-0000-0000-0000-000000000006", RecipientLeg: "333a0000-0000-0000-0000-000000000007",
		StationCommitAt: now.Add(-20 * time.Second).Add(123456 * time.Microsecond),
	}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	scope, err := json.Marshal(input.Scope)
	if err != nil {
		t.Fatal(err)
	}
	got, err := parseStationManualRetirement(body, scope, now)
	if err != nil || got != input {
		t.Fatalf("exact native commitment rejected: %v", err)
	}

	for name, changed := range map[string][]byte{
		"different original relay":   bytes.Replace(body, []byte(input.Scope.Runtime), []byte(input.Scope.Core), 1),
		"same Station and recipient": bytes.Replace(body, []byte(input.RecipientLeg), []byte(input.StationLeg), 1),
		"raw time outside cutoff":    bytes.Replace(body, []byte(input.StationCommitAt.Format(time.RFC3339Nano)), []byte(input.Scope.Deadline.Format(time.RFC3339Nano)), 1),
		"duplicate field":            bytes.Replace(body, []byte(`"stationLeg":`), []byte(`"stationLeg":null,"stationLeg":`), 1),
		"noncanonical whitespace":    append(append([]byte{}, body...), '\n'),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseStationManualRetirement(changed, scope, now); err == nil {
				t.Fatal("changed input was accepted")
			}
		})
	}
	if _, err := parseStationManualRetirement(body, scope, input.Scope.Deadline.Add(-time.Microsecond)); err == nil {
		t.Fatal("unexpired native attempt was accepted")
	}
}

func TestStationManualRetirementReservationIsOneUse(t *testing.T) {
	dir, err := unix.Open(t.TempDir(), unix.O_DIRECTORY|unix.O_RDONLY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	attempt := "333a0000-0000-0000-0000-000000000002"
	if err := reserveStationManualRetirement(dir, attempt); err != nil {
		t.Fatal(err)
	}
	if err := reserveStationManualRetirement(dir, attempt); err == nil {
		t.Fatal("an ambiguous attempt could execute twice")
	}
	if err := reserveStationManualRetirement(dir, "333a0000-0000-0000-0000-000000000003"); err != nil {
		t.Fatal(err)
	}
}

func TestStationManualRetirementDefaultsOff(t *testing.T) {
	t.Setenv(stationManualRetirementEnv, "")
	if err := retireStationManualGeneration(context.Background(), io.Discard); err == nil || !strings.Contains(err.Error(), "explicit enablement") {
		t.Fatalf("default-off retirement did not stop at startup: %v", err)
	}
}

func TestStationManualRetirementExactRecoveryReceipts(t *testing.T) {
	if os.Geteuid() != stationExecutorUID || os.Getegid() != stationExecutorGID {
		t.Skip("requires private native executor identity")
	}
	path := t.TempDir()
	if err := os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	dir, err := openStationExecutorDirectory(path, 0700)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	input := stationManualRetirementInput{Scope: stationrelay.Scope{
		Tenant: "1248ef6c-2b59-4a36-b496-772549d4ac45", Attempt: "17ab01da-f83e-43c3-a7ef-12771359dc48",
		Runtime: "58de509d-1f5d-4838-ba43-fe9712ebaef8", Core: "90928bd8-9914-4ea4-8c56-296edc71b3f9",
	}}
	body, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	var mutations, reads int
	execute := func() error {
		mutations++
		if _, err := readStationExecutorFile(dir, "manual-retirement-"+input.Scope.Attempt+".started", 0400, 100); err != nil {
			t.Fatal("native command began without a sealed starting receipt")
		}
		if mutations == 1 {
			return io.ErrUnexpectedEOF
		}
		return nil
	}
	check := func() error { reads++; return nil }
	run := func(input stationManualRetirementInput, body []byte) error {
		return finishStationManualRetirement(dir, stationManualRetirementRecovery02, input, body, execute, check)
	}
	if err := run(input, body); !errors.Is(err, io.ErrUnexpectedEOF) || mutations != 1 || reads != 0 {
		t.Fatalf("wrong first unacknowledged attempt: %v", err)
	}
	altered := append(bytes.Clone(body), ' ')
	if err := run(input, altered); err == nil || mutations != 1 {
		t.Fatal("potentially different command was retried")
	}
	foreign := input
	foreign.Scope.Core = input.Scope.Attempt
	if err := run(foreign, body); err == nil || mutations != 1 {
		t.Fatal("foreign core was not fenced")
	}
	if err := run(input, body); err != nil || mutations != 2 || reads != 0 {
		t.Fatalf("exact retry did not acknowledge once: %v", err)
	}
	if _, err := readStationExecutorFile(dir, "manual-retirement-"+input.Scope.Attempt+".confirmed", 0400, 100); err != nil {
		t.Fatal("durable confirmation was not sealed")
	}
	if err := run(input, body); err != nil || mutations != 2 || reads != 1 {
		t.Fatalf("sealed replay did not perform only readback: %v", err)
	}
	if err := unix.Flock(dir, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	other, err := openStationExecutorDirectory(path, 0700)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(other)
	if err := finishStationManualRetirement(other, stationManualRetirementRecovery02, input, body, execute, check); err == nil || mutations != 2 || reads != 1 {
		t.Fatal("a second process bypassed the active recovery lock")
	}
	if err := unix.Flock(dir, unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if err := unix.Unlinkat(dir, "manual-retirement-"+input.Scope.Attempt+".started", 0); err != nil {
		t.Fatal(err)
	}
	if err := run(input, body); err == nil || mutations != 2 || reads != 1 {
		t.Fatal("an unpaired confirmation was accepted")
	}
	if err := reserveStationManualRetirement(dir, input.Scope.Attempt); err != nil {
		t.Fatal(err)
	}
	if err := run(input, body); err == nil || mutations != 2 || reads != 1 {
		t.Fatal("an empty legacy marker was upgraded without exact original bytes")
	}
}
