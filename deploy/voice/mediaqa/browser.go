package main

import (
	"context"
	"fmt"
	"math"
	"net"
	"time"

	"projectpoutinev2/internal/localsip"
)

func browserCallerMuLaw(sample int) byte {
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

func browserCallerPCM(value byte) float64 {
	value = ^value
	biased := (int(value&15)<<3 + 132) << ((value >> 4) & 7)
	if value&128 != 0 {
		return float64(132 - biased)
	}
	return float64(biased - 132)
}

func browserTone(frame []byte) bool {
	var e, a, b, c, d float64
	for i, value := range frame {
		pcm := browserCallerPCM(value)
		phase := 2 * math.Pi * 440 * float64(i) / 8000
		e += pcm * pcm
		a += pcm * math.Cos(phase)
		b += pcm * math.Sin(phase)
		c += pcm * math.Cos(2*phase)
		d += pcm * math.Sin(2*phase)
	}
	input, ownTone := a*a+b*b, c*c+d*d
	return e > float64(len(frame))*60000 && input > 0.20*e*float64(len(frame)) && input > 8*ownTone
}

func sendCaller(ctx context.Context, stream *rtpStream) {
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	offset := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if stream.conn.SetWriteDeadline(until(ctx, 120*time.Millisecond)) != nil {
				return
			}
			var frame [samplesPerRTP]byte
			for i := range frame {
				frame[i] = browserCallerMuLaw(int(9000 * math.Sin(2*math.Pi*880*float64(offset+i)/8000)))
			}
			offset = (offset + len(frame)) % 8000
			if stream.send(frame) != nil {
				return
			}
		}
	}
}

func readBrowser(ctx context.Context, stream *rtpStream) {
	var packet [2048]byte
	seen := make(map[uint16]bool, 12)
	for ctx.Err() == nil {
		if stream.conn.SetReadDeadline(until(ctx, 300*time.Millisecond)) != nil {
			return
		}
		n, from, err := stream.conn.ReadFromUDP(packet[:])
		if err != nil {
			continue
		}
		if !from.IP.Equal(stream.peer.IP) || from.Port != stream.peer.Port {
			continue
		}
		frame, ok := parseRTP(packet[:n])
		if !ok || !browserTone(frame.samples) {
			continue
		}
		seen[frame.sequence] = true
		if len(seen) >= 12 {
			fmt.Println("V2 loopback 7003 verified 12 distinct peer PCMU frames at 440 Hz.")
			return
		}
	}
}

func runBrowserCaller(ctx context.Context) error {
	sip, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		return err
	}
	defer sip.Close()
	rtp, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		return err
	}
	defer rtp.Close()
	dialog := localsip.NewDialog(sip, localsip.Admission)
	defer dialog.Cleanup(ctx)
	port, err := dialog.Establish(ctx, rtp.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		return err
	}
	fmt.Println("V2 loopback 7003 browser-call caller established.")
	media := newRTPStream(rtp, port)
	child, stop := context.WithCancel(ctx)
	defer stop()
	go sendCaller(child, media)
	go readBrowser(child, media)
	if err := dialog.AwaitRemoteBye(ctx); err != nil {
		return err
	}
	fmt.Println("V2 loopback 7003 received a matched switch BYE.")
	return nil
}
