//go:build linux

package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

const observationLockName = ".writer.lock"

func acquireObservationWriter(dir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dir, observationLockName), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, errors.New("voice observer writer lock is unavailable")
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.New("voice observer could not acquire the exclusive writer lock")
	}
	return lock, nil
}

func hasObservationWriter(dir string) bool {
	lock, err := os.OpenFile(filepath.Join(dir, observationLockName), os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return false
	}
	defer lock.Close()
	return errors.Is(syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

func syncObservationDirectory(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
