package main

import (
	"context"
	"net/http"
	"os"
	rec "projectpoutinev2/internal/recordingevidence"
	"testing"
)

func TestRecordingFileReplacement(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := nativeRecorder{root: root}
	const name = "sample-in.PCMU"
	r.names[0] = name
	f, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0660)
	if err != nil {
		t.Fatal(err)
	}
	r.files[0], err = f.Stat()
	if err != nil || f.Close() != nil || root.Rename(name, "old") != nil || root.WriteFile(name, []byte("foreign"), 0660) != nil {
		t.Fatal("fixture")
	}
	if r.audio(0) != nil {
		t.Fatal("replacement read")
	}
	check, err := root.OpenRoot(".")
	if err != nil {
		t.Fatal(err)
	}
	defer check.Close()
	r.discard()
	if _, err = check.Stat(name); err != nil {
		t.Fatal("replacement removed")
	}
}
func TestRecordingRejectsUnknownIdentity(t *testing.T) {
	if _, ok := recordingExchange(context.Background(), &http.Client{}, rec.NativeReport{}); ok {
		t.Fatal("empty native identity")
	}
}

func TestOtherBridgeCannotInterruptCapture(t *testing.T) {
	_, command, _ := endFixture(t)
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	r := nativeRecorder{root: root, report: rec.NativeReport{Attempt: testLeg(8)}}
	done, ok := r.beforeChange(context.Background(), nil, "", command.BridgeCommand)
	done()
	if !ok || r.root != root {
		t.Fatal("another call ended recording")
	}
}
