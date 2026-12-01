//go:build !linux

package main

import (
	"errors"
	"os"
)

func acquireObservationWriter(string) (*os.File, error) {
	return nil, errors.New("voice observation runtime requires Linux writer locking")
}

func hasObservationWriter(string) bool { return false }

// Journal transition and serialization tests can run off Linux. The watcher
// process is Linux-only, where every committed replacement also syncs its directory.
func syncObservationDirectory(string) error { return nil }
