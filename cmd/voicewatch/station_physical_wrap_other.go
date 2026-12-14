//go:build !linux

package main

import (
	"context"
	"errors"
	"io"
)

func runStationPhysicalWrap(context.Context, io.Writer) error {
	return errors.New("physical callback Wrap-up projection requires Linux")
}
