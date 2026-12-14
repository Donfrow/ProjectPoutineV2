package stationrelay

import (
	"testing"
	"time"
)

func TestPhysicalPickupRTPStreamWrapAndReject(t *testing.T) {
	start := time.Unix(1, 0).UTC()
	initialTimestamp := uint32(0xffffff60)
	var stream physicalPickupRTPStream
	if !stream.observe(65535, initialTimestamp, 123, start) || !stream.observe(0, 0, 123, start.Add(20*time.Millisecond)) {
		t.Fatal("exact RTP sequence and clock wrap was denied")
	}
	later := start.Add(40 * time.Millisecond)
	for _, packet := range []struct {
		sequence, timestamp, ssrc uint32
		at                        time.Time
	}{
		{0, 0, 123, later},
		{65535, initialTimestamp, 123, later},
		{1, 160, 124, later},
		{1, 159, 123, later},
		{129, 129 * 160, 123, later},
		{1, 160, 123, start.Add(20 * time.Millisecond)},
	} {
		if stream.observe(uint16(packet.sequence), packet.timestamp, packet.ssrc, packet.at) {
			t.Fatalf("invalid RTP progression %+v accepted", packet)
		}
	}
	if !stream.observe(2, 320, 123, later) || stream.first != 65535 || stream.last != 65538 || stream.packets != 3 ||
		!stream.firstAt.Equal(start) || !stream.lastAt.Equal(later) {
		t.Fatalf("invalid packets altered exact progress: %+v", stream)
	}
}
