package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"projectpoutinev2/internal/wirejson"
)

// The writer lock covers the entire recovery and the subsequent subscription.
// A crash after writing a terminal fact but before rename can leave the only
// copy in .next. Never delete an unreadable or conflicting pair at startup.
func recoverObserver(dir string, now time.Time) (journal, *deliverySpool, error) {
	state, err := readJournal(dir)
	if errors.Is(err, os.ErrNotExist) {
		state = newJournal()
	} else if err != nil {
		return journal{}, nil, errors.New("voice observation journal cannot be read safely")
	}
	spool, err := loadDeliverySpool(dir)
	if err != nil {
		return journal{}, nil, err
	}
	var staged journal
	jfile, err := readStaging(dir, journalStagingName, maxJournalBytes, &staged)
	if err != nil || jfile != nil && (!staged.valid() || !journalSuccessor(state, staged)) {
		return journal{}, nil, errors.New("voice observation staging requires reconciliation")
	}
	var next deliveryState
	dfile, err := readStaging(dir, deliveryStagingName, maxDeliveryBytes, &next)
	if err != nil || dfile != nil && (!next.valid() || !deliverySuccessor(spool.state, next)) {
		return journal{}, nil, errors.New("voice delivery staging requires reconciliation")
	}

	// Validate both files before touching either. A further interruption after
	// either rename leaves a complete checkpoint that can be reopened as usual.
	if dfile != nil {
		if err := installStaging(dir, deliveryStagingName, deliveryName, dfile); err != nil {
			return journal{}, nil, err
		}
		spool.state = next
	}
	if jfile != nil {
		if err := installStaging(dir, journalStagingName, journalName, jfile); err != nil {
			return journal{}, nil, err
		}
		state = staged
	}
	if err := spool.retire(now); err != nil {
		return journal{}, nil, err
	}
	state.disconnect()
	if err := state.persist(dir); err != nil {
		return journal{}, nil, errors.New("voice observation journal cannot be committed")
	}
	return state, spool, nil
}

// Only accept a complete, regular, private file in the writer's exact format.
func readStaging(dir, name string, limit int64, out any) (os.FileInfo, error) {
	path := filepath.Join(dir, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > limit {
		return nil, errInvalidJournal
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, errInvalidJournal
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) != info.Size() || !wirejson.Decode(raw, out) {
		return nil, errInvalidJournal
	}
	canonical, err := json.Marshal(out)
	if err != nil || !bytes.Equal(raw, append(canonical, '\n')) {
		return nil, errInvalidJournal
	}
	return info, f.Sync()
}

func installStaging(dir, stage, name string, expected os.FileInfo) error {
	path := filepath.Join(dir, stage)
	info, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, expected) || os.Rename(path, filepath.Join(dir, name)) != nil || syncObservationDirectory(dir) != nil {
		return errors.New("voice observer checkpoint recovery could not be confirmed")
	}
	return nil
}

func journalSuccessor(before, after journal) bool {
	if len(after.Observations) < len(before.Observations) || len(after.Observations) > len(before.Observations)+1 {
		return false
	}
	if before.AuthenticatedAt != nil && (after.AuthenticatedAt == nil || after.AuthenticatedAt.Before(*before.AuthenticatedAt)) {
		return false
	}
	if before.HeartbeatAt != nil && after.AuthenticatedAt.Equal(*before.AuthenticatedAt) &&
		(after.HeartbeatAt == nil || after.HeartbeatAt.Before(*before.HeartbeatAt)) {
		return false
	}
	for i, prior := range before.Observations {
		row := after.Observations[i]
		if prior.State == "open" && (row.State == "closed" || row.State == "interrupted") {
			prior.State, prior.HangupAt = row.State, row.HangupAt
		}
		if !reflect.DeepEqual(prior, row) {
			return false
		}
	}
	return true
}

// Automatically recover an appended fact or retirement only. Reductions,
// edited dispatch fences and uncertain acknowledgements need reconciliation.
// A staged file by itself can never authorize a switch command.
func deliverySuccessor(before, after deliveryState) bool {
	if reflect.DeepEqual(before, after) {
		return true
	}
	if len(after.Pending) != len(before.Pending)+1 {
		return false
	}
	appended := after.Pending[len(before.Pending)]
	if appended.Kind == "open" && before.Active == nil {
		before.Active = &appended
	} else {
		if before.Active == nil || appended.Binding != before.Active.Binding || appended.Observation != before.Active.Observation || appended.Kind == "open" {
			return false
		}
		if appended.Kind == "retire" {
			before.Active = nil
			if after.LastPressure != nil && (before.LastPressure == nil || !after.LastPressure.Before(*before.LastPressure)) {
				before.LastPressure = after.LastPressure
			}
		}
	}
	after.Pending = after.Pending[:len(before.Pending)]
	return reflect.DeepEqual(before, after)
}
