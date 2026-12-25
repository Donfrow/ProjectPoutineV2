package whatsapp

import (
	"golang.org/x/sys/windows"
	"os"
)

func lock(f *os.File) bool {
	return windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{}) == nil
}

// Windows fixtures sync the file. The Linux deployment syncs its parent too.
func syncParent(string) error { return nil }
