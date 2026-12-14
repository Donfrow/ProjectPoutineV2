package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"projectpoutinev2/internal/stationrelay"
)

func TestStationTerminalCustodyJournal(t *testing.T) {
	t.Run("one slot recoverable and cannot restart capture", func(t *testing.T) {
		dir, plan, station, _ := terminalCustodyFixture(t)
		journal := openTerminalCustodyFixture(t, dir, &plan)
		if _, err := openTerminalCustodyJournal(dir, nil); err == nil {
			t.Fatal("reader acquired a live writer lock")
		}
		body := terminalCustodyTestBody(t, station)
		var out bytes.Buffer
		if err := storeTerminalCustodyReceipt(t.Context(), journal, body, func(ack []byte) error {
			if !bytes.Equal(ack, terminalCustodyMessage("stored", terminalCustodyDigest(body))) {
				t.Fatal("writer tried to acknowledge another receipt")
			}
			visible, err := loadTerminalCustodyState(int(journal.dir.Fd()))
			if err != nil || visible.Station == nil || visible.Station.Receipt != station {
				t.Fatalf("receipt was not published before ACK: %v", err)
			}
			return io.ErrClosedPipe
		}, &out); !errors.Is(err, io.ErrClosedPipe) || out.Len() != 0 {
			t.Fatalf("failed ACK yielded successful output: %v, %q", err, &out)
		}
		journal.close()
		reopened := openTerminalCustodyFixture(t, dir, nil)
		if reopened.state.Station == nil || reopened.state.Station.Receipt != station || reopened.state.Recipient != nil {
			t.Fatal("inspection lost the saved terminal or filled the missing slot")
		}
		reopened.close()
		if _, err := openTerminalCustodyJournal(dir, &plan); err == nil {
			t.Fatal("a fresh capture reopened the historical journal")
		}
	})

	t.Run("independent slots and immutable anchor", func(t *testing.T) {
		dir, plan, station, recipient := terminalCustodyFixture(t)
		journal := openTerminalCustodyFixture(t, dir, &plan)
		defer journal.close()
		appendReceipt := func(receipt stationrelay.TerminalCustodyReceipt) error {
			_, err := journal.append(receipt, terminalCustodyTestBody(t, receipt))
			return err
		}
		if err := appendReceipt(recipient); err != nil {
			t.Fatal(err)
		}
		wrong := station
		wrong.Park.CommitAt = wrong.Park.CommitAt.Add(time.Microsecond)
		if err := appendReceipt(wrong); err == nil {
			t.Fatal("custody accepted a changed native commitment")
		}
		wrong = station
		wrong.Terminal.Sequence = recipient.Terminal.Sequence
		if err := appendReceipt(wrong); err == nil {
			t.Fatal("custody accepted a reused boot sequence")
		}
		if err := appendReceipt(station); err != nil {
			t.Fatal(err)
		}
		if err := appendReceipt(recipient); err == nil {
			t.Fatal("custody returned a second grant for the same slot")
		}
	})

	t.Run("before and after rename ambiguity", func(t *testing.T) {
		for _, published := range []bool{false, true} {
			name := "before rename"
			if published {
				name = "after rename"
			}
			t.Run(name, func(t *testing.T) {
				dir, plan, station, _ := terminalCustodyFixture(t)
				journal := openTerminalCustodyFixture(t, dir, &plan)
				journal.persist = func(dir, name, stage string, value any) error {
					if published {
						if err := persistState(dir, name, stage, value); err != nil {
							t.Fatalf("test could not publish exact candidate: %v", err)
						}
					}
					return io.ErrUnexpectedEOF
				}
				for range 2 {
					err := storeTerminalCustodyReceipt(t.Context(), journal, terminalCustodyTestBody(t, station), func([]byte) error {
						t.Error("ambiguous persistence emitted an ACK")
						return nil
					}, io.Discard)
					if err == nil {
						t.Fatal("persistence uncertainty returned success")
					}
				}
				journal.close()
				journal = openTerminalCustodyFixture(t, dir, nil)
				defer journal.close()
				if (journal.state.Station != nil) != published || journal.state.Recipient != nil {
					t.Fatal("recovery did not preserve only the published slots")
				}
			})
		}
	})

	t.Run("corrupt published snapshot rejected", func(t *testing.T) {
		dir, plan, _, _ := terminalCustodyFixture(t)
		journal := openTerminalCustodyFixture(t, dir, &plan)
		journal.close()
		if err := os.WriteFile(filepath.Join(dir, terminalCustodyStateFile), []byte("{}\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := openTerminalCustodyJournal(dir, nil); err == nil {
			t.Fatal("inspector accepted corrupt custody state")
		}
	})
}

func terminalCustodyFixture(t *testing.T) (string, terminalCustodyPlan, stationrelay.TerminalCustodyReceipt, stationrelay.TerminalCustodyReceipt) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	plan := terminalCustodyPlan{
		Tenant: "7cd9e2cb-f13e-484f-b793-a73d773e7def", Attempt: "47d67d69-54dd-489a-b80e-88096643ed1b",
		Runtime: "a93c8709-f0ee-4eb7-86fb-07ee4be90606", Core: "f88cd29d-50b6-474f-bcc6-09bf9d7242dc",
		Generation: "e0a28506-dc78-4bd4-b386-e3c6a9ca5a01", Recipient: "4d671c8e-1f22-4ac2-8994-f8dc7380c931",
		Deadline: now.Add(time.Second), CaptureUntil: now.Add(10 * time.Second),
	}
	park := stationrelay.ParkCheckpoint{
		Tenant: plan.Tenant, Attempt: plan.Attempt, Runtime: plan.Runtime, Core: plan.Core, Generation: plan.Generation,
		Park:     stationrelay.Fact{Leg: "0d84b22e-22e9-4355-9bad-64a681470c04", Sequence: 20, RawAt: now.Add(-time.Second)},
		CommitAt: now.Add(-100 * time.Millisecond),
	}
	station := stationrelay.TerminalCustodyReceipt{
		Park: park, Recipient: plan.Recipient, Kind: "station_terminal",
		Terminal: stationrelay.Fact{Leg: park.Park.Leg, Sequence: 23, RawAt: now.Add(-500 * time.Millisecond)},
	}
	recipient := stationrelay.TerminalCustodyReceipt{
		Park: park, Recipient: plan.Recipient, Kind: "recipient_terminal",
		Terminal: stationrelay.Fact{Leg: plan.Recipient, Sequence: 24, RawAt: now.Add(-600 * time.Millisecond)},
	}
	return dir, plan, station, recipient
}

func terminalCustodyTestBody(t *testing.T, receipt stationrelay.TerminalCustodyReceipt) []byte {
	t.Helper()
	body, err := json.Marshal(receipt)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func openTerminalCustodyFixture(t *testing.T, dir string, plan *terminalCustodyPlan) *terminalCustodyJournal {
	t.Helper()
	journal, err := openTerminalCustodyJournal(dir, plan)
	if err != nil {
		t.Fatal(err)
	}
	return journal
}
