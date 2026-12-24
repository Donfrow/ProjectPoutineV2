//go:build linux

package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIValidation(t *testing.T) {
	private := filepath.Join(t.TempDir(), "private-tenant")
	valid := strings.Repeat("a", 64)
	for _, tc := range []struct {
		op, checkpoint string
		size, code     int
	}{
		{"other", valid, 32, 2},
		{"backup", strings.ToUpper(valid), 32, 2},
		{"restore", valid[:63], 32, 2},
		{"backup", valid, 31, 2},
		{"restore", valid, 33, 2},
		{"backup", valid, 32, 1},
		{"restore", valid, 32, 1},
	} {
		var diagnostics bytes.Buffer
		key := strings.Repeat("!", tc.size)
		got := run([]string{tc.op, private, private, tc.checkpoint}, strings.NewReader(key), &diagnostics)
		if got != tc.code || diagnostics.Len() == 0 || strings.Contains(diagnostics.String(), key) || strings.Contains(diagnostics.String(), "private-tenant") {
			t.Errorf("unexpected result for %s with %d bytes: status %d", tc.op, tc.size, got)
		}
	}
}
