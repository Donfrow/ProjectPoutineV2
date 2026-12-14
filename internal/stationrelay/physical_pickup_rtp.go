package stationrelay

import "time"

const bridgeMediaSamples = 160

type physicalPickupRTPStream struct {
	ssrc, timestamp uint32
	rawSequence     uint16
	first, last     int64
	firstAt, lastAt time.Time
	packets         int
}

func (stream *physicalPickupRTPStream) observe(sequence uint16, timestamp, ssrc uint32, at time.Time) bool {
	if stream.packets == 0 {
		stream.ssrc, stream.first, stream.firstAt = ssrc, int64(sequence), at
		stream.last = stream.first
	} else {
		// Unsigned subtraction extends normal RTP wraps in both fields. The
		// small forward range excludes both reordered and stale packets.
		step := uint16(sequence - stream.rawSequence)
		if ssrc != stream.ssrc || step == 0 || step > 128 || timestamp-stream.timestamp != uint32(step)*bridgeMediaSamples || !at.After(stream.lastAt) {
			return false
		}
		stream.last += int64(step)
	}
	stream.rawSequence, stream.timestamp, stream.lastAt = sequence, timestamp, at
	stream.packets++
	return true
}
