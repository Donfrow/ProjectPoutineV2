package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestReadStationEligibilityDigestFromInheritedPipe(t *testing.T) {
	newPipe := func(t *testing.T) (*os.File, *os.File) {
		t.Helper()
		var fds [2]int
		if err := unix.Pipe2(fds[:], unix.O_CLOEXEC); err != nil {
			t.Fatal(err)
		}
		reader := os.NewFile(uintptr(fds[0]), "blocking stdin")
		writer := os.NewFile(uintptr(fds[1]), "writer")
		t.Cleanup(func() { reader.Close() })
		t.Cleanup(func() { writer.Close() })
		return reader, writer
	}
	t.Run("exact LF and EOF", func(t *testing.T) {
		reader, writer := newPipe(t)
		want := strings.Repeat("a", 64)
		if _, err := writer.WriteString(want + "\n"); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if got, err := readStationEligibilityDigest(ctx, reader); err != nil || got != want {
			t.Fatalf("could not read exact protected digest through inherited stdin: %v", err)
		}
	})
	t.Run("missing EOF times out", func(t *testing.T) {
		reader, writer := newPipe(t)
		if _, err := writer.WriteString(strings.Repeat("a", 64)); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if _, err := readStationEligibilityDigest(ctx, reader); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("input without EOF got %v", err)
		}
	})
}
