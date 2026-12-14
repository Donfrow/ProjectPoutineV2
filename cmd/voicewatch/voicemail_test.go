package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestVoicemailScratchKeepsExclusiveFileIdentity(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	op := testLeg(6)
	file, err := createCapture(root, op)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := createCapture(root, op); err == nil {
		t.Fatal("an existing capture was opened for a second write")
	}
	name := op + ".PCMU"
	if err := os.Rename(filepath.Join(dir, name), filepath.Join(dir, "prior")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte("replacement"), 0o660); err != nil {
		t.Fatal(err)
	}
	if _, err := loadCapture(root, op, file); err == nil {
		t.Fatal("replacement file accepted as original native capture")
	}
	if err := removeCapture(root, op, file); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Lstat(name); err != nil {
		t.Fatal("untracked replacement file was removed")
	}
}

func TestVoicemailStartupRemovesOnlyCanonicalRegularCaptures(t *testing.T) {
	dir := t.TempDir()
	recorded := testLeg(6) + ".PCMU"
	directory := testLeg(7) + ".PCMU"
	for _, name := range []string{recorded, "keep.PCMU", testLeg(9) + ".wav"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("untouched metadata"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, directory), 0o700); err != nil {
		t.Fatal(err)
	}
	linked := testLeg(8) + ".PCMU"
	symlinkCreated := os.Symlink("keep.PCMU", filepath.Join(dir, linked)) == nil
	if err := clearPastCaptures(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dir, recorded)); !os.IsNotExist(err) {
		t.Fatal("past exact regular capture was not removed")
	}
	retained := []string{"keep.PCMU", testLeg(9) + ".wav", directory}
	if symlinkCreated {
		retained = append(retained, linked)
	}
	for _, name := range retained {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Fatal("cleanup crossed its recording file boundary")
		}
	}
}

func TestVoicemailRequiresExactNativeStartAndStopBeforeUpload(t *testing.T) {
	spool, end, now := endFixture(t)
	park := observationEvent{Kind: "park", At: now, CoreID: end.Core, LegID: end.Caller}
	if err := spool.observe(park, now); err != nil {
		t.Fatal(err)
	}
	command := voicewire.WorkflowCommand{Operation: testLeg(6), Observation: end.Observation, Core: end.Core,
		Caller: end.Caller, Kind: "voicemail", Deadline: now.Add(4 * time.Second)}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := spool.dispatchWorkflow(command, now, func() error {
		info, err := createCapture(root, command.Operation)
		if err == nil {
			spool.captureFiles = map[string]os.FileInfo{command.Operation: info}
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	native := observationEvent{Kind: "voicemail_stop", At: now.Add(2 * time.Second), CoreID: end.Core,
		LegID: end.Caller, WorkflowMarker: command.Operation}
	if err := spool.observe(native, now); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ready := spool.nextVoicemail(now); ready {
		t.Fatal("a native stop without start offered an upload")
	}
	start := native
	start.Kind, start.At = "voicemail_start", now.Add(100*time.Millisecond)
	if err := spool.observe(start, now); err != nil {
		t.Fatal(err)
	}
	wrong := native
	wrong.WorkflowMarker = testLeg(7)
	if err := spool.observe(wrong, now); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ready := spool.nextVoicemail(now); ready {
		t.Fatal("mismatched operation offered a capture")
	}
	if err := spool.observe(native, now); err != nil {
		t.Fatal(err)
	}
	if d, binding, _, ready := spool.nextVoicemail(now); !ready || d.Command.Operation != command.Operation ||
		!d.CaptureStop.Equal(native.At) || binding != spool.state.Active.Binding {
		t.Fatal("exact native start and stop did not produce bounded upload identity")
	}
}
