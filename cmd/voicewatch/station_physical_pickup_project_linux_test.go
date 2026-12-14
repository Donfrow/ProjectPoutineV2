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

func TestStationPhysicalPickupProjectProtectedInput(t *testing.T) {
	if os.Geteuid() != 0 && (os.Geteuid() != stationWitnessInputOwner || os.Getegid() != stationWitnessInputGroup) {
		t.Skip("requires the protected input provisioning identity")
	}
	commit := time.Date(2026, 12, 13, 16, 0, 0, 0, time.UTC)
	plan := voicewire.CallbackPhysicalPickupProjectPlan{
		Anchor: voicewire.CallbackPhysicalPickupAnchor{
			Tenant: "20000000-0000-4000-8000-000000000001", Attempt: "20000000-0000-4000-8000-000000000002",
			Runtime: "20000000-0000-4000-8000-000000000003", SwitchCore: "20000000-0000-4000-8000-000000000004",
			AdapterBoot: "20000000-0000-4000-8000-000000000005", Station: "20000000-0000-4000-8000-000000000006",
			Recipient: "20000000-0000-4000-8000-000000000007", GrantID: "20000000-0000-4000-8000-000000000008",
			Nonce: "20000000-0000-4000-8000-000000000009", ProofDigest: strings.Repeat("a", 64),
			BridgeSequence: 4, CommitAt: commit,
		},
		OriginalDeadline: commit.Add(time.Second), Endpoint: "10.43.0.9:9443",
		ClientSHA256: strings.Repeat("b", 64), ServerSHA256: strings.Repeat("c", 64),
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
		{name: "canonical", body: body, mode: 0440, allowed: true},
		{name: "noncanonical", body: append(bytes.Clone(body), '\n'), mode: 0440},
		{name: "unknown authority field", body: append([]byte(`{"override":true,`), body[1:]...), mode: 0440},
		{name: "expired", body: body, mode: 0440, skew: time.Second},
		{name: "writable", body: body, mode: 0640},
		{name: "symlink", body: body, mode: 0440, link: "symlink"},
		{name: "hard link", body: body, mode: 0440, link: "hard"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := t.TempDir()
			name := filepath.Join(path, "plan.json")
			file := name
			if tc.link != "" {
				file = filepath.Join(path, "source.json")
			}
			if err := os.WriteFile(file, tc.body, tc.mode); err != nil {
				t.Fatal(err)
			}
			if os.Geteuid() == 0 {
				if err := os.Chown(file, stationWitnessInputOwner, stationWitnessInputGroup); err != nil {
					t.Fatal(err)
				}
			}
			var err error
			switch tc.link {
			case "symlink":
				err = os.Symlink(file, name)
			case "hard":
				err = os.Link(file, name)
			}
			if err != nil {
				t.Fatal(err)
			}
			dir, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer unix.Close(dir)
			got, err := readStationPhysicalPickupProjectPlan(dir, commit.Add(tc.skew))
			if tc.allowed {
				if err != nil || got != plan {
					t.Fatalf("protected plan changed its scope: %v", err)
				}
			} else if !errors.Is(err, errStationPhysicalPickupProject) || got != (voicewire.CallbackPhysicalPickupProjectPlan{}) {
				t.Fatal("unsafe pickup input returned scope or a detailed error")
			}
		})
	}
}

func TestStationPhysicalPickupProjectCancelBeforeInputs(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	if err := runStationPhysicalPickupProject(ctx, &out); !errors.Is(err, errStationPhysicalPickupProject) || out.Len() != 0 {
		t.Fatal("canceled pickup projector returned an outcome")
	}
}
