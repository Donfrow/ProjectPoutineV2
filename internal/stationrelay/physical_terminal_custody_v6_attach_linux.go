package stationrelay

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// ContinuePhysicalTerminalCustodyV6 uses the original V5 writer's directory.
// Its duplicated descriptors retain that same open-description flock.
func ContinuePhysicalTerminalCustodyV6(dir, lock *os.File, anchor PhysicalTerminalCustodyV6Anchor,
	trustedPin string) (*PhysicalTerminalCustodyV6Journal, error) {
	now := time.Now()
	digest, err := physicalTerminalV6Digest(anchor)
	if dir == nil || lock == nil || err != nil || digest != anchor.verifiedDigest || !anchor.Valid(trustedPin) ||
		now.Before(anchor.Pickup.ProjectedAt) || !now.Before(anchor.CaptureUntil) {
		return nil, errors.New("physical V6 continuation does not have a current validated anchor")
	}
	dirFD, lockFD := int(dir.Fd()), int(lock.Fd())
	var dirStat, lockStat, namedLock unix.Stat_t
	if unix.Fstat(dirFD, &dirStat) != nil || (dirStat.Mode&(unix.S_IFMT|07777)) != unix.S_IFDIR|0700 ||
		dirStat.Uid != uint32(os.Geteuid()) || unix.Fstat(lockFD, &lockStat) != nil ||
		lockStat.Mode&(unix.S_IFMT|07777) != unix.S_IFREG|0600 || lockStat.Uid != uint32(os.Geteuid()) ||
		lockStat.Nlink != 1 || lockStat.Size != 0 ||
		unix.Fstatat(dirFD, physicalTerminalV6LockName, &namedLock, unix.AT_SYMLINK_NOFOLLOW) != nil ||
		(namedLock.Ino != lockStat.Ino || namedLock.Dev != lockStat.Dev) {
		return nil, errors.New("physical V6 continuation did not inherit the original exact journal lock")
	}
	probe, err := unix.Openat(dirFD, physicalTerminalV6LockName, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	probeErr := unix.Flock(probe, unix.LOCK_EX|unix.LOCK_NB)
	_ = unix.Close(probe)
	if !errors.Is(probeErr, unix.EWOULDBLOCK) || unix.Flock(lockFD, unix.LOCK_EX|unix.LOCK_NB) != nil {
		return nil, errors.New("physical V6 continuation cannot take over a different live writer")
	}
	if !physicalTerminalV6NameAbsent(dirFD, physicalTerminalV6StateName) ||
		!physicalTerminalV6NameAbsent(dirFD, physicalTerminalV6StageName) {
		return nil, errors.New("physical V6 continuation refuses an existing publication")
	}
	clonedDir, err := unix.FcntlInt(dir.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	clonedLock, err := unix.FcntlInt(lock.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		unix.Close(clonedDir)
		return nil, err
	}
	directory := os.NewFile(uintptr(clonedDir), "physical V6 original writer directory")
	journal := &PhysicalTerminalCustodyV6Journal{
		dir: directory, lock: os.NewFile(uintptr(clonedLock), "physical V6 original writer lock"), writer: true,
		trustedPin: trustedPin, cutoff: now.Add(anchor.CaptureUntil.Sub(now)), syncDir: directory.Sync,
	}
	if err := journal.commit(PhysicalTerminalCustodyV6State{Version: 6, Anchor: anchor, AnchorDigest: digest}, true); err != nil {
		journal.Close()
		return nil, err
	}
	if !journal.live(time.Now()) {
		journal.Close()
		return nil, errors.New("physical V6 original anchor publication missed its capture window")
	}
	return journal, nil
}
