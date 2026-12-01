//go:build linux

package main

import "testing"

func TestObserverWriterLockIsExclusive(t *testing.T) {
	dir := t.TempDir()
	lock, err := acquireObservationWriter(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if !hasObservationWriter(dir) {
		t.Fatal("probe missed exclusive writer")
	}
	if duplicate, err := acquireObservationWriter(dir); err == nil {
		duplicate.Close()
		t.Fatal("accepted a second writer")
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if hasObservationWriter(dir) {
		t.Fatal("probe accepted a dead writer")
	}
}
