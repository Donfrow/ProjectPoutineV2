package main

import (
	"bytes"
	"context"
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

const (
	recipientParkProofPlanDir    = "/station-recipient-park-proof-plan/input"
	recipientParkProofTLSDir     = "/station-recipient-park-proof-tls/input"
	recipientParkProofSpoolRoot  = "/station-recipient-park-proof-spool"
	recipientParkProofActorUID   = 65540
	recipientParkProofSpoolName  = "envelope.json"
	recipientParkProofSpoolStage = ".envelope.next"
	recipientParkProofSpoolStart = ".started"
	recipientParkProofSpoolLock  = ".reporter.lock"
)

func submitPhysicalRecipientParkProof(ctx context.Context, out io.Writer) error {
	return runPhysicalRecipientParkProofReporter(ctx, out, false)
}

func replayPhysicalRecipientParkProof(ctx context.Context, out io.Writer) error {
	return runPhysicalRecipientParkProofReporter(ctx, out, true)
}

func runPhysicalRecipientParkProofReporter(ctx context.Context, out io.Writer, replay bool) error {
	if os.Geteuid() != recipientParkProofActorUID {
		return errors.New("physical recipient Park proof requires its dedicated reporter identity")
	}
	var scope voicewire.CallbackPhysicalParkProofScope
	dir, err := openStationWitnessDirectory(recipientParkProofPlanDir)
	if err != nil {
		return err
	}
	defer unix.Close(dir)
	if !readStationCanonicalScope(dir, &scope) || !scope.Valid() {
		return errors.New("invalid physical recipient Park proof reporter provision")
	}
	var bridge *stationrelay.PhysicalBridgeScope
	if !replay {
		bridge, err = optionalPhysicalBridgeReporterScope(scope)
		if err != nil {
			return err
		}
	}
	tlsDir, err := openStationWitnessDirectory(recipientParkProofTLSDir)
	if err != nil {
		return err
	}
	defer unix.Close(tlsDir)
	identity, roots, err := stationWitnessTLS(tlsDir, voicewire.CallbackPhysicalParkProofName)
	if err != nil {
		return err
	}
	client, err := voicewire.ConfiguredCallbackWorkerClient(identity, roots, voicewire.CallbackPhysicalParkProofName)
	if err != nil {
		return err
	}
	defer client.CloseIdleConnections()
	spool, err := openRecipientParkProofSpool(replay)
	if err != nil {
		return err
	}
	defer spool.close()

	var envelope voicewire.CallbackPhysicalParkProofEnvelope
	if replay {
		envelope, err = spool.replay(scope)
	} else {
		envelope, err = spool.capture(ctx, scope, out)
	}
	if err != nil {
		return err
	}
	request, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if !replay {
		var cancelLive context.CancelFunc
		request, cancelLive = context.WithDeadline(request, scope.OriginalDeadline)
		defer cancelLive()
	}
	ack, err := voicewire.SubmitPhysicalCallbackParkProof(request, client, envelope)
	if err != nil {
		return err
	}
	if err := json.NewEncoder(out).Encode(ack); err != nil {
		return err
	}
	if bridge != nil && ack.Outcome == "stored" {
		return stationrelay.ServePhysicalBridgeProof(ctx, *bridge, stationrelay.PhysicalBridgeProof{Envelope: envelope, Ack: ack})
	}
	return nil
}

type recipientParkProofSpool struct {
	dir  *os.File
	lock *os.File
}

func openRecipientParkProofSpool(replay bool) (*recipientParkProofSpool, error) {
	const directoryFlags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	root, err := unix.Open(recipientParkProofSpoolRoot, directoryFlags, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	var info unix.Stat_t
	if unix.Fstat(root, &info) != nil || info.Uid != 0 || info.Gid != stationWitnessInputGroup || info.Mode&unix.S_ISGID == 0 {
		return nil, errors.New("physical recipient Park proof spool root did not match its private volume")
	}
	created := false
	if !replay {
		err := unix.Mkdirat(root, "store", 0750)
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, err
		}
		created = err == nil
	}
	dir, err := unix.Openat(root, "store", directoryFlags, 0)
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(dir), "physical recipient Park proof spool")
	opened := false
	defer func() {
		if !opened {
			directory.Close()
		}
	}()
	if created && (unix.Fchmod(dir, 02750) != nil || unix.Fsync(root) != nil) {
		return nil, errors.New("physical recipient Park proof spool setup was unconfirmed")
	}
	if unix.Fstat(dir, &info) != nil || info.Uid != recipientParkProofActorUID || info.Gid != stationWitnessInputGroup || info.Mode&07777 != 02750 {
		return nil, errors.New("physical recipient Park proof spool did not match its private boundary")
	}
	lockFlags := unix.O_RDONLY
	if !replay {
		lockFlags = unix.O_RDWR | unix.O_CREAT
	}
	fd, err := unix.Openat(dir, recipientParkProofSpoolLock, lockFlags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	lock := os.NewFile(uintptr(fd), "physical recipient Park proof spool lock")
	if unix.Fstat(fd, &info) != nil || info.Uid != recipientParkProofActorUID || info.Gid != stationWitnessInputGroup ||
		info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0600 || info.Nlink != 1 || info.Size != 0 ||
		unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil {
		lock.Close()
		return nil, errors.New("physical recipient Park proof spool lock is unavailable")
	}
	opened = true
	return &recipientParkProofSpool{dir: directory, lock: lock}, nil
}

func (spool *recipientParkProofSpool) close() {
	spool.lock.Close()
	spool.dir.Close()
}

func (spool *recipientParkProofSpool) capture(ctx context.Context, scope voicewire.CallbackPhysicalParkProofScope, out io.Writer) (voicewire.CallbackPhysicalParkProofEnvelope, error) {
	var empty voicewire.CallbackPhysicalParkProofEnvelope
	dir := int(spool.dir.Fd())
	if !scope.OriginalDeadline.After(time.Now()) || !terminalCustodyNameAbsent(dir, recipientParkProofSpoolStart) ||
		!terminalCustodyNameAbsent(dir, recipientParkProofSpoolName) || !terminalCustodyNameAbsent(dir, recipientParkProofSpoolStage) {
		return empty, errors.New("physical recipient Park proof reporter handoff is closed")
	}
	if err := saveRecipientAdmissionEvidenceFile(dir, recipientParkProofSpoolStart, 0400, []byte(scope.Attempt)); err != nil {
		return empty, err
	}
	if err := spool.dir.Sync(); err != nil {
		return empty, err
	}
	fmt.Fprintf(out, "STATION_RECIPIENT_PARK_PROOF_REPORTER_WAITING %s\n", scope.Attempt)
	body, err := stationrelay.ReadPhysicalRecipientParkProof(ctx, scope)
	if err != nil {
		return empty, err
	}
	envelope, err := decodeRecipientParkProofEnvelope(body, scope)
	if err != nil {
		return empty, err
	}
	if err := saveRecipientAdmissionEvidenceFile(dir, recipientParkProofSpoolStage, 0440, body); err != nil {
		return empty, err
	}
	if err := unix.Renameat2(dir, recipientParkProofSpoolStage, dir, recipientParkProofSpoolName, unix.RENAME_NOREPLACE); err != nil {
		return empty, errors.New("physical recipient Park proof spool publication is unconfirmed")
	}
	if err := spool.dir.Sync(); err != nil {
		return empty, err
	}
	fmt.Fprintf(out, "STATION_RECIPIENT_PARK_PROOF_REPORTER_SYNCED %s %s\n", scope.Attempt, envelope.ProofDigest)
	return envelope, nil
}

func (spool *recipientParkProofSpool) replay(scope voicewire.CallbackPhysicalParkProofScope) (voicewire.CallbackPhysicalParkProofEnvelope, error) {
	var empty voicewire.CallbackPhysicalParkProofEnvelope
	dir := int(spool.dir.Fd())
	start, err := readRecipientAdmissionPrivateFile(dir, recipientParkProofSpoolStart, recipientParkProofActorUID, 0400, 36)
	if err != nil || string(start) != scope.Attempt || !terminalCustodyNameAbsent(dir, recipientParkProofSpoolStage) {
		return empty, errors.New("physical recipient Park proof replay has no completed original spool")
	}
	body, err := readRecipientAdmissionPrivateFile(dir, recipientParkProofSpoolName, recipientParkProofActorUID, 0440,
		voicewire.MaxCallbackPhysicalParkProofBytes)
	if err != nil {
		return empty, err
	}
	envelope, err := decodeRecipientParkProofEnvelope(body, scope)
	if err != nil {
		return empty, err
	}
	if err := spool.dir.Sync(); err != nil {
		return empty, err
	}
	return envelope, nil
}

func decodeRecipientParkProofEnvelope(body []byte, scope voicewire.CallbackPhysicalParkProofScope) (voicewire.CallbackPhysicalParkProofEnvelope, error) {
	var envelope voicewire.CallbackPhysicalParkProofEnvelope
	if len(body) > voicewire.MaxCallbackPhysicalParkProofBytes || !wirejson.Decode(body, &envelope) || !scope.Matches(envelope) {
		return envelope, errors.New("physical recipient Park proof does not match its pinned reporter scope")
	}
	canonical, err := json.Marshal(envelope)
	if err != nil || !bytes.Equal(body, canonical) {
		return envelope, errors.New("physical recipient Park proof spool is noncanonical")
	}
	return envelope, nil
}
