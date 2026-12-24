//go:build linux

// Command statebackup moves offline V2 connector and Agent state.
package main

import (
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strings"

	"projectpoutinev2/internal/statebackup"
)

func run(args []string, input io.Reader, diagnostics io.Writer) int {
	if len(args) != 4 || (args[0] != "backup" && args[0] != "restore") {
		fmt.Fprintln(diagnostics, "usage: statebackup backup ROOT ARCHIVE CHECKPOINT | statebackup restore ARCHIVE TARGET CHECKPOINT")
		fmt.Fprintln(diagnostics, "Supply exactly 32 raw key bytes on stdin and close the stream.")
		return 2
	}
	checkpoint := args[3]
	if _, err := hex.DecodeString(checkpoint); err != nil || len(checkpoint) != 64 || strings.ToLower(checkpoint) != checkpoint {
		fmt.Fprintln(diagnostics, "Checkpoint must be 64 lowercase hexadecimal characters.")
		return 2
	}
	var key [33]byte
	defer clear(key[:])
	if n, err := io.ReadFull(input, key[:]); n != 32 || err != io.ErrUnexpectedEOF {
		fmt.Fprintln(diagnostics, "Expected exactly 32 raw key bytes on stdin.")
		return 2
	}
	op := statebackup.Backup
	if args[0] == "restore" {
		op = statebackup.Restore
	}
	if err := op(args[1], args[2], checkpoint, key[:32]); err != nil {
		fmt.Fprintln(diagnostics, args[0], "failed. Check offline state, permissions, checkpoint, key and destination.")
		return 1
	}
	return 0
}

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stderr))
}
