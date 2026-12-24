//go:build !linux

package main

import "errors"

func loadWorkerInputs(_ bool) (string, string, error) {
	return "", "", errors.New("callback deferral worker requires Linux read-only mounts")
}
