package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"log"
	"net"
	"sync"
	"time"

	"github.com/pion/rtp"
	"projectpoutinev2/internal/localsip"
)

const samplesPerFrame = 160

func localAddress(port int) *net.UDPAddr {
	return &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port}
}

func runStation(ctx, setup context.Context, code string, initial *browserPeer, station *stationSession) {
	sip, err := net.ListenUDP("udp4", localAddress(0))
	if err != nil {
		log.Print("browser_media reason=station_sip_bind_failed")
		return
	}
	defer sip.Close()
	conn, err := net.ListenUDP("udp4", localAddress(0))
	if err != nil {
		log.Print("browser_media reason=station_rtp_bind_failed")
		return
	}
	defer conn.Close()
	dialog := localsip.NewDialog(sip, localsip.Station)
	defer dialog.Cleanup(ctx)
	directions, holdErr := dialog.EnableStationHold()
	if holdErr != nil || dialog.SetStationCode(code) != nil || !station.lease(setup, station.stationID) || !initial.ready() || setup.Err() != nil {
		log.Print("browser_media reason=station_preflight_denied")
		return
	}
	// This is the only local station dial for the claim. SIP may retransmit
	// the same bounded transaction with the identical Call-ID and branch.
	port, err := dialog.Establish(setup, conn.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		log.Print("browser_media reason=station_invite_failed")
		return
	}
	log.Print("browser_media reason=station_sip_ready")
	call, stop := context.WithCancel(ctx)
	defer stop()
	peer := localAddress(port)
	station.media.attach(initial)
	defer station.media.attach(nil)
	go sendPCMU(call, conn, peer, station.media)
	go receivePCMU(call, conn, peer, station.media)
	go station.media.syncDirection(call, directions)
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		station.keep(call, stop, initial)
	}()
	if dialog.AwaitRemoteBye(call) == nil {
		log.Print("browser_media reason=station_remote_end")
	} else {
		log.Print("browser_media reason=station_wait_stopped")
	}
	stop()
	<-finished
}

// stationMedia keeps the original UDP/RTP stream independent of browser peers.
// Unattached peers cannot enqueue audio, and changing peers discards samples.
type stationMedia struct {
	mu      sync.Mutex
	peer    *browserPeer
	pending []byte
	held    bool
}

func (media *stationMedia) attach(peer *browserPeer) {
	media.mu.Lock()
	defer media.mu.Unlock()
	media.peer = peer
	media.pending = media.pending[:0]
}

func (media *stationMedia) input(peer *browserPeer, samples []byte) {
	media.mu.Lock()
	defer media.mu.Unlock()
	if !media.held && media.peer == peer && len(media.pending)+len(samples) <= 6*samplesPerFrame {
		media.pending = append(media.pending, samples...)
	}
}

// forwardFrame holds the attachment boundary through the bounded UDP write.
// Detach and replacement therefore cannot leave an old frame waiting to send.
func (media *stationMedia) forwardFrame(frame []byte, send func() bool) bool {
	media.mu.Lock()
	defer media.mu.Unlock()
	n := copy(frame, media.pending)
	media.pending = media.pending[:copy(media.pending, media.pending[n:])]
	for i := n; i < len(frame); i++ {
		frame[i] = 0xff
	}
	return send()
}

func (media *stationMedia) output(header rtp.Header, payload []byte) bool {
	media.mu.Lock()
	defer media.mu.Unlock()
	if media.held || media.peer == nil || len(media.peer.output) == cap(media.peer.output) {
		return false
	}
	media.peer.output <- rtp.Packet{Header: header, Payload: append([]byte(nil), payload...)}
	return true
}

func (media *stationMedia) syncDirection(ctx context.Context, directions <-chan string) {
	for {
		select {
		case <-ctx.Done():
			return
		case direction := <-directions:
			media.setHeld(direction != "sendrecv")
		}
	}
}

func (media *stationMedia) setHeld(held bool) {
	media.mu.Lock()
	defer media.mu.Unlock()
	media.held = held
	media.pending = media.pending[:0]
	if !held || media.peer == nil {
		return
	}
	for {
		select {
		case <-media.peer.output:
		default:
			return
		}
	}
}

func sendPCMU(ctx context.Context, conn *net.UDPConn, peer *net.UDPAddr, media *stationMedia) {
	var seed [10]byte
	_, _ = rand.Read(seed[:])
	sequence, timestamp := binary.BigEndian.Uint16(seed[:2]), binary.BigEndian.Uint32(seed[2:6])
	ssrc := binary.BigEndian.Uint32(seed[6:])
	ticks := time.NewTicker(20 * time.Millisecond)
	defer ticks.Stop()
	var frame [samplesPerFrame]byte
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
		}
		if !media.forwardFrame(frame[:], func() bool {
			packet := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 0, SSRC: ssrc,
				SequenceNumber: sequence, Timestamp: timestamp}, Payload: frame[:]}
			data, err := packet.Marshal()
			if err != nil || conn.SetWriteDeadline(time.Now().Add(100*time.Millisecond)) != nil {
				return false
			}
			_, err = conn.WriteToUDP(data, peer)
			return err == nil
		}) {
			return
		}
		sequence++
		timestamp += samplesPerFrame
	}
}

func receivePCMU(ctx context.Context, conn *net.UDPConn, peer *net.UDPAddr, media *stationMedia) {
	receiveObservedPCMU(ctx, conn, peer, media, nil)
}

func receiveObservedPCMU(ctx context.Context, conn *net.UDPConn, peer *net.UDPAddr, media *stationMedia,
	observed func(uint16, uint32, uint32, []byte, time.Time)) {
	buffer := make([]byte, 1200)
	for ctx.Err() == nil {
		if conn.SetReadDeadline(time.Now().Add(150*time.Millisecond)) != nil {
			return
		}
		n, from, err := conn.ReadFromUDP(buffer)
		arrival := time.Now()
		if err != nil {
			if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
				continue
			}
			return
		}
		if from.Port != peer.Port || !from.IP.Equal(peer.IP) {
			continue
		}
		var packet rtp.Packet
		if packet.Unmarshal(buffer[:n]) != nil || packet.Version != 2 || packet.PayloadType != 0 ||
			len(packet.Payload) == 0 || len(packet.Payload) > 480 {
			continue
		}
		header := rtp.Header{Version: 2, Marker: packet.Marker, PayloadType: 0, SSRC: packet.SSRC,
			SequenceNumber: packet.SequenceNumber, Timestamp: packet.Timestamp}
		if media.output(header, packet.Payload) && observed != nil {
			observed(header.SequenceNumber, header.Timestamp, header.SSRC, packet.Payload, arrival)
		}
	}
}
