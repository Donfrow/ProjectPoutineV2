//go:build !linux

package main

import (
	"context"
	"errors"
	"projectpoutinev2/internal/callbacknative"
	"time"
)

func startPrivateRecipient(lifetime, setup context.Context, d callbacknative.Dispatch, admit, report func(string) bool, end func(), committed <-chan struct{}, proof func(context.Context) (time.Time, error)) (context.CancelFunc, error) {
	return nil, errors.New("private recipient requires Linux kernel timestamps")
}
