package main

import (
	"encoding/binary"
	"testing"
)

func TestRTPParsesHeaderAndExactSamples(t *testing.T) {
	var seed [32]byte
	payload := samples(seed, 0)
	if payload == samples(seed, 1) {
		t.Fatal("different frame indexes generated identical sample patterns")
	}
	// A CSRC, one extension word and two bytes of padding surround the samples.
	packet := make([]byte, 24+samplesPerRTP+2)
	packet[0], packet[1] = 0xb1, 0x80
	binary.BigEndian.PutUint16(packet[2:], 65535)
	binary.BigEndian.PutUint32(packet[4:], 160)
	binary.BigEndian.PutUint32(packet[8:], 41)
	binary.BigEndian.PutUint16(packet[18:], 1)
	copy(packet[24:], payload[:])
	packet[len(packet)-1] = 2
	frame, ok := parseRTP(packet)
	if !ok || frame.sequence != 65535 || frame.timestamp != 160 || frame.ssrc != 41 || string(frame.samples) != string(payload[:]) {
		t.Fatal("RTP header parsing did not preserve the exact PCMU sample bytes")
	}
	binary.BigEndian.PutUint16(packet[18:], 65535)
	if _, ok := parseRTP(packet); ok {
		t.Fatal("accepted a truncated RTP extension")
	}
}
