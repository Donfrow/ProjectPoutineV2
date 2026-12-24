package statebackup

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const id = "00000000-0000-4000-8000-000000000001"

var checkpoint = strings.Repeat("a", 64)
var key = bytes.Repeat([]byte{5}, 32)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func reject(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("unexpected success")
	}
}
func setup(t *testing.T) (string, string, string) {
	dir := t.TempDir()
	root := filepath.Join(dir, "volume")
	group := filepath.Join(root, id)
	must(t, os.MkdirAll(group, 0700))
	for file, value := range map[string]string{"binding.sha256": checkpoint, "owner": "", "mail.json": `{"message":"sensitive fixture"}`} {
		must(t, os.WriteFile(filepath.Join(group, file), []byte(value), 0600))
	}
	return root, dir + "/archive", dir + "/restored"
}

func TestArchive(t *testing.T) {
	root, path, target := setup(t)
	must(t, Backup(root, path, checkpoint, key))
	must(t, Backup(root, path+"2", checkpoint, key))
	data, err := os.ReadFile(path)
	must(t, err)
	other, err := os.ReadFile(path + "2")
	must(t, err)
	if bytes.Equal(data, other) || bytes.Contains(data, []byte("sensitive fixture")) {
		t.Fatal("archive lacks confidentiality or freshness")
	}
	reject(t, Restore(path, target, checkpoint, make([]byte, 32)))
	reject(t, Restore(path, target, strings.Repeat("b", 64), key))
	data[13] ^= 1
	must(t, os.WriteFile(path, data, 0600))
	reject(t, Restore(path, target, checkpoint, key))
	must(t, os.Truncate(path, 10))
	reject(t, Restore(path, target, checkpoint, key))
	must(t, os.Truncate(path, maxArchive+1))
	reject(t, Restore(path, target, checkpoint, key))
	must(t, Restore(path+"2", target, checkpoint, key))
	got, err := os.ReadFile(target + "/" + id + "/mail.json")
	must(t, err)
	if string(got) != `{"message":"sensitive fixture"}` {
		t.Fatal("restored content mismatch")
	}
}

func TestInventory(t *testing.T) {
	root, path, _ := setup(t)
	reject(t, Backup(t.TempDir(), path, checkpoint, key))
	reject(t, Backup(root+"/.", path, checkpoint, key))
	try := func() { t.Helper(); reject(t, Backup(root, path, checkpoint, key)) }
	lease, err := Lock(root)
	must(t, err)
	try()
	must(t, lease.Close())
	reject(t, Backup(root, root+"/bad", checkpoint, key))
	dir := root + "/" + id + "/"
	var held []*os.File
	_, err = read(dir+"owner", 0, &held)
	must(t, err)
	try()
	must(t, held[0].Close())
	for _, name := range []string{"../bad", "other", "agent-tools/../bad", "agent-tools/mail.json"} {
		reject(t, validate([]entry{{"agent-tools/interactiontools.lock", nil}, {name, []byte("{}")}}))
	}
	reject(t, validate([]entry{{"agent-tools/interactiontools.lock", nil}, {"agent-tools/interactiontools.lock", nil}}))
	must(t, os.Symlink(dir+"mail.json", dir+"link"))
	try()
	must(t, os.Remove(dir+"link"))
	must(t, os.Link(dir+"mail.json", path+"link"))
	try()
	must(t, os.Remove(path+"link"))
	must(t, os.WriteFile(root+"/config.json", []byte("{}"), 0600))
	try()
	must(t, os.Remove(root+"/config.json"))
	must(t, os.Truncate(dir+"mail.json", maxData+1))
	try()
	must(t, os.Remove(dir+"mail.json"))
	must(t, os.Remove(dir+"owner"))
	try()
	must(t, os.WriteFile(dir+checkpoint+".json.lock", nil, 0600))
	must(t, Backup(root, path, checkpoint, key))
}

func TestPublication(t *testing.T) {
	root, path, target := setup(t)
	must(t, Backup(root, path, checkpoint, key))
	reject(t, Backup(root, path, checkpoint, key))
	must(t, os.Mkdir(target, 0700))
	reject(t, Restore(path, target, checkpoint, key))
	entries, err := os.ReadDir(target)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("existing target modified")
	}
	must(t, os.Remove(target))
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- Restore(path, target, checkpoint, key) }()
	}
	if (<-done == nil) == (<-done == nil) {
		t.Fatal("expected exactly one winner")
	}
	entries, err = os.ReadDir(filepath.Dir(path))
	must(t, err)
	if len(entries) != 3 {
		t.Fatal("leaked staging files")
	}
}
