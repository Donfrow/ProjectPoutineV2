package stationrelay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
)

func physicalTerminalV6Fixture(t *testing.T) (PhysicalTerminalCustodyV6Anchor, PhysicalTerminalCustodyV6Receipt, PhysicalTerminalCustodyV6Receipt) {
	t.Helper()
	_, report, grant, at := physicalBridgeTestProof(t)
	a := report.Envelope.Proof.AdmissionScope
	native := voicewire.CallbackPhysicalPickupEvidence{
		Tenant: grant.Tenant, Attempt: a.Attempt, Runtime: a.Runtime, SwitchCore: a.SwitchCore, AdapterBoot: a.AdapterBoot,
		Station: a.Station, Recipient: a.Recipient, GrantID: grant.GrantID, Nonce: a.Nonce,
		ProofDigest: report.Envelope.ProofDigest, Kind: "native_bridge", SourceID: "359d8257-800d-4596-ae67-c0b972e90b3c",
		BridgeSequence: 50, CommitAt: at, FirstSequence: 50, LastSequence: 50,
		FirstRawAt: at.Add(-50 * time.Microsecond), LastRawAt: at.Add(-50 * time.Microsecond), ObservedAt: at,
	}
	pickup := PhysicalTerminalCustodyV6Pickup{Anchor: native.Anchor(), InteractionID: "e4ed6d98-fa0c-4aa2-abeb-09d862553a0c",
		Revision: 5, EventID: "f16da00a-a335-40c7-a0ef-a59e40f2f179", ProjectedAt: at}
	anchor, err := NewPhysicalTerminalCustodyV6Anchor(report.Envelope, grant, native, pickup, a.OriginalDeadline.Add(20*time.Second), a.ReceiptPublicKey)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := physicalTerminalV6Digest(anchor)
	if err != nil {
		t.Fatal(err)
	}
	station := PhysicalTerminalCustodyV6Receipt{AnchorDigest: digest, SwitchCore: a.SwitchCore,
		Kind: PhysicalTerminalCustodyV6Station, Terminal: voicewire.CallbackPhysicalParkProofFact{
			Leg: a.Station, Sequence: 80, RawAt: at.Add(-150 * time.Microsecond),
		}, ObservedAt: at}
	recipient := station
	recipient.Kind = PhysicalTerminalCustodyV6Recipient
	recipient.Terminal.Leg, recipient.Terminal.Sequence = a.Recipient, 70
	return anchor, station, recipient
}

func physicalTerminalV6Bytes(t *testing.T, receipt PhysicalTerminalCustodyV6Receipt) []byte {
	t.Helper()
	body, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func physicalTerminalV6TestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPhysicalTerminalCustodyV6BothOrders(t *testing.T) {
	anchor, station, recipient := physicalTerminalV6Fixture(t)
	pin := anchor.V5.Proof.AdmissionScope.ReceiptPublicKey
	for _, ordered := range [][2]PhysicalTerminalCustodyV6Receipt{{station, recipient}, {recipient, station}} {
		t.Run(ordered[0].Kind+" first", func(t *testing.T) {
			path := physicalTerminalV6TestDir(t)
			journal, err := OpenPhysicalTerminalCustodyV6(path, &anchor, pin)
			if err != nil {
				t.Fatal(err)
			}
			defer journal.Close()
			if err := os.WriteFile(filepath.Join(path, "terminal-custody.json"), []byte("original V5 stays untouched"), 0600); err != nil {
				t.Fatal(err)
			}
			if inspector, err := OpenPhysicalTerminalCustodyV6(path, nil, pin); err == nil {
				inspector.Close()
				t.Fatal("inspection bypassed the active exclusive writer")
			}
			for i, receipt := range ordered {
				body := physicalTerminalV6Bytes(t, receipt)
				expected, err := physicalTerminalV6Digest(receipt)
				if err != nil {
					t.Fatal(err)
				}
				for range 2 {
					digest, err := journal.Append(t.Context(), body)
					if err != nil || digest != expected {
						t.Fatalf("exact durable slot acknowledgement: %v", err)
					}
				}
				state, err := journal.Snapshot()
				if err != nil || state.Complete(pin) != (i == 1) {
					t.Fatalf("unexpected completeness after %s: %v", receipt.Kind, err)
				}
			}
			if err := journal.Close(); err != nil {
				t.Fatal(err)
			}
			if writer, err := OpenPhysicalTerminalCustodyV6(path, &anchor, pin); err == nil {
				writer.Close()
				t.Fatal("replacement writer reopened completed capture")
			}
			prior, err := os.ReadFile(filepath.Join(path, physicalTerminalV6StateName))
			if err != nil {
				t.Fatal(err)
			}
			inspector, err := OpenPhysicalTerminalCustodyV6(path, nil, pin)
			if err != nil {
				t.Fatal(err)
			}
			defer inspector.Close()
			state, err := inspector.Snapshot()
			if err != nil || !state.Complete(pin) || state.Station.Receipt != station || state.Recipient.Receipt != recipient {
				t.Fatalf("inspection did not preserve exact original clocks or slots: %v", err)
			}
			if digest, err := inspector.Append(t.Context(), physicalTerminalV6Bytes(t, station)); err == nil || digest != "" {
				t.Fatal("read-only inspector acknowledged a terminal")
			}
			after, err := os.ReadFile(filepath.Join(path, physicalTerminalV6StateName))
			legacy, legacyErr := os.ReadFile(filepath.Join(path, "terminal-custody.json"))
			if err != nil || legacyErr != nil || !bytes.Equal(prior, after) || string(legacy) != "original V5 stays untouched" {
				t.Fatal("V6 inspection modified published bytes or the original journal")
			}
		})
	}
}

func TestPhysicalTerminalCustodyV6RejectsWrongScopeAndDisputesCollision(t *testing.T) {
	anchor, station, recipient := physicalTerminalV6Fixture(t)
	pin := anchor.V5.Proof.AdmissionScope.ReceiptPublicKey
	changed := anchor
	changed.BridgeGrantDigest = station.AnchorDigest
	if writer, err := OpenPhysicalTerminalCustodyV6(physicalTerminalV6TestDir(t), &changed, pin); err == nil {
		writer.Close()
		t.Fatal("modified first-grant lineage reached fresh capture")
	}
	for _, change := range []func(*PhysicalTerminalCustodyV6Receipt, PhysicalTerminalCustodyV6Receipt){
		func(second *PhysicalTerminalCustodyV6Receipt, first PhysicalTerminalCustodyV6Receipt) {
			second.Terminal.Sequence = first.Terminal.Sequence
		},
		func(second *PhysicalTerminalCustodyV6Receipt, first PhysicalTerminalCustodyV6Receipt) {
			*second = first
			second.Terminal.RawAt = second.Terminal.RawAt.Add(time.Microsecond)
		},
	} {
		path := physicalTerminalV6TestDir(t)
		journal, err := OpenPhysicalTerminalCustodyV6(path, &anchor, pin)
		if err != nil {
			t.Fatal(err)
		}
		defer journal.Close()
		invalid := []PhysicalTerminalCustodyV6Receipt{station, station, station, station}
		invalid[0].SwitchCore = station.Terminal.Leg
		invalid[1].Terminal.Sequence = anchor.Bridge.BridgeSequence
		invalid[2].ObservedAt = anchor.CaptureUntil
		invalid[3].Terminal.Leg = recipient.Terminal.Leg
		for _, receipt := range invalid {
			if digest, err := journal.Append(t.Context(), physicalTerminalV6Bytes(t, receipt)); err == nil || digest != "" {
				t.Fatal("mismatched terminal reached its durable slot")
			}
		}
		noncanonical := append(physicalTerminalV6Bytes(t, station), '\n')
		if digest, err := journal.Append(t.Context(), noncanonical); err == nil || digest != "" {
			t.Fatal("journal accepted noncanonical receipt")
		}
		if _, err := journal.Append(t.Context(), physicalTerminalV6Bytes(t, station)); err != nil {
			t.Fatal(err)
		}
		second := recipient
		change(&second, station)
		if digest, err := journal.Append(t.Context(), physicalTerminalV6Bytes(t, second)); !errors.Is(err, errPhysicalTerminalV6Collision) || digest != "" {
			t.Fatalf("sequence or slot collision was not a durable dispute: %v", err)
		}
		if err := journal.Close(); err != nil {
			t.Fatal(err)
		}
		inspector, err := OpenPhysicalTerminalCustodyV6(path, nil, pin)
		if err != nil {
			t.Fatal(err)
		}
		defer inspector.Close()
		state, err := inspector.Snapshot()
		if err != nil || !state.Disputed || state.Complete(pin) || state.Station == nil ||
			state.Station.Receipt != station || state.Recipient != nil {
			t.Fatalf("recovered collision changed the prior terminal or qualified the pair: %v", err)
		}
	}
}

func TestPhysicalTerminalCustodyV6SyncBeforeAckAndRecovery(t *testing.T) {
	anchor, station, recipient := physicalTerminalV6Fixture(t)
	pin := anchor.V5.Proof.AdmissionScope.ReceiptPublicKey
	path := physicalTerminalV6TestDir(t)
	journal, err := OpenPhysicalTerminalCustodyV6(path, &anchor, pin)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	if _, err := journal.Append(context.Background(), physicalTerminalV6Bytes(t, station)); err != nil {
		t.Fatal(err)
	}
	journal.syncDir = func() error { return errors.New("injected after rename") }
	if digest, err := journal.Append(t.Context(), physicalTerminalV6Bytes(t, recipient)); err == nil || digest != "" {
		t.Fatal("directory sync failure acknowledged a terminal")
	}
	if _, err := journal.Snapshot(); err == nil {
		t.Fatal("writer exposed state after publication ambiguity")
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	if inspector, err := openPhysicalTerminalCustodyV6(path, nil, pin, func(*os.File) error { return errors.New("injected reopen sync") }); err == nil {
		inspector.Close()
		t.Fatal("inspection exposed published facts before syncing the directory")
	}
	inspector, err := OpenPhysicalTerminalCustodyV6(path, nil, pin)
	if err != nil {
		t.Fatal(err)
	}
	state, err := inspector.Snapshot()
	if err != nil || !state.Complete(pin) || state.Recipient.Receipt != recipient {
		t.Fatalf("post-rename recovery did not preserve the observed fact after fsync: %v", err)
	}
	inspector.Close()
	if err := os.WriteFile(filepath.Join(path, physicalTerminalV6StageName), []byte("interrupted stage"), 0600); err != nil {
		t.Fatal(err)
	}
	if unconfirmed, err := OpenPhysicalTerminalCustodyV6(path, nil, pin); err == nil {
		unconfirmed.Close()
		t.Fatal("inspection exposed completeness with an unconfirmed staging file")
	}
}

func TestPhysicalTerminalCustodyV6ContinuationRetainsOriginalLock(t *testing.T) {
	anchor, station, _ := physicalTerminalV6Fixture(t)
	pin := anchor.V5.Proof.AdmissionScope.ReceiptPublicKey
	path := physicalTerminalV6TestDir(t)
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lock, err := os.OpenFile(filepath.Join(path, physicalTerminalV6LockName), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if journal, err := ContinuePhysicalTerminalCustodyV6(dir, lock, anchor, pin); err == nil {
		journal.Close()
		t.Fatal("V6 continuation accepted a lock the original writer never acquired")
	}
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	journal, err := ContinuePhysicalTerminalCustodyV6(dir, lock, anchor, pin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := journal.Append(t.Context(), physicalTerminalV6Bytes(t, station)); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	if inspector, err := OpenPhysicalTerminalCustodyV6(path, nil, pin); err == nil {
		inspector.Close()
		t.Fatal("closing the continuation released the still-running original writer lock")
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	inspector, err := OpenPhysicalTerminalCustodyV6(path, nil, pin)
	if err != nil {
		t.Fatal(err)
	}
	defer inspector.Close()
	state, err := inspector.Snapshot()
	if err != nil || state.Station == nil || state.Station.Receipt != station || state.Complete(pin) {
		t.Fatalf("inspection after original writer close did not recover exact partial custody: %v", err)
	}
}
