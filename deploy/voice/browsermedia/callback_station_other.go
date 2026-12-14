//go:build !linux

package main

import (
	"context"
	"errors"
)

func runCallbackStation(context.Context) error {
	return errors.New("protected callback browser media requires Linux")
}
