//go:build !linux

package main

import (
	"context"
	"errors"
	"io"
)

func runStationPhysicalPickupProject(context.Context, io.Writer) error {
	return errors.New("physical callback pickup projection requires Linux")
}
