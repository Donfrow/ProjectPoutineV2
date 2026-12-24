package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestNoAnswerSpoolKeepsOriginalReceipt(t *testing.T) {
	path := t.TempDir()
	if err := os.WriteFile(filepath.Join(path, "receipt-interrupted.part"), []byte("incomplete"), 0400); err != nil {
		t.Fatal(err)
	}
	dir, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(dir)
	type receipt struct {
		Attempt string `json:"attempt"`
	}
	original := receipt{Attempt: "original"}
	if err := publishNoAnswerSpool(dir, original); err != nil {
		t.Fatal(err)
	}
	first, err := readNoAnswerSpool(dir)
	if err != nil || !decodeNoAnswerFile(first, new(receipt)) {
		t.Fatalf("could not recover the durable original receipt: %v", err)
	}
	if err := publishNoAnswerSpool(dir, receipt{Attempt: "replacement"}); err == nil {
		t.Fatal("replacement overwrote the durable original receipt")
	}
	replay, err := readNoAnswerSpool(dir)
	if err != nil || !bytes.Equal(first, replay) {
		t.Fatalf("replay changed the original bytes: %v", err)
	}
}
