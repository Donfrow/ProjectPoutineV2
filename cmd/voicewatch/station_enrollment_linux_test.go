package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

func TestStationEnrollmentProtectedPlan(t *testing.T) {
	if os.Geteuid() != 0 && (os.Geteuid() != stationWitnessInputOwner || os.Getegid() != stationWitnessInputGroup) {
		t.Skip("requires the provisioning identity or disposable root test runner")
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	plan := voicewire.CallbackStationEnrollmentPlan{
		Tenant: "10000000-0000-4000-8000-000000000001", Attempt: "10000000-0000-4000-8000-000000000002",
		Request: "10000000-0000-4000-8000-000000000003", ReserveRequest: "10000000-0000-4000-8000-000000000004",
		Generation: "10000000-0000-4000-8000-000000000005", Pod: "10000000-0000-4000-8000-000000000006",
		Core: "10000000-0000-4000-8000-000000000007", AdapterBoot: "10000000-0000-4000-8000-000000000008",
		Endpoint: "10.43.0.9:9443", ServerSHA256: strings.Repeat("a", 64), ClientSHA256: strings.Repeat("b", 64),
		Deadline: now.Add(20 * time.Second),
	}
	body, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		body      []byte
		remaining time.Duration
		mode      os.FileMode
		link      string
		pin       string
		allow     bool
	}{
		{name: "canonical", body: body, mode: 0440, allow: true},
		{name: "operator pin", body: body, mode: 0440, pin: fmt.Sprintf("%x", sha256.Sum256(body)), allow: true},
		{name: "changed operator pin", body: body, mode: 0440, pin: strings.Repeat("1", 64)},
		{name: "trailing newline", body: append([]byte(string(body)), '\n'), mode: 0440},
		{name: "extra field", body: append([]byte("{\"extra\":true,"), body[1:]...), mode: 0440},
		{name: "expired", body: body, mode: 0440, remaining: 20 * time.Second},
		{name: "writable", body: body, mode: 0640},
		{name: "symlink", body: body, mode: 0440, link: "symbolic"},
		{name: "hard link", body: body, mode: 0440, link: "hard"},
		{name: "oversized", body: bytes.Repeat([]byte("x"), 1025), mode: 0440},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := t.TempDir()
			name := filepath.Join(path, stationEnrollmentPlanName)
			file := name
			if tc.link != "" {
				file = filepath.Join(path, "original.json")
			}
			if err := os.WriteFile(file, tc.body, tc.mode); err != nil {
				t.Fatal(err)
			}
			if os.Geteuid() == 0 {
				if err := os.Chown(file, stationWitnessInputOwner, stationWitnessInputGroup); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.link {
			case "symbolic":
				if err := os.Symlink(file, name); err != nil {
					t.Fatal(err)
				}
			case "hard":
				if err := os.Link(file, name); err != nil {
					t.Fatal(err)
				}
			}
			dir, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(dir)
			got, err := readStationEnrollmentPlan(dir, now.Add(tc.remaining), tc.pin)
			if tc.allow {
				if err != nil || got != plan {
					t.Fatalf("protected plan did not preserve its original scope: %v", err)
				}
			} else if !errors.Is(err, errStationEnrollment) || got != (voicewire.CallbackStationEnrollmentPlan{}) {
				t.Fatal("unsafe plan yielded a scope or disclosed a detailed error")
			}
		})
	}
}

func TestStationEnrollmentCanceledBeforeInput(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if err := runStationEnrollment(ctx, &out); !errors.Is(err, errStationEnrollment) || out.Len() != 0 {
		t.Fatal("canceled launcher did not fail closed")
	}
}
