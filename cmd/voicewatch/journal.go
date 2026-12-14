package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const (
	journalName        = "journal.json"
	journalStagingName = ".journal.next"
	maxObservations    = 128
	maxJournalBytes    = 64 << 10
	freshness          = time.Minute
)

var (
	journalUUID           = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	errInvalidJournal     = errors.New("voice observation journal is invalid")
	errInvalidObservation = errors.New("voice observation is invalid")
)

type observationRow struct {
	CoreID   string     `json:"coreId"`
	LegID    string     `json:"legId"`
	State    string     `json:"state"`
	ParkedAt *time.Time `json:"parkedAt,omitempty"`
	HangupAt *time.Time `json:"hangupAt,omitempty"`
}

type journal struct {
	Version         int              `json:"version"`
	Connection      string           `json:"connection"`
	AuthenticatedAt *time.Time       `json:"authenticatedAt,omitempty"`
	HeartbeatAt     *time.Time       `json:"heartbeatAt,omitempty"`
	Saturated       bool             `json:"saturated"`
	Observations    []observationRow `json:"observations"`
	liveCoreID      string
}

func newJournal() journal {
	return journal{Version: 1, Connection: "disconnected", Observations: make([]observationRow, 0)}
}

func readJournal(dir string) (journal, error) {
	path := filepath.Join(dir, journalName)
	info, err := os.Lstat(path)
	if err != nil {
		return journal{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxJournalBytes {
		return journal{}, errInvalidJournal
	}
	file, err := os.Open(path)
	if err != nil {
		return journal{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxJournalBytes+1))
	if err != nil {
		return journal{}, err
	}
	var state journal
	if len(data) > maxJournalBytes || !wirejson.Decode(data, &state) || !state.valid() {
		return journal{}, errInvalidJournal
	}
	return state, nil
}

func timestampValid(at *time.Time) bool {
	return at != nil && !at.IsZero()
}

func (j journal) valid() bool {
	if j.Version != 1 || j.Observations == nil || len(j.Observations) > maxObservations || j.Saturated != (len(j.Observations) == maxObservations) {
		return false
	}
	if j.Connection != "disconnected" && j.Connection != "listening" {
		return false
	}
	if (j.Connection == "listening" && !timestampValid(j.AuthenticatedAt)) || (j.AuthenticatedAt != nil && !timestampValid(j.AuthenticatedAt)) ||
		(j.HeartbeatAt != nil && (!timestampValid(j.HeartbeatAt) || !timestampValid(j.AuthenticatedAt) || j.HeartbeatAt.Before(*j.AuthenticatedAt))) {
		return false
	}
	seen := make(map[[2]string]bool, len(j.Observations))
	for _, row := range j.Observations {
		key := [2]string{row.CoreID, row.LegID}
		if !journalUUID.MatchString(row.CoreID) || !journalUUID.MatchString(row.LegID) || seen[key] {
			return false
		}
		seen[key] = true
		switch row.State {
		case "open", "interrupted":
			if !timestampValid(row.ParkedAt) || row.HangupAt != nil || (row.State == "open" && j.Connection != "listening") {
				return false
			}
		case "closed":
			if !timestampValid(row.ParkedAt) || !timestampValid(row.HangupAt) || row.HangupAt.Before(*row.ParkedAt) {
				return false
			}
		case "unmatched":
			if row.ParkedAt != nil || !timestampValid(row.HangupAt) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (j journal) persist(dir string) error {
	if !j.valid() {
		return errInvalidJournal
	}
	return persistState(dir, journalName, journalStagingName, j)
}

func persistState(dir, name, staging string, state any) error {
	return persistStateBeforeRename(dir, name, staging, state, nil)
}

func persistStateBeforeRename(dir, name, staging string, state any, beforeRename func() error) error {
	file, err := os.OpenFile(filepath.Join(dir, staging), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = json.NewEncoder(file).Encode(state)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if beforeRename != nil {
		if err := beforeRename(); err != nil {
			return err
		}
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	return syncObservationDirectory(dir)
}

func (j *journal) disconnect() bool {
	updated := j.Connection != "disconnected"
	j.Connection = "disconnected"
	j.liveCoreID = ""
	return j.interruptOpen() || updated
}

func (j *journal) interruptOpen() bool {
	updated := false
	for i := range j.Observations {
		if j.Observations[i].State == "open" {
			j.Observations[i].State = "interrupted"
			updated = true
		}
	}
	return updated
}

func (j *journal) listen(now time.Time) {
	j.disconnect()
	now = now.UTC()
	j.Connection = "listening"
	j.AuthenticatedAt = &now
	j.HeartbeatAt = nil
}

func (j journal) healthy(now time.Time) bool {
	if j.Connection != "listening" || j.Saturated || j.AuthenticatedAt == nil {
		return false
	}
	last := j.AuthenticatedAt
	if j.HeartbeatAt != nil {
		last = j.HeartbeatAt
	}
	age := now.Sub(*last)
	return age >= 0 && age <= freshness
}

func (j *journal) observe(event observationEvent, now time.Time) (bool, error) {
	if j.Connection != "listening" || event.At.IsZero() || !journalUUID.MatchString(event.CoreID) {
		return false, errInvalidObservation
	}
	if event.Kind != "heartbeat" && ((event.Kind != "park" && event.Kind != "hangup") || !journalUUID.MatchString(event.LegID)) {
		return false, errInvalidObservation
	}
	interrupted := j.liveCoreID != "" && j.liveCoreID != event.CoreID && j.interruptOpen()
	j.liveCoreID = event.CoreID
	if event.Kind == "heartbeat" {
		now = now.UTC()
		if now.Before(*j.AuthenticatedAt) || (j.HeartbeatAt != nil && !now.After(*j.HeartbeatAt)) {
			return interrupted, nil
		}
		j.HeartbeatAt = &now
		return true, nil
	}
	instant := event.At.UTC()
	for i := range j.Observations {
		row := &j.Observations[i]
		if row.CoreID != event.CoreID || row.LegID != event.LegID {
			continue
		}
		if row.State == "open" && event.Kind == "hangup" && !instant.Before(*row.ParkedAt) {
			row.State = "closed"
			row.HangupAt = &instant
			return true, nil
		}
		return interrupted, nil
	}
	if j.Saturated {
		return interrupted, nil
	}
	row := observationRow{CoreID: event.CoreID, LegID: event.LegID, State: "open", ParkedAt: &instant}
	if event.Kind == "hangup" {
		row.State = "unmatched"
		row.ParkedAt = nil
		row.HangupAt = &instant
	}
	j.Observations = append(j.Observations, row)
	j.Saturated = len(j.Observations) == maxObservations
	return true, nil
}
