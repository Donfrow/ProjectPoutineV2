// Package statebackup handles offline, operator-coordinated connector volumes.
// The root and its ancestors must be private to the cooperating operator and
// Platform. This is not a snapshot of PostgreSQL or a live filesystem.
package statebackup

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

const (
	maxFiles   = 4096
	maxData    = 32 << 20
	maxArchive = 48 << 20
	format     = "ppv2-standalone-v1/"
)

var (
	invalid   = errors.New("invalid standalone state or checkpoint")
	digest    = regexp.MustCompile("^[0-9a-f]{64}$")
	connector = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
)

type entry struct {
	Path string
	Data []byte
}

// Lock fences creation of new stores as well as writes to existing stores.
func Lock(root string) (*os.File, error) {
	f, err := os.OpenFile(root, unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func read(name string, limit int, leases *[]*os.File) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Sys().(*syscall.Stat_t).Nlink != 1 || info.Size() > int64(limit) {
		return nil, invalid
	}
	f, err := os.OpenFile(name, unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	if leases != nil {
		if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			f.Close()
			return nil, err
		}
		*leases = append(*leases, f)
	} else {
		defer f.Close()
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || int64(len(data)) != info.Size() {
		return nil, invalid
	}
	return data, nil
}

func isLease(name string) bool { return name == "owner" || strings.HasSuffix(name, ".lock") }

// A zero-byte lease records the expected store type even for an empty inbox.
// The restored file is a new inode and carries no live lock.
func validate(files []entry) error {
	// An empty directory may indicate a missing volume mount. An empty
	// configured inbox still has its binding marker and owner lease.
	if len(files) > maxFiles || len(files) == 0 {
		return invalid
	}
	groups := map[string]map[string]bool{}
	remaining := maxData
	for _, file := range files {
		dir, name, ok := strings.Cut(file.Path, "/")
		if !ok || (dir != "agent-tools" && !connector.MatchString(dir)) {
			return invalid
		}
		if groups[dir] == nil {
			groups[dir] = map[string]bool{}
		}
		names := groups[dir]
		remaining -= len(file.Data)
		if remaining < 0 || names[name] {
			return invalid
		}
		names[name] = true
		switch {
		case name == "binding.sha256":
			if dir == "agent-tools" || !digest.Match(file.Data) {
				return invalid
			}
		case isLease(name):
			if len(file.Data) != 0 {
				return invalid
			}
			if dir == "agent-tools" {
				if name != "interactiontools.lock" {
					return invalid
				}
			} else if name != "owner" && !(strings.HasSuffix(name, ".json.lock") && digest.MatchString(strings.TrimSuffix(name, ".json.lock"))) {
				return invalid
			}
		default:
			if name == "mail.json" {
				if dir == "agent-tools" {
					return invalid
				}
			} else if !strings.HasSuffix(name, ".json") || !digest.MatchString(strings.TrimSuffix(name, ".json")) {
				return invalid
			}
			if len(file.Data) == 0 || file.Data[0] != '{' || !json.Valid(file.Data) {
				return invalid
			}
		}
	}
	for dir, names := range groups {
		if dir == "agent-tools" {
			if !names["interactiontools.lock"] {
				return invalid
			}
			continue
		}
		if !names["binding.sha256"] || len(names) < 2 || len(names) > 3 {
			return invalid
		}
		locks := 0
		for name := range names {
			if isLease(name) {
				locks++
			}
			if name == "mail.json" && !names["owner"] || name != "mail.json" && strings.HasSuffix(name, ".json") && !names[name+".lock"] {
				return invalid
			}
		}
		if locks != 1 {
			return invalid
		}
	}
	return nil
}

func inventory(root string) ([]entry, error) {
	var leases []*os.File
	defer func() {
		for _, f := range leases {
			f.Close()
		}
	}()
	files := []entry{}
	remaining := maxData
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	groups, err := dir.ReadDir(maxFiles + 1)
	if err != nil && err != io.EOF || len(groups) > maxFiles {
		return nil, invalid
	}
	for _, group := range groups {
		if !group.IsDir() || (group.Name() != "agent-tools" && !connector.MatchString(group.Name())) {
			return nil, invalid
		}
		sub, err := os.Open(filepath.Join(root, group.Name()))
		if err != nil {
			return nil, err
		}
		children, err := sub.ReadDir(maxFiles - len(files) + 1)
		sub.Close()
		if err != nil || len(children) == 0 || len(children)+len(files) > maxFiles {
			return nil, invalid
		}
		for _, child := range children {
			path := filepath.Join(group.Name(), child.Name())
			var held *[]*os.File
			if isLease(child.Name()) {
				held = &leases
			}
			data, err := read(filepath.Join(root, path), remaining, held)
			if err != nil {
				return nil, err
			}
			remaining -= len(data)
			files = append(files, entry{path, data})
		}
	}
	return files, validate(files)
}

func codec(checkpoint string, key []byte) (cipher.AEAD, error) {
	if !digest.MatchString(checkpoint) || len(key) != 32 {
		return nil, invalid
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func Backup(root, archive, checkpoint string, key []byte) error {
	if filepath.Clean(root) != root || filepath.Clean(archive) != archive {
		return invalid
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	archive, err = filepath.Abs(archive)
	if err != nil {
		return err
	}
	a, err := codec(checkpoint, key)
	if err != nil {
		return err
	}
	lease, err := Lock(root)
	if err != nil {
		return err
	}
	defer lease.Close()
	source, err := filepath.EvalSymlinks(root)
	if err != nil {
		return err
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(archive))
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(source, parent)
	if err != nil || !(rel == ".." || strings.HasPrefix(rel, "../")) {
		return invalid
	}
	files, err := inventory(root)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(files)
	if err != nil || len(raw)+a.Overhead() > maxArchive {
		return invalid
	}
	encrypted := a.Seal(nil, nil, raw, []byte(format+checkpoint))
	f, err := os.CreateTemp(parent, ".ppv2-archive-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = write(f, encrypted); err != nil {
		return err
	}
	return publish(f.Name(), archive)
}

func write(f *os.File, data []byte) error {
	_, err := f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

func publish(from, to string) error {
	if err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return syncDir(filepath.Dir(to))
}

func Restore(archive, target, checkpoint string, key []byte) error {
	if filepath.Clean(archive) != archive || filepath.Clean(target) != target {
		return invalid
	}
	a, err := codec(checkpoint, key)
	if err != nil {
		return err
	}
	sealed, err := read(archive, maxArchive, nil)
	if err != nil {
		return err
	}
	raw, err := a.Open(nil, nil, sealed, []byte(format+checkpoint))
	if err != nil {
		return invalid
	}
	var files []entry
	if json.Unmarshal(raw, &files) != nil || validate(files) != nil {
		return invalid
	}
	canonical, err := json.Marshal(files)
	if err != nil || !bytes.Equal(raw, canonical) {
		return invalid
	}
	stage, err := os.MkdirTemp(filepath.Dir(target), ".ppv2-restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	dirs := map[string]bool{}
	for _, file := range files {
		path := filepath.Join(stage, file.Path)
		dir := filepath.Dir(path)
		if !dirs[dir] {
			if err = os.Mkdir(dir, 0700); err != nil {
				return err
			}
			dirs[dir] = true
		}
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		if err = write(f, file.Data); err != nil {
			return err
		}
	}
	for dir := range dirs {
		if err = syncDir(dir); err != nil {
			return err
		}
	}
	if err = syncDir(stage); err != nil {
		return err
	}
	return publish(stage, target)
}
