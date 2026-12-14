package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalConnectedSpoolRoot      = "/station-physical-connected-spool"
	physicalConnectedClaimStarted   = ".claim-started.json"
	physicalConnectedNativeSpent    = ".native-spent.json"
	physicalConnectedConfirmation   = "confirmation.json"
	physicalConnectedConfirmStarted = ".confirmation-started.json"
	physicalConnectedConfirmReplay  = ".confirmation-replay.json"
	physicalConnectedConfirmAck     = ".confirmation-ack.json"
)

type physicalConnectedSpool struct {
	dir, lock *os.File
}

func openPhysicalConnectedSpool(create bool) (*physicalConnectedSpool, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	const store = "store"
	root, err := unix.Open(physicalConnectedSpoolRoot, flags, 0)
	if err != nil {
		return nil, errors.New("physical connected media spool volume is unavailable")
	}
	defer unix.Close(root)
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(root, &info) != nil || info.Uid != 0 || info.Gid != stationWitnessInputGroup || info.Mode&unix.S_ISGID == 0 ||
		unix.Fstatfs(root, &fs) != nil || fs.Flags&unix.ST_RDONLY != 0 {
		return nil, errors.New("physical connected media spool volume is invalid")
	}
	created := false
	if create {
		err = unix.Mkdirat(root, store, 0700)
		if err != nil && !errors.Is(err, unix.EEXIST) {
			return nil, errors.New("physical connected media spool directory could not be created")
		}
		created = err == nil
	}
	fd, err := unix.Openat(root, store, flags, 0)
	if err != nil {
		return nil, errors.New("physical connected media spool directory is unavailable")
	}
	dir := os.NewFile(uintptr(fd), "physical connected media spool")
	if (created && (unix.Fchmod(fd, 0700) != nil || unix.Fsync(root) != nil)) ||
		unix.Fstat(fd, &info) != nil || info.Uid != physicalConnectedBrokerUID || info.Gid != stationWitnessInputGroup || info.Mode&07777 != 0700 {
		dir.Close()
		return nil, errors.New("physical connected media spool directory is invalid")
	}
	lockFlags := unix.O_RDWR | unix.O_CLOEXEC | unix.O_NOFOLLOW | unix.O_NONBLOCK
	if create {
		lockFlags |= unix.O_CREAT
	}
	lockFD, err := unix.Openat(fd, ".writer.lock", lockFlags, 0600)
	if err != nil {
		dir.Close()
		return nil, errors.New("physical connected media writer lock is unavailable")
	}
	lock := os.NewFile(uintptr(lockFD), "physical connected media writer lock")
	if unix.Fstat(lockFD, &info) != nil || info.Uid != physicalConnectedBrokerUID || info.Gid != stationWitnessInputGroup ||
		info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0600 || info.Nlink != 1 || info.Size != 0 ||
		unix.Flock(lockFD, unix.LOCK_EX|unix.LOCK_NB) != nil || dir.Sync() != nil {
		lock.Close()
		dir.Close()
		return nil, errors.New("physical connected media spool is locked or unavailable")
	}
	return &physicalConnectedSpool{dir: dir, lock: lock}, nil
}

func (spool *physicalConnectedSpool) close() {
	spool.lock.Close()
	spool.dir.Close()
}

func (spool *physicalConnectedSpool) absent(name string) bool {
	return terminalCustodyNameAbsent(int(spool.dir.Fd()), name)
}

func (spool *physicalConnectedSpool) fresh() bool {
	return spool.absent(physicalConnectedClaimStarted) && spool.absent(physicalConnectedNativeSpent) && spool.absent(physicalConnectedConfirmation) &&
		spool.absent(physicalConnectedConfirmStarted) && spool.absent(physicalConnectedConfirmReplay) && spool.absent(physicalConnectedConfirmAck)
}

func (spool *physicalConnectedSpool) save(name string, value any) error {
	body, err := json.Marshal(value)
	if err != nil || len(body) == 0 || len(body) > 1024 {
		return errors.New("invalid physical connected media spool record")
	}
	if err := saveRecipientAdmissionEvidenceFile(int(spool.dir.Fd()), name, 0400, body); err != nil {
		return errors.New("physical connected media spool record already exists or could not be saved")
	}
	return spool.dir.Sync()
}

func (spool *physicalConnectedSpool) read(name string, output any) bool {
	body, err := readRecipientAdmissionPrivateFile(int(spool.dir.Fd()), name, physicalConnectedBrokerUID, 0400, 1024)
	if err != nil || !wirejson.Decode(body, output) {
		return false
	}
	canonical, err := json.Marshal(output)
	return err == nil && bytes.Equal(body, canonical)
}

func (spool *physicalConnectedSpool) replay(plan physicalConnectedPlan) (voicewire.CallbackPhysicalConnectedConfirmation, error) {
	var confirmation voicewire.CallbackPhysicalConnectedConfirmation
	var request voicewire.CallbackPhysicalConnectedClaimRequest
	var spend physicalConnectedSpend
	var confirmDigest string
	if !spool.absent(physicalConnectedConfirmReplay) || !spool.absent(physicalConnectedConfirmAck) ||
		!spool.read(physicalConnectedClaimStarted, &request) || request != plan.request() ||
		!spool.read(physicalConnectedNativeSpent, &spend) || !spool.read(physicalConnectedConfirmation, &confirmation) ||
		!spool.read(physicalConnectedConfirmStarted, &confirmDigest) {
		return voicewire.CallbackPhysicalConnectedConfirmation{}, errors.New("physical connected media has no replayable confirmation")
	}
	public, err := physicalConnectedHex(plan.AttestationPublicKey, ed25519.PublicKeySize)
	if err != nil || !confirmation.Verify(ed25519.PublicKey(public)) || confirmation.Tenant != plan.Tenant || confirmation.Attempt != plan.Attempt ||
		confirmation.Runtime != plan.Runtime || confirmation.Request != plan.Request || confirmation.LeaseID != spend.LeaseID ||
		confirmation.ScopeDigest != spend.ScopeDigest || confirmation.Digest() != confirmDigest ||
		confirmation.AcknowledgedAt.Before(plan.BridgeCommit) || !confirmation.AcknowledgedAt.Before(plan.SetupUntil) {
		return voicewire.CallbackPhysicalConnectedConfirmation{}, errors.New("physical connected media confirmation is outside its original scope")
	}
	return confirmation, nil
}
