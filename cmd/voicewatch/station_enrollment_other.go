//go:build !linux

package main

import (
	"context"
	"errors"
	"io"
)

func runStationEnrollment(context.Context, io.Writer) error {
	return errors.New("callback Station enrollment requires Linux")
}

func runPinnedStationEnrollment(ctx context.Context, out io.Writer) error {
	return runStationEnrollment(ctx, out)
}

func runStationOperatorSigner(io.Reader, io.Writer) error {
	return errors.New("callback Station operator signing requires Linux")
}
