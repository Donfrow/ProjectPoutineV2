//go:build !linux

package main

import (
	"context"
	"errors"
)

func runCallbackStation(context.Context) error {
	return errors.New("protected callback browser media requires Linux")
}
func runPrivateStation(ctx context.Context) error { return runCallbackStation(ctx) }
