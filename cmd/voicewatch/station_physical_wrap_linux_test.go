package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

func TestStationPhysicalWrapProtectedPlan(t *testing.T) {
	if os.Geteuid() != 0 && (os.Geteuid() != stationWitnessInputOwner || os.Getegid() != stationWitnessInputGroup) {
		t.Skip("requires the provisioning identity or disposable root test runner")
	}
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	plan := voicewire.CallbackPhysicalWrapPlan{
		Tenant: "10000000-0000-4000-8000-000000000001", Attempt: "10000000-0000-4000-8000-000000000002",
		Runtime: "10000000-0000-4000-8000-000000000003", GrantID: "10000000-0000-4000-8000-000000000004",
		Digest: strings.Repeat("c", 64), Endpoint: "10.43.0.9:9443", ServerSHA256: strings.Repeat("a", 64),
		ClientSHA256: strings.Repeat("b", 64), Deadline: now.Add(20 * time.Second),
	}
	body, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		body    []byte
		skew    time.Duration
		mode    os.FileMode
		link    string
		allowed bool
	}{
		{name: "canonical exact receipt scope", body: body, mode: 0440, allowed: true},
		{name: "noncanonical", body: append(bytes.Clone(body), '\n'), mode: 0440},
		{name: "extra field", body: append([]byte("{\"extra\":true,"), body[1:]...), mode: 0440},
		{name: "invalid receipt digest", body: bytes.Replace(body, []byte(plan.Digest), []byte("wrong-digest"), 1), mode: 0440},
		{name: "expired", body: body, mode: 0440, skew: 20 * time.Second},
		{name: "writable", body: body, mode: 0640},
		{name: "symlink", body: body, mode: 0440, link: "symbolic"},
		{name: "hard link", body: body, mode: 0440, link: "hard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := t.TempDir()
			name := filepath.Join(path, stationPhysicalWrapPlanName)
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
			got, err := readStationPhysicalWrapPlan(dir, now.Add(tc.skew))
			if tc.allowed {
				if err != nil || got != plan {
					t.Fatalf("protected plan did not preserve its original scope: %v", err)
				}
			} else if !errors.Is(err, errStationPhysicalWrap) || got != (voicewire.CallbackPhysicalWrapPlan{}) {
				t.Fatal("unsafe Wrap-up plan yielded a scope or disclosed a detailed error")
			}
		})
	}
}

func TestStationPhysicalWrapCanceledBeforeInput(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if err := runStationPhysicalWrap(ctx, &out); !errors.Is(err, errStationPhysicalWrap) || out.Len() != 0 {
		t.Fatal("canceled Wrap-up worker did not fail closed")
	}
}
