//go:build linux || darwin

package interactiontools

import (
	"os"
	"syscall"
)

func lock(f *os.File) bool { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil }
