package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	rec "projectpoutinev2/internal/recordingevidence"
)

func vaultClock() time.Time { return time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC) }

// The deletion ledger's recording-2 maps to a fixed synthetic version and segment.
func vaultRecording(n int) (rec.Request, rec.Facts, []byte, string) {
	id := func(i int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", i) }
	now := vaultClock()
	s := rec.Scope{TenantID: id(1), TaskID: id(10 + n), LegID: id(20 + n), SegmentID: id(30 + n), MediaVersionID: id(40 + n)}
	w := rec.Window{NotBefore: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}
	o := rec.Observation{CheckedAt: now, ValidUntil: now.Add(time.Second)}
	f := rec.Facts{
		Session:    rec.Session{TenantID: s.TenantID, UserID: id(2), ID: id(3), Role: rec.Quality, UserActive: true, Window: w, Observation: o},
		Segment:    rec.Segment{Scope: s, OriginalQueueID: id(4), AgentID: id(5), AcceptedSessionID: id(6), AcceptanceID: id(50 + n), AcceptedAt: now.Add(-3 * time.Minute), StartedAt: now.Add(-2 * time.Minute), EndedAt: now.Add(-time.Minute)},
		Consent:    rec.Consent{Scope: s, Synthetic: true, Granted: true, GrantedAt: now.Add(-3 * time.Minute), Observation: o},
		QueueGrant: rec.QueueGrant{TenantID: s.TenantID, UserID: id(2), QueueID: id(4), Role: rec.Quality, Window: w, Observation: o},
		Listen:     rec.ListenGrant{TenantID: s.TenantID, UserID: id(2), Allowed: true, Window: w, Observation: o},
	}
	raw, _ := json.Marshal(s)
	return rec.Request{Scope: s, SessionID: f.Session.ID}, f, bytes.Repeat([]byte{0xff, byte(n)}, 4000), fmt.Sprintf("%x.json", sha256.Sum256(raw))
}

func vaultOwner(t *testing.T, dir string) *rec.Owner {
	t.Helper()
	owner, err := rec.NewOwner(dir, vaultClock)
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func vaultMedia(t *testing.T) map[string][]byte {
	dir := t.TempDir()
	owner := vaultOwner(t, dir)
	defer owner.Close()
	files := make(map[string][]byte)
	for n := 1; n <= 2; n++ {
		req, f, audio, name := vaultRecording(n)
		if err := owner.Register(f.Segment, f.Consent, vaultClock().Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if err := owner.Finalize(req.Scope, audio); err != nil {
			t.Fatal(err)
		}
		owner.SetAccess(f)
		if got, err := owner.Play(req); err != nil || !bytes.Equal(got, audio) {
			t.Fatal("source recording unavailable")
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		files[name] = raw
	}
	return files
}

func verifyVaultMedia(t *testing.T, files map[string][]byte) {
	dir := t.TempDir()
	if len(files) != 2 {
		t.Fatal("recording inventory size")
	}
	// Derive paths locally. Never write an archive-supplied filename.
	for name, expected := range vaultMedia(t) {
		if !bytes.Equal(files[name], expected) {
			t.Fatal("recording or audit changed")
		}
		if err := os.WriteFile(filepath.Join(dir, name), files[name], 0600); err != nil {
			t.Fatal(err)
		}
	}
	deleted, _, _, _ := vaultRecording(2)
	for i := 0; i < 2; i++ {
		owner := vaultOwner(t, dir)
		if err := owner.Purge(deleted.Scope); err != nil {
			t.Fatal(err)
		}
		owner.Close()
	}
	owner := vaultOwner(t, dir)
	defer owner.Close()
	for n := 1; n <= 2; n++ {
		req, f, audio, name := vaultRecording(n)
		deny := func() {
			if got, err := owner.Play(req); got != nil || err != rec.ErrUnavailable {
				t.Fatal("unexpected recording access")
			}
		}
		deny()
		f.Session.ID = "00000000-0000-4000-8000-000000000099"
		req.SessionID = f.Session.ID
		owner.SetAccess(f)
		if n == 2 {
			deny()
		} else if got, err := owner.Play(req); err != nil || !bytes.Equal(got, audio) {
			t.Fatal("retained recording mismatch")
		}
		var stored struct {
			Audio   []byte
			Media   rec.Media
			Listens []rec.AuditIdentity
		}
		raw, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || json.Unmarshal(raw, &stored) != nil || len(stored.Listens) != 3-n {
			t.Fatal("recording audit count")
		}
		if stored.Media.Tombstoned != (n == 2) || (n == 2 && (len(stored.Audio) != 0 || stored.Media.PurgedAt.IsZero())) {
			t.Fatal("purge not durable")
		}
		for i, a := range stored.Listens {
			session := "00000000-0000-4000-8000-000000000003"
			if i == 1 {
				session = req.SessionID
			}
			if a.Scope != req.Scope || a.SessionID != session || a.UserID != f.Session.UserID || a.Role != rec.Quality || a.OriginalQueueID != f.Segment.OriginalQueueID || !a.At.Equal(vaultClock()) {
				t.Fatal("recording audit identity")
			}
		}
	}
}

func TestVaultMediaReplay(t *testing.T) { verifyVaultMedia(t, vaultMedia(t)) }
