//go:build linux && timedivrqa

package main

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestInstalledLocalCallbackIntake(t *testing.T) {
	if os.Getenv("V2_CALLBACK332_SYNTHETIC_INTAKE") != "1" {
		t.Skip("requires the scoped installed V2 synthetic acceptance route")
	}
	password := os.Getenv("ESL_PASSWORD")
	if !eslValidPassword(password) {
		t.Fatal("installed loopback ESL identity is unavailable")
	}
	ctx, stop := context.WithTimeout(context.Background(), 14*time.Second)
	defer stop()
	events := timedIVREvents(t, ctx, password)
	call := startTimedIVRCall(t, ctx, events, "callback", time.Time{})
	defer call.close()
	menu := call.awaitMenu(t, ctx, password, "")

	reply := make(chan timedIVRDigit, 1)
	select {
	case call.digitRequests <- reply:
	case <-ctx.Done():
		t.Fatal("callback caller could not send RTP digits")
	}
	select {
	case digit := <-reply:
		if digit.count != 7 {
			t.Fatal("callback caller sent an incomplete digit")
		}
	case <-ctx.Done():
		t.Fatal("callback caller did not finish sending the digit")
	}
	digit := call.awaitNative(t, ctx, events, "DTMF", "callback")
	if digit.fields["DTMF-Source"] != "RTP" || digit.fields["DTMF-Category"] != "chosen" ||
		digit.fields[workflowMarkerHeader] != menu {
		t.Fatal("the exact native callback menu did not consume the caller's RTP digit")
	}
	terminal := call.awaitNative(t, ctx, events, "CHANNEL_HANGUP_COMPLETE", "callback")
	if terminal.seq <= digit.seq || terminal.fields["Hangup-Cause"] != "NORMAL_CLEARING" {
		t.Fatal("the switch did not release the original callback caller after the digit")
	}
	fmt.Printf("CALLBACK332_INTAKE %s %s %s\n", call.park.fields["Core-UUID"], call.park.fields["Unique-ID"], menu)
}
