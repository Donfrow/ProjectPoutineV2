package stationrelay

import (
	"context"
	"encoding/binary"
	"math"
	"net"
	"net/netip"
	"time"

	"golang.org/x/sys/unix"
)

func runRecipientBridgeMedia(ctx context.Context, conn *net.UDPConn, switchPort int, observed func(int), reporter *PhysicalPickupMediaReporter,
	oneWay bool, connected *recipientConnectedMedia) {
	peer := netip.AddrPortFrom(netip.AddrFrom4([4]byte{127, 0, 0, 1}), uint16(switchPort))
	if !oneWay {
		go sendRecipientBridgeTone(ctx, conn, peer)
	}
	var packet [1024]byte
	var control [64]byte
	var peerSSRC uint32
	seen := make(map[uint16]struct{}, 12)
	qualified := false
	for ctx.Err() == nil {
		if conn.SetReadDeadline(time.Now().Add(100*time.Millisecond)) != nil {
			return
		}
		var n int
		var from netip.AddrPort
		var err error
		var kernelAt time.Time
		if connected == nil {
			n, from, err = conn.ReadFromUDPAddrPort(packet[:])
		} else {
			var size, flags int
			n, size, flags, from, err = conn.ReadMsgUDPAddrPort(packet[:], control[:unix.CmsgSpace(16)])
			if stamp, stampErr := recipientKernelNS(control[:size], flags); stampErr == nil {
				kernelAt = time.Unix(0, stamp)
			}
		}
		arrival := time.Now()
		if err != nil || from != peer || n != 12+bridgeMediaSamples || packet[0] != 0x80 || packet[1]&0x7f != 0 ||
			!isRecipientPeerTone(packet[12:n]) {
			continue
		}
		ssrc := binary.BigEndian.Uint32(packet[8:12])
		sequence := binary.BigEndian.Uint16(packet[2:4])
		timestamp := binary.BigEndian.Uint32(packet[4:8])
		if reporter != nil {
			if connected != nil && ctx.Err() == nil && !kernelAt.IsZero() && !kernelAt.After(arrival) {
				connected.observe(reporter.stream, sequence, timestamp, ssrc, kernelAt, arrival)
			}
			reporter.Observe(sequence, timestamp, ssrc, packet[12:n], arrival)
		}
		if qualified {
			continue
		}
		if len(seen) == 0 {
			peerSSRC = ssrc
		}
		if ssrc != peerSSRC {
			continue
		}
		seen[sequence] = struct{}{}
		if len(seen) == 12 {
			observed(len(seen))
			if reporter == nil {
				return
			}
			qualified = true
		}
	}
}

func sendRecipientBridgeTone(ctx context.Context, conn *net.UDPConn, peer netip.AddrPort) {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	var packet [12 + bridgeMediaSamples]byte
	packet[0] = 0x80
	binary.BigEndian.PutUint32(packet[8:12], uint32(time.Now().UnixNano()))
	for timestamp := uint32(0); ; timestamp += bridgeMediaSamples {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		binary.BigEndian.PutUint16(packet[2:4], uint16(timestamp/bridgeMediaSamples))
		binary.BigEndian.PutUint32(packet[4:8], timestamp)
		for i := range bridgeMediaSamples {
			value := int(9000 * math.Sin(2*math.Pi*880*float64(timestamp+uint32(i))/8000))
			packet[12+i] = recipientBridgeMuLaw(value)
		}
		if conn.SetWriteDeadline(time.Now().Add(100*time.Millisecond)) != nil {
			return
		}
		if _, err := conn.WriteToUDPAddrPort(packet[:], peer); err != nil {
			return
		}
	}
}

func recipientBridgeMuLaw(sample int) byte {
	var sign byte
	if sample < 0 {
		sample, sign = -sample, 128
	}
	sample = min(sample, 32635) + 132
	exponent := 7
	for exponent > 0 && sample&(1<<(exponent+7)) == 0 {
		exponent--
	}
	return ^(sign | byte(exponent<<4) | byte((sample>>(exponent+3))&15))
}

func isRecipientPeerTone(frame []byte) bool {
	return isBridgePeerTone(frame, 440)
}

func isBridgePeerTone(frame []byte, frequency float64) bool {
	var energy, inputReal, inputImaginary, ownReal, ownImaginary float64
	opposite := 1320 - frequency
	for i, coded := range frame {
		coded = ^coded
		biased := (int(coded&15)<<3 + 132) << ((coded >> 4) & 7)
		pcm := float64(biased - 132)
		if coded&128 != 0 {
			pcm = -pcm
		}
		phase := 2 * math.Pi * frequency * float64(i) / 8000
		other := 2 * math.Pi * opposite * float64(i) / 8000
		energy += pcm * pcm
		inputReal += pcm * math.Cos(phase)
		inputImaginary += pcm * math.Sin(phase)
		ownReal += pcm * math.Cos(other)
		ownImaginary += pcm * math.Sin(other)
	}
	input := inputReal*inputReal + inputImaginary*inputImaginary
	own := ownReal*ownReal + ownImaginary*ownImaginary
	samples := float64(len(frame))
	return energy > samples*60000 && input > 0.20*energy*samples && input > 8*own
}
