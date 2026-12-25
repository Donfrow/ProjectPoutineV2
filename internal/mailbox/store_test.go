package mailbox

import (
	"crypto/x509"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestUncertainDirectorySyncFencesWriterUntilReopen(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Tenant: "test", Mailbox: "mail", Address: "a@example.invalid", User: "user", Password: "password",
		Assigned: func(_, _ string) bool { return true }, Roots: x509.NewCertPool(), Baseline: time.Now()}
	s, err := Open(dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	x := s.copy()
	x.Cursor = 42
	calls := 0
	err = s.commitWithSync(x, func(path string) error {
		calls++
		var visible snapshot
		b, err := os.ReadFile(filepath.Join(dir, "mail.json"))
		if path != dir || err != nil || json.Unmarshal(b, &visible) != nil || visible.Cursor != 42 {
			t.Fatal("directory sync must follow rename in the mailbox directory")
		}
		return os.ErrPermission
	})
	if calls != 1 || err != Denied || s.state.Cursor != 0 || s.commit(s.state) != Denied {
		t.Fatal("uncertain rename was acknowledged or overwritten")
	}
	if s.enter(t.Context()) == nil {
		s.leave()
		t.Fatal("fenced writer still admits work")
	}
	if _, err := Open(dir, cfg); err != Busy {
		t.Fatal("writer lease released prematurely")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := Open(dir, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if other.state.Cursor != 42 || other.commit(other.state) != nil {
		t.Fatal("replacement did not recover visible state")
	}
}
