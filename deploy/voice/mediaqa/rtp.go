package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	firstSwitchRTP = 16384
	lastSwitchRTP  = 16407
	samplesPerRTP  = 160
	probeFrames    = 30
	minimumEcho    = 4
)

func mediaPort(body string) (int, error) {
	port, connectionFound := 0, false
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.HasPrefix(line, "c="):
			if !slices.Equal(strings.Fields(strings.TrimPrefix(line, "c=")), []string{"IN", "IP4", "127.0.0.1"}) {
				return 0, errors.New("SIP answer offered a non-loopback media address")
			}
			connectionFound = true
		case strings.HasPrefix(line, "m="):
			parts := strings.Fields(strings.TrimPrefix(line, "m="))
			if port != 0 || len(parts) < 4 || parts[0] != "audio" || parts[2] != "RTP/AVP" || !slices.Contains(parts[3:], "0") {
				return 0, errors.New("SIP answer did not offer one PCMU audio stream")
			}
			value, err := strconv.Atoi(parts[1])
			if err != nil || value < firstSwitchRTP || value > lastSwitchRTP || value%2 != 0 {
				return 0, errors.New("SIP answer offered a media port outside the switch RTP fixture")
			}
			port = value
		case strings.HasPrefix(line, "a=rtpmap:0 "):
			if !strings.EqualFold(line, "a=rtpmap:0 PCMU/8000") && !strings.EqualFold(line, "a=rtpmap:0 PCMU/8000/1") {
				return 0, errors.New("SIP answer mapped payload 0 away from PCMU")
			}
		case line == "a=inactive" || line == "a=sendonly" || line == "a=recvonly":
			return 0, errors.New("SIP answer did not permit bidirectional media")
		}
	}
	if !connectionFound || port == 0 {
		return 0, errors.New("SIP answer did not include bounded loopback PCMU media")
	}
	return port, nil
}

type rtpFrame struct {
	sequence  uint16
	timestamp uint32
	ssrc      uint32
	samples   []byte
}

func parseRTP(packet []byte) (rtpFrame, bool) {
	if len(packet) < 12 || packet[0]>>6 != 2 || packet[1]&0x7f != 0 {
		return rtpFrame{}, false
	}
	start, end := 12+4*int(packet[0]&0x0f), len(packet)
	if start > end {
		return rtpFrame{}, false
	}
	if packet[0]&0x10 != 0 {
		if end-start < 4 {
			return rtpFrame{}, false
		}
		start += 4 + 4*int(binary.BigEndian.Uint16(packet[start+2:]))
		if start > end {
			return rtpFrame{}, false
		}
	}
	if packet[0]&0x20 != 0 {
		padding := int(packet[end-1])
		if padding == 0 || padding > end-start {
			return rtpFrame{}, false
		}
		end -= padding
	}
	if end-start != samplesPerRTP {
		return rtpFrame{}, false
	}
	return rtpFrame{sequence: binary.BigEndian.Uint16(packet[2:]), timestamp: binary.BigEndian.Uint32(packet[4:]),
		ssrc: binary.BigEndian.Uint32(packet[8:]), samples: packet[start:end]}, true
}

func samples(seed [32]byte, frame uint8) [samplesPerRTP]byte {
	// Use non-silent signed μ-law symbols to avoid equivalent zero encodings.
	const symbols = "\x9c\x1c\xae\x2e"
	var source [34]byte
	copy(source[:], seed[:])
	source[32] = frame
	var result [samplesPerRTP]byte
	for offset := 0; offset < len(result); offset += sha256.Size {
		source[33] = uint8(offset / sha256.Size)
		block := sha256.Sum256(source[:])
		for i, value := range block {
			result[offset+i] = symbols[value&3]
		}
	}
	return result
}

type rtpStream struct {
	conn      *net.UDPConn
	peer      *net.UDPAddr
	seed      [32]byte
	sequence  uint16
	timestamp uint32
	packet    [12 + samplesPerRTP]byte
}

func newRTPStream(conn *net.UDPConn, port int) *rtpStream {
	stream := &rtpStream{conn: conn, peer: loopback(port)}
	_, _ = rand.Read(stream.seed[:])
	stream.sequence = binary.BigEndian.Uint16(stream.seed[:])
	stream.timestamp = binary.BigEndian.Uint32(stream.seed[2:])
	stream.packet[0], stream.packet[1] = 0x80, 0x80 // Version 2, mark first packet, PT 0.
	binary.BigEndian.PutUint32(stream.packet[8:], binary.BigEndian.Uint32(stream.seed[6:]))
	return stream
}

func (stream *rtpStream) send(payload [samplesPerRTP]byte) error {
	binary.BigEndian.PutUint16(stream.packet[2:], stream.sequence)
	binary.BigEndian.PutUint32(stream.packet[4:], stream.timestamp)
	copy(stream.packet[12:], payload[:])
	if _, err := stream.conn.WriteToUDP(stream.packet[:], stream.peer); err != nil {
		return err
	}
	stream.sequence++
	stream.timestamp += samplesPerRTP
	stream.packet[1] = 0
	return nil
}

func (stream *rtpStream) keepalive(ctx context.Context) {
	// Keep the echo application's blocking media read moving until Sofia
	// processes BYE. These frames are sent after the sample proof is complete.
	var silence [samplesPerRTP]byte
	for i := range silence {
		silence[i] = 0xff
	}
	ticks := time.NewTicker(20 * time.Millisecond)
	defer ticks.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
			if stream.conn.SetWriteDeadline(until(ctx, 100*time.Millisecond)) != nil || stream.send(silence) != nil {
				return
			}
		}
	}
}

func (stream *rtpStream) echo(ctx context.Context) (int, error) {
	if err := stream.conn.SetWriteDeadline(until(ctx, time.Second)); err != nil {
		return 0, err
	}
	patterns := make(map[string]bool, probeFrames)
	ticks := time.NewTicker(20 * time.Millisecond)
	defer ticks.Stop()
	for i := range probeFrames {
		if i > 0 {
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-ticks.C:
			}
		}
		payload := samples(stream.seed, uint8(i))
		patterns[string(payload[:])] = true
		if err := stream.send(payload); err != nil {
			return 0, fmt.Errorf("send local RTP: %w", err)
		}
	}
	if err := stream.conn.SetReadDeadline(until(ctx, 1200*time.Millisecond)); err != nil {
		return 0, err
	}
	buffer := make([]byte, 2048)
	var previous rtpFrame
	matched := 0
	for range 96 {
		count, from, err := stream.conn.ReadFromUDP(buffer)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("receive local RTP: %w", err)
		}
		if !from.IP.Equal(stream.peer.IP) || from.Port != stream.peer.Port {
			continue
		}
		frame, valid := parseRTP(buffer[:count])
		if !valid || !patterns[string(frame.samples)] {
			continue
		}
		if matched != 0 && (frame.ssrc != previous.ssrc || int16(frame.sequence-previous.sequence) <= 0 ||
			int32(frame.timestamp-previous.timestamp) <= 0) {
			continue
		}
		delete(patterns, string(frame.samples))
		matched++
		previous = frame
		if matched == probeFrames {
			break
		}
		if matched >= minimumEcho {
			if err := stream.conn.SetReadDeadline(until(ctx, 150*time.Millisecond)); err != nil {
				return 0, err
			}
		}
	}
	if matched < minimumEcho {
		return 0, fmt.Errorf("received %d distinct matching PCMU frames; need at least %d", matched, minimumEcho)
	}
	return matched, nil
}
