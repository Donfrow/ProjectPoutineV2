package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"projectpoutinev2/internal/statebackup"
)

func TestOfflineRootLease(t *testing.T) {
	root := t.TempDir()
	config := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(config, []byte(`{"version":1,"bindings":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	app := &application{}
	if err := app.loadConnectors(config, root); err != nil {
		t.Fatal(err)
	}
	if lock, err := statebackup.Lock(root); err == nil {
		lock.Close()
		t.Fatal("running Platform allowed backup lease")
	}
	app.closeConnectors()
	lock, err := statebackup.Lock(root)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if app.loadConnectors(config, root) == nil {
		app.closeConnectors()
		t.Fatal("Platform started while backup held root")
	}
}

// The disposable database remains at the same point while workers are closed.
// Reopen only the newly restored tree, never the original connector volume.
func restoreStandaloneState(t *testing.T, parent, source string, j jointFixture) string {
	t.Helper()
	dir, err := os.MkdirTemp(parent, "checkpoint-")
	if err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	rand.Read(key)
	sum := sha256.Sum256([]byte(dir))
	checkpoint := hex.EncodeToString(sum[:])
	archive := filepath.Join(dir, "archive")
	target := filepath.Join(dir, "restored")
	joint := os.Getenv("V2_JOINT_DR") == "1"
	if joint {
		rand.Read(sum[:])
		checkpoint = hex.EncodeToString(sum[:])
		j.capture(t, source, archive, checkpoint, key)
	} else {
		if err := statebackup.Backup(source, archive, checkpoint, key); err != nil {
			t.Fatal("backup", err)
		}
	}
	if err := statebackup.Restore(archive, target, checkpoint, key); err != nil {
		t.Fatal("restore", err)
	}
	// Compare before any replay can recreate a lost transcript from the
	// webhook body and make SQL deduplication look like a complete restore.
	var paths []string
	if err := fs.WalkDir(os.DirFS(source), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			paths = append(paths, path)
			before, err := os.ReadFile(filepath.Join(source, path))
			if err != nil {
				return err
			}
			after, err := os.ReadFile(filepath.Join(target, path))
			if err != nil {
				return err
			}
			if sha256.Sum256(before) != sha256.Sum256(after) {
				t.Fatal("restored bytes changed before replay")
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := fstest.TestFS(os.DirFS(target), paths...); err != nil {
		t.Fatal(err)
	}
	if joint {
		j.promote(t)
	}
	return target
}
