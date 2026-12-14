package main

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"

	"projectpoutinev2/internal/voicewire"
)

const (
	physicalEndWorkerUID   = 65543
	physicalEndSpoolRoot   = "/station-physical-end-spool"
	physicalEndClaimMarker = ".claim-started.json"
	physicalEndSpentMarker = ".native-spent"
)

type physicalEndSpool struct {
	dir, lock *os.File
}

func openPhysicalEndSpool() (*physicalEndSpool, error) {
	root, err := openPhysicalEndSpoolRoot()
	if err != nil {
		return nil, err
	}
	defer unix.Close(root)
	return openPhysicalEndSpoolAt(root, "store", false)
}

func openPhysicalEndSpoolRoot() (int, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	root, err := unix.Open(physicalEndSpoolRoot, flags, 0)
	if err != nil {
		return -1, err
	}
	var info unix.Stat_t
	var fs unix.Statfs_t
	if unix.Fstat(root, &info) != nil || info.Uid != 0 || info.Gid != stationWitnessInputGroup || info.Mode&unix.S_ISGID == 0 ||
		unix.Fstatfs(root, &fs) != nil || fs.Flags&unix.ST_RDONLY != 0 {
		unix.Close(root)
		return -1, errors.New("physical End spool volume is invalid")
	}
	return root, nil
}

func openPhysicalEndDispatchSpool(root int, tenant, attempt string) (*physicalEndSpool, error) {
	if !voicewire.IsUUID(tenant) || !voicewire.IsUUID(attempt) {
		return nil, errors.New("physical End spool requires an exact tenant and attempt")
	}
	spool, err := openPhysicalEndSpoolAt(root, tenant+"_"+attempt, true)
	if err != nil {
		return nil, err
	}
	// A previous process can leave the directory visible before its parent
	// sync. Confirm that entry before recording a spend in the child.
	if err := unix.Fsync(root); err != nil {
		spool.close()
		return nil, err
	}
	return spool, nil
}

func openPhysicalEndSpoolAt(root int, name string, recoverCreation bool) (*physicalEndSpool, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	err := unix.Mkdirat(root, name, 0700)
	if err != nil && !errors.Is(err, unix.EEXIST) {
		return nil, err
	}
	created := err == nil
	dir, err := unix.Openat(root, name, flags, 0)
	if err != nil {
		return nil, err
	}
	directory := os.NewFile(uintptr(dir), "physical End worker spool")
	opened := false
	defer func() {
		if !opened {
			directory.Close()
		}
	}()
	var info unix.Stat_t
	if unix.Fstat(dir, &info) != nil || info.Uid != physicalEndWorkerUID || info.Gid != stationWitnessInputGroup {
		return nil, errors.New("physical End spool directory is invalid")
	}
	mode := info.Mode & 07777
	// mkdir under the setgid root can leave an otherwise private 02700
	// directory if the previous process died before clearing the inherited bit.
	if created || (recoverCreation && mode == 02700) {
		if unix.Fchmod(dir, 0700) != nil || unix.Fsync(root) != nil {
			return nil, errors.New("physical End spool directory is invalid")
		}
	} else if mode != 0700 {
		return nil, errors.New("physical End spool directory is invalid")
	}
	fd, err := unix.Openat(dir, ".writer.lock", unix.O_RDWR|unix.O_CREAT|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	lock := os.NewFile(uintptr(fd), "physical End worker lock")
	if unix.Fstat(fd, &info) != nil || info.Uid != physicalEndWorkerUID || info.Gid != stationWitnessInputGroup ||
		info.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0600 || info.Nlink != 1 || info.Size != 0 ||
		unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB) != nil ||
		!terminalCustodyNameAbsent(dir, physicalEndClaimMarker) || !terminalCustodyNameAbsent(dir, physicalEndSpentMarker) {
		lock.Close()
		return nil, errors.New("physical End spool is locked or already spent")
	}
	opened = true
	return &physicalEndSpool{dir: directory, lock: lock}, nil
}

func (spool *physicalEndSpool) close() {
	spool.lock.Close()
	spool.dir.Close()
}

func (spool *physicalEndSpool) spend(name string, body []byte) error {
	if err := saveRecipientAdmissionEvidenceFile(int(spool.dir.Fd()), name, 0400, body); err != nil {
		return err
	}
	return spool.dir.Sync()
}
