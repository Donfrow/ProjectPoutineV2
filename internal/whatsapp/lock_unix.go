//go:build linux || darwin

package whatsapp

import (
	"os"
	"syscall"
)

func lock(f *os.File) bool { return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) == nil }
