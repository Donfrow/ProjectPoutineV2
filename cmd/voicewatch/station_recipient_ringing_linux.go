package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"projectpoutinev2/internal/stationrelay"
)

func runPhysicalRecipientRingingReader(ctx context.Context, out io.Writer) error {
	if os.Getenv(stationExecutorRingingEnv) != "1" {
		return errors.New("recipient ringing reader is not enabled")
	}
	var scope stationrelay.RecipientAdmissionScope
	err := stationrelay.ReadAndRingRecipientAdmission(ctx, func() {
		fmt.Fprintln(out, "STATION_RECIPIENT_RINGING_READER_LISTENING")
	}, func(ctx context.Context) (stationrelay.RecipientAdmissionScope, error) {
		var err error
		scope, err = awaitPhysicalRecipientParkScope(ctx)
		return scope, err
	})
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "STATION_RECIPIENT_RINGING_TRANSACTION_CLOSED %s %s\n", scope.Attempt, scope.Recipient)
	return err
}
