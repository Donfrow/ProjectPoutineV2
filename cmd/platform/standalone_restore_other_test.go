//go:build !linux

package main

import "testing"

// Non-Linux fixtures cover only the original restart path.
func restoreStandaloneState(t *testing.T, _, source string, _ jointFixture) string { return source }
