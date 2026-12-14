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
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalTerminalPairSpoolRoot  = "/station-physical-terminal-pair-spool"
	physicalTerminalPairSpoolLock  = ".reporter.lock"
	physicalTerminalPairSpoolStart = ".started"
	physicalTerminalPairSpoolStage = ".pair.next"
	physicalTerminalPairSpoolName  = "pair.json"
	physicalTerminalPairSpoolMax   = physicalTerminalPairMaxBody + 128
)

type physicalTerminalPairSpoolRecord struct {
	Digest string          `json:"digest"`
	Body   json.RawMessage `json:"body"`
}

type physicalTerminalPairSpool struct {
	dir, lock *os.File
}

func openPhysicalTerminalPairSpool(replay bool) (*physicalTerminalPairSpool, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	root, err := unix.Open(physicalTerminalPairSpoolRoot, flags, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(root, &info) != nil || info.Uid != 0 || info.Gid != stationWitnessInputGroup || info.Mode&unix.S_ISGID == 0 ||
		unix.Fstatfs(root, &fs) != nil || fs.Flags&unix.ST_RDONLY != 0 {
		return nil, errors.New("physical terminal pair spool volume is invalid")
	}
	created := false
	if !replay {
		err := unix.Mkdirat(root, "store", 0700)
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, err
		}
		created = err == nil
	}
	fd, err := unix.Openat(root, "store", flags, 0)
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(fd), "physical terminal pair spool")
	opened := false
	defer func() {
		if !opened {
			directory.Close()
		}
	}()
	if (created && (unix.Fchmod(fd, 0700) != nil || unix.Fsync(root) != nil)) ||
		unix.Fstat(fd, &info) != nil || info.Uid != physicalTerminalPairReporterUID ||
		info.Gid != stationWitnessInputGroup || info.Mode&07777 != 0700 {
		return nil, errors.New("physical terminal pair spool directory is invalid")
	}
	lockFlags := unix.O_RDONLY
	if !replay {
		lockFlags = unix.O_RDWR | unix.O_CREAT
	}
	lockFD, err := unix.Openat(fd, physicalTerminalPairSpoolLock, lockFlags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	lock := os.NewFile(uintptr(lockFD), "physical terminal pair reporter lock")
	if unix.Fstat(lockFD, &info) != nil || info.Uid != physicalTerminalPairReporterUID || info.Gid != stationWitnessInputGroup ||
		info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0600 || info.Nlink != 1 || info.Size != 0 ||
		unix.Flock(lockFD, unix.LOCK_EX|unix.LOCK_NB) != nil {
		lock.Close()
		return nil, errors.New("physical terminal pair reporter spool is locked")
	}
	opened = true
	return &physicalTerminalPairSpool{dir: directory, lock: lock}, nil
}

func (spool *physicalTerminalPairSpool) close() {
	spool.lock.Close()
	spool.dir.Close()
}

func physicalTerminalPairScopeSeal(scope physicalTerminalPairReporterScope) ([]byte, error) {
	body, err := json.Marshal(scope)
	if err != nil {
		return nil, err
	}
	return []byte(physicalTerminalPairBodyDigest(body)), nil
}

func (spool *physicalTerminalPairSpool) capture(ctx context.Context, scope physicalTerminalPairReporterScope,
	pin string, out io.Writer) (physicalTerminalPairSpoolRecord, error) {
	var empty physicalTerminalPairSpoolRecord
	dir := int(spool.dir.Fd())
	now := time.Now()
	if !scope.valid() || ctx.Err() != nil || !scope.CaptureUntil.After(now) || !terminalCustodyNameAbsent(dir, physicalTerminalPairSpoolStart) ||
		!terminalCustodyNameAbsent(dir, physicalTerminalPairSpoolStage) || !terminalCustodyNameAbsent(dir, physicalTerminalPairSpoolName) {
		return empty, errors.New("physical terminal pair reporter capture is closed")
	}
	ctx, cancel := context.WithDeadline(ctx, now.Add(scope.CaptureUntil.Sub(now)))
	defer cancel()
	scopeSeal, err := physicalTerminalPairScopeSeal(scope)
	if err != nil || saveRecipientAdmissionEvidenceFile(dir, physicalTerminalPairSpoolStart, 0400, scopeSeal) != nil || spool.dir.Sync() != nil {
		return empty, errors.New("physical terminal pair reporter start was not durable")
	}
	fmt.Fprintf(out, "STATION_PHYSICAL_TERMINAL_PAIR_REPORTER_WAITING %s\n", scope.Pickup.Anchor.Attempt)
	body, err := awaitPhysicalTerminalPairSource(ctx, scope.CaptureUntil)
	if err != nil {
		return empty, err
	}
	if _, err := decodePhysicalTerminalPair(body, scope, pin); err != nil {
		return empty, err
	}
	record := physicalTerminalPairSpoolRecord{Digest: physicalTerminalPairBodyDigest(body), Body: body}
	saved, err := json.Marshal(record)
	if err != nil || len(saved) > physicalTerminalPairSpoolMax || ctx.Err() != nil || !scope.CaptureUntil.After(time.Now()) {
		return empty, errors.New("physical terminal pair spool record is unavailable")
	}
	if err := saveRecipientAdmissionEvidenceFile(dir, physicalTerminalPairSpoolStage, 0400, saved); err != nil {
		return empty, err
	}
	if err := unix.Renameat2(dir, physicalTerminalPairSpoolStage, dir, physicalTerminalPairSpoolName, unix.RENAME_NOREPLACE); err != nil {
		return empty, errors.New("physical terminal pair spool publication is unconfirmed")
	}
	if err := spool.dir.Sync(); err != nil {
		return empty, errors.New("physical terminal pair spool publication is not durable")
	}
	return record, nil
}

func (spool *physicalTerminalPairSpool) replay(scope physicalTerminalPairReporterScope) (physicalTerminalPairSpoolRecord, error) {
	var empty physicalTerminalPairSpoolRecord
	dir := int(spool.dir.Fd())
	scopeSeal, err := physicalTerminalPairScopeSeal(scope)
	if err != nil || !scope.valid() || !terminalCustodyNameAbsent(dir, physicalTerminalPairSpoolStage) {
		return empty, errors.New("physical terminal pair replay lacks its completed original spool")
	}
	original, err := readRecipientAdmissionPrivateFile(dir, physicalTerminalPairSpoolStart, physicalTerminalPairReporterUID, 0400, 64)
	if err != nil || !bytes.Equal(original, scopeSeal) {
		return empty, errors.New("physical terminal pair replay has a different original scope")
	}
	raw, err := readRecipientAdmissionPrivateFile(dir, physicalTerminalPairSpoolName, physicalTerminalPairReporterUID, 0400, physicalTerminalPairSpoolMax)
	if errors.Is(err, unix.ENOENT) {
		return empty, errors.New("physical terminal pair replay lacks its completed original spool")
	}
	if err != nil {
		return empty, err
	}
	record, err := decodePhysicalTerminalPairSpoolRecord(raw)
	if err != nil || spool.dir.Sync() != nil {
		return empty, errors.New("physical terminal pair replay cannot verify its exact durable bytes")
	}
	return record, nil
}

func decodePhysicalTerminalPairSpoolRecord(raw []byte) (physicalTerminalPairSpoolRecord, error) {
	var record physicalTerminalPairSpoolRecord
	if len(raw) > physicalTerminalPairSpoolMax || !wirejson.Decode(raw, &record) ||
		len(record.Body) == 0 || len(record.Body) > physicalTerminalPairMaxBody || !validTerminalCustodyDigest(record.Digest) ||
		record.Digest != physicalTerminalPairBodyDigest(record.Body) {
		return physicalTerminalPairSpoolRecord{}, errors.New("physical terminal pair spool content is invalid")
	}
	canonical, err := json.Marshal(record)
	if err != nil || !bytes.Equal(raw, canonical) {
		return physicalTerminalPairSpoolRecord{}, errors.New("physical terminal pair spool content is noncanonical")
	}
	return record, nil
}
