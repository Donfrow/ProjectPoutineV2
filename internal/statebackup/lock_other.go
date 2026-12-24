//go:build !linux

package statebackup

import "os"

// Offline volume recovery is shipped only for the Linux runtime.
// Other platforms retain the individual store leases.
func Lock(string) (*os.File, error) { return nil, nil }
