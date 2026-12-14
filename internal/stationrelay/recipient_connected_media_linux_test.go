package stationrelay

import (
	"bytes"
	"fmt"
	"testing"
	"time"
)

func TestRecipientConnectedMediaFollowsExactOriginalStreamAfterSetup(t *testing.T) {
	setup := time.Now()
	stop := setup.Add(time.Second)
	plan := recipientConnectedMediaPlan{Attempt: "original-attempt", GrantID: "original-grant", SetupUntil: setup.UTC(), ConnectedUntil: stop.UTC()}
	var output bytes.Buffer
	media := recipientConnectedMedia{output: &output, plans: make(chan recipientConnectedMediaWindow, 1)}
	media.plans <- recipientConnectedMediaWindow{plan: plan, setupMono: setup, stopMono: stop}
	var original physicalPickupRTPStream
	const ssrc = 25
	for frame := range physicalPickupMinimumFrames {
		original.observe(uint16(65522+frame), uint32(frame*bridgeMediaSamples), ssrc, setup.Add(time.Duration(frame-14)*20*time.Millisecond))
	}
	media.observe(original, 65534, 12*bridgeMediaSamples, ssrc, setup.Add(-time.Millisecond), setup.Add(time.Millisecond))
	media.observe(original, 65535, 13*bridgeMediaSamples, ssrc, setup.UTC(), setup.Add(time.Millisecond))
	media.observe(original, 0, 14*bridgeMediaSamples, ssrc+1, setup.Add(time.Millisecond), setup.Add(time.Millisecond))
	media.observe(original, 0, 15*bridgeMediaSamples, ssrc, setup.Add(time.Millisecond), setup.Add(time.Millisecond))
	if media.frames != 0 || output.Len() != 0 {
		t.Fatal("pre-setup, wrong SSRC and discontinuous RTP packets counted")
	}
	for frame := range physicalPickupMinimumFrames - 1 {
		stamp := setup.Add(time.Duration(frame+1) * 20 * time.Millisecond)
		media.observe(original, uint16(frame), uint32((14+frame)*bridgeMediaSamples), ssrc, stamp, stamp.Add(time.Millisecond))
		media.observe(original, uint16(frame), uint32((14+frame)*bridgeMediaSamples), ssrc, stamp, stamp.Add(2*time.Millisecond))
	}
	if media.frames != physicalPickupMinimumFrames-1 || output.Len() != 0 {
		t.Fatal("duplicate or incomplete packet series qualified")
	}
	stamp := setup.Add(240 * time.Millisecond)
	expired := media
	expired.observe(original, 11, 25*bridgeMediaSamples, ssrc, stamp, stop)
	if expired.frames != physicalPickupMinimumFrames-1 || output.Len() != 0 {
		t.Fatal("delivery at the connected cutoff qualified")
	}
	media.observe(original, 11, 25*bridgeMediaSamples, ssrc, stamp, stamp.Add(time.Millisecond))
	media.observe(original, 12, 26*bridgeMediaSamples, ssrc, stamp.Add(time.Millisecond), stamp.Add(2*time.Millisecond))
	want := fmt.Sprintf("STATION_PHYSICAL_RECIPIENT_CONNECTED_AFTER_SETUP %s %s\n", plan.Attempt, plan.GrantID)
	if output.String() != want {
		t.Fatalf("post-setup RTP marker = %q, want %q", output.String(), want)
	}
}
