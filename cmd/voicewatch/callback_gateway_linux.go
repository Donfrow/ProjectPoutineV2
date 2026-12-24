//go:build linux

package main

import (
	"context"
	"projectpoutinev2/internal/callbacknative"
	"projectpoutinev2/internal/stationrelay"
	"time"
)

func startPrivateRecipient(lifetime, setup context.Context, d callbacknative.Dispatch, admit, report func(string) bool, end func(), committed <-chan struct{}, proof func(context.Context) (time.Time, error)) (context.CancelFunc, error) {
	return stationrelay.StartPrivateRecipientWithCustody(lifetime, setup, d, admit, report, end, committed, proof)
}
