package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/stationrelay"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const stationManualRetirementEnv = "V2_CALLBACK_STATION_MANUAL_RETIREMENT"
const stationManualRetirementRecovery02 = "recovery-02"

type stationManualRetirementInput struct {
	Scope           stationrelay.Scope `json:"scope"`
	StationLeg      string             `json:"stationLeg"`
	RecipientLeg    string             `json:"recipientLeg"`
	StationCommitAt time.Time          `json:"stationCommitAt"`
}

func parseStationManualRetirement(body, originalScope []byte, now time.Time) (stationManualRetirementInput, error) {
	var input stationManualRetirementInput
	if !wirejson.Decode(body, &input) || !input.Scope.Valid() || !voicewire.IsUUID(input.StationLeg) ||
		!voicewire.IsUUID(input.RecipientLeg) || input.StationLeg == input.RecipientLeg ||
		input.StationLeg == input.Scope.Attempt || input.RecipientLeg == input.Scope.Attempt ||
		!input.StationCommitAt.Equal(time.UnixMicro(input.StationCommitAt.UnixMicro())) ||
		input.StationCommitAt.Before(input.Scope.IssuedAt) || !input.StationCommitAt.Before(input.Scope.Deadline) ||
		now.Before(input.Scope.Deadline) {
		return stationManualRetirementInput{}, errors.New("manual Station retirement requires the original expired scope and exact native commitment")
	}
	input.StationCommitAt = input.StationCommitAt.UTC()
	canonical, err := json.Marshal(input)
	if err != nil || !bytes.Equal(body, canonical) {
		return stationManualRetirementInput{}, errors.New("manual Station retirement input is noncanonical")
	}
	scope, err := json.Marshal(input.Scope)
	if err != nil || !bytes.Equal(scope, originalScope) {
		return stationManualRetirementInput{}, errors.New("manual Station retirement scope does not match the original relay input")
	}
	return input, nil
}

func reserveStationManualRetirement(dir int, attempt string) error {
	if !voicewire.IsUUID(attempt) {
		return errors.New("manual Station retirement attempt is invalid")
	}
	fd, err := unix.Openat(dir, "manual-retirement-"+attempt+".started",
		unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return errors.New("manual Station retirement has already started or cannot be reserved")
	}
	defer unix.Close(fd)
	if unix.Fsync(fd) != nil || unix.Fsync(dir) != nil {
		return errors.New("manual Station retirement reservation could not be persisted")
	}
	return nil
}

func exactStationManualRetirement02(scope stationrelay.Scope) bool {
	return scope.Tenant == "1248ef6c-2b59-4a36-b496-772549d4ac45" &&
		scope.Attempt == "17ab01da-f83e-43c3-a7ef-12771359dc48" &&
		scope.Runtime == "58de509d-1f5d-4838-ba43-fe9712ebaef8" &&
		scope.Core == "90928bd8-9914-4ea4-8c56-296edc71b3f9"
}

func readStationManualRetirementReceipt(dir int, name string, expected []byte) (bool, error) {
	var info unix.Stat_t
	err := unix.Fstatat(dir, name, &info, unix.AT_SYMLINK_NOFOLLOW)
	if errors.Is(err, unix.ENOENT) {
		return false, nil
	}
	if err != nil {
		return false, errors.New("manual Station retirement receipt is unavailable")
	}
	stored, err := readStationExecutorFile(dir, name, 0400, int64(len(expected)))
	if err != nil || !bytes.Equal(stored, expected) {
		return false, errors.New("manual Station retirement receipt differs from the original exact input")
	}
	return true, nil
}

func persistStationManualRetirementReceipt(dir int, name string, body []byte) error {
	// A process killed before publication may leave its private temporary
	// file behind. A later exact retry never treats a temporary as a receipt.
	pending := ".manual-retirement-" + rand.Text() + ".next"
	fd, err := unix.Openat(dir, pending, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0400)
	if err != nil {
		return errors.New("manual Station retirement receipt could not be staged")
	}
	defer unix.Unlinkat(dir, pending, 0)
	file := os.NewFile(uintptr(fd), pending)
	written, writeErr := file.Write(body)
	modeErr := file.Chmod(0400)
	syncErr := file.Sync()
	closeErr := file.Close()
	if written != len(body) || errors.Join(writeErr, modeErr, syncErr, closeErr) != nil ||
		unix.Renameat2(dir, pending, dir, name, unix.RENAME_NOREPLACE) != nil || unix.Fsync(dir) != nil {
		return errors.New("manual Station retirement receipt could not be sealed")
	}
	return nil
}

func finishStationManualRetirement(dir int, mode string, input stationManualRetirementInput, body []byte, mutate, checkOnly func() error) error {
	if mode != "1" && (mode != stationManualRetirementRecovery02 || !exactStationManualRetirement02(input.Scope)) {
		return errors.New("manual Station retirement recovery is outside the exact 02 fixture")
	}
	if err := unix.Flock(dir, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		return errors.New("manual Station retirement already has an active owner")
	}
	defer unix.Flock(dir, unix.LOCK_UN)
	if mode == "1" {
		if err := reserveStationManualRetirement(dir, input.Scope.Attempt); err != nil {
			return err
		}
		return mutate()
	}
	digest := sha256.Sum256(body)
	prefix := "manual-retirement-" + input.Scope.Attempt
	started := []byte(fmt.Sprintf("started sha256:%x\n", digest))
	confirmed := []byte(fmt.Sprintf("confirmed sha256:%x\n", digest))
	hasStart, err := readStationManualRetirementReceipt(dir, prefix+".started", started)
	if err != nil {
		return err
	}
	hasConfirmation, err := readStationManualRetirementReceipt(dir, prefix+".confirmed", confirmed)
	if err != nil {
		return err
	}
	if hasConfirmation {
		if !hasStart {
			return errors.New("manual Station retirement confirmation has no exact starting receipt")
		}
		// A seal might be visible after a process lost its directory fsync
		// acknowledgement. Re-establish durability before observing success.
		if unix.Fsync(dir) != nil {
			return errors.New("manual Station retirement confirmation could not be synchronized")
		}
		return checkOnly()
	}
	if !hasStart {
		if err := persistStationManualRetirementReceipt(dir, prefix+".started", started); err != nil {
			return err
		}
	} else if unix.Fsync(dir) != nil {
		return errors.New("manual Station retirement starting receipt could not be synchronized")
	}
	if err := mutate(); err != nil {
		return err
	}
	return persistStationManualRetirementReceipt(dir, prefix+".confirmed", confirmed)
}

func retireStationManualGeneration(ctx context.Context, out io.Writer) error {
	mode := os.Getenv(stationManualRetirementEnv)
	if (mode != "1" && mode != stationManualRetirementRecovery02) || os.Geteuid() != stationExecutorUID || os.Getegid() != stationExecutorGID {
		return errors.New("manual Station retirement requires explicit enablement and the private native executor identity")
	}
	dir, err := openStationExecutorDirectory(stationExecutorDirectory, 0700)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	body, err := readStationExecutorFile(dir, "manual-retirement.json", 0400, 2048)
	if err != nil {
		return err
	}
	relayDir, err := openStationExecutorDirectory(stationExecutorRelayTarget, 0700)
	if err != nil {
		return err
	}
	defer unix.Close(relayDir)
	scope, err := readStationExecutorFile(relayDir, "scope.json", 0400, 1536)
	if err != nil {
		return err
	}
	input, err := parseStationManualRetirement(body, scope, time.Now())
	if err != nil {
		return err
	}
	if mode == stationManualRetirementRecovery02 && !exactStationManualRetirement02(input.Scope) {
		return errors.New("manual Station retirement recovery is outside the exact 02 fixture")
	}
	password, passwordErr := readStationExecutorFile(dir, "esl-password", 0400, 64)
	defer clear(password)
	signing, signingErr := readStationExecutorFile(dir, "signing-key", 0400, 64)
	defer clear(signing)
	if passwordErr != nil || signingErr != nil || !observerPassword.Match(password) || !observerPassword.Match(signing) {
		return errors.New("manual Station retirement native credentials are unavailable")
	}
	var key [32]byte
	defer clear(key[:])
	if size, err := hex.Decode(key[:], signing); err != nil || size != len(key) || key == ([32]byte{}) {
		return errors.New("manual Station retirement native signing key is invalid")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	mutate := func() error {
		if err := stationrelay.RetireExpiredBridgedFixtureTerminal(ctx, input.Scope, string(password), key,
			input.StationLeg, input.RecipientLeg, input.StationCommitAt); err != nil {
			return errors.New("manual Station retirement did not confirm the exact native tombstone")
		}
		return nil
	}
	checkOnly := func() error {
		return stationrelay.CheckExpiredBridgedFixtureTerminal(ctx, input.Scope, string(password),
			input.StationLeg, input.RecipientLeg, input.StationCommitAt)
	}
	if err := finishStationManualRetirement(dir, mode, input, body, mutate, checkOnly); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "STATION_MANUAL_GENERATION_RETIRED %s %s\n", input.Scope.Attempt, input.Scope.Runtime)
	return err
}
