package main

import (
	"bytes"
	"context"
	"net"
	"testing"
	"time"

	"github.com/pion/rtp"
)

func TestStationAudioSwapDiscardsDetachedAndStagedAudio(t *testing.T) {
	media := new(stationMedia)
	original := &browserPeer{output: make(chan rtp.Packet, 1)}
	replacement := &browserPeer{output: make(chan rtp.Packet, 1)}
	frame := make([]byte, samplesPerFrame)
	send := func() bool { return true }
	media.attach(original)
	media.input(original, bytes.Repeat([]byte{1}, 2*samplesPerFrame))
	media.forwardFrame(frame, send)
	if !bytes.Equal(frame, bytes.Repeat([]byte{1}, samplesPerFrame)) {
		t.Fatal("original peer did not reach the station")
	}
	media.attach(nil)
	media.input(original, []byte{2})
	media.input(replacement, []byte{3})
	media.output(rtp.Header{}, []byte{4})
	media.forwardFrame(frame, send)
	if !bytes.Equal(frame, bytes.Repeat([]byte{0xff}, samplesPerFrame)) ||
		len(original.output) != 0 || len(replacement.output) != 0 {
		t.Fatal("detached station exchanged browser audio")
	}
	media.attach(replacement)
	media.input(original, []byte{5})
	media.input(replacement, []byte{6})
	media.output(rtp.Header{SequenceNumber: 7}, []byte{8})
	media.forwardFrame(frame, send)
	if frame[0] != 6 || frame[1] != 0xff || len(original.output) != 0 || len(replacement.output) != 1 {
		t.Fatal("media from outside the attached peer crossed the handoff")
	}
	packet := <-replacement.output
	if packet.SequenceNumber != 7 || !bytes.Equal(packet.Payload, []byte{8}) {
		t.Fatal("replacement peer did not receive the station audio")
	}
}

func TestStationDetachWaitsForSynchronousNativeFrame(t *testing.T) {
	media := new(stationMedia)
	old := new(browserPeer)
	media.attach(old)
	media.input(old, []byte{1})

	frame := make([]byte, samplesPerFrame)
	sent := make(chan struct{})
	allowSend := make(chan struct{})
	sending := make(chan struct{})
	go func() {
		media.forwardFrame(frame, func() bool {
			close(sending)
			<-allowSend
			return true
		})
		close(sent)
	}()
	<-sending
	if media.mu.TryLock() {
		media.mu.Unlock()
		close(allowSend)
		<-sent
		t.Fatal("station released the attachment before sending the frame")
	}
	close(allowSend)
	<-sent
	media.attach(nil)
	media.forwardFrame(frame, func() bool { return true })
	if !bytes.Equal(frame, bytes.Repeat([]byte{0xff}, samplesPerFrame)) {
		t.Fatal("station emitted old peer audio after detach")
	}
}

func TestHeldStationDropsBothDirectionsAndResumesTheSamePeer(t *testing.T) {
	media := new(stationMedia)
	peer := &browserPeer{output: make(chan rtp.Packet, 2)}
	media.attach(peer)
	media.input(peer, []byte{1})
	media.output(rtp.Header{}, []byte{2})
	media.setHeld(true)
	media.input(peer, []byte{3})
	media.output(rtp.Header{}, []byte{4})
	frame := make([]byte, samplesPerFrame)
	media.forwardFrame(frame, func() bool { return true })
	if !bytes.Equal(frame, bytes.Repeat([]byte{0xff}, samplesPerFrame)) || len(peer.output) != 0 {
		t.Fatal("held adapter leaked queued or new peer samples")
	}
	media.setHeld(false)
	media.input(peer, []byte{5})
	media.output(rtp.Header{}, []byte{6})
	media.forwardFrame(frame, func() bool { return true })
	if frame[0] != 5 || len(peer.output) != 1 || !bytes.Equal((<-peer.output).Payload, []byte{6}) {
		t.Fatal("resume did not restore both directions on the existing peer")
	}
}

func TestStationRTPKeepsOriginalSocketAndSequenceAcrossRecovery(t *testing.T) {
	station, err := net.ListenUDP("udp4", localAddress(0))
	if err != nil {
		t.Fatal(err)
	}
	defer station.Close()
	switchRTP, err := net.ListenUDP("udp4", localAddress(0))
	if err != nil {
		t.Fatal(err)
	}
	defer switchRTP.Close()
	if err := switchRTP.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	media := new(stationMedia)
	media.attach(new(browserPeer))
	go sendPCMU(ctx, station, switchRTP.LocalAddr().(*net.UDPAddr), media)
	read := func() rtp.Packet {
		t.Helper()
		var packet rtp.Packet
		data := make([]byte, 512)
		size, source, err := switchRTP.ReadFromUDP(data)
		if err != nil {
			t.Fatal(err)
		}
		if source.String() != station.LocalAddr().String() {
			t.Fatal("station RTP source changed")
		}
		if err := packet.Unmarshal(data[:size]); err != nil {
			t.Fatal(err)
		}
		return packet
	}
	first := read()
	media.attach(nil)
	silent := read()
	media.attach(new(browserPeer))
	last := read()
	if first.SSRC != silent.SSRC || silent.SSRC != last.SSRC ||
		first.SequenceNumber+1 != silent.SequenceNumber || silent.SequenceNumber+1 != last.SequenceNumber ||
		first.Timestamp+samplesPerFrame != silent.Timestamp || silent.Timestamp+samplesPerFrame != last.Timestamp ||
		!bytes.Equal(silent.Payload, bytes.Repeat([]byte{0xff}, samplesPerFrame)) {
		t.Fatal("recovery disturbed native station RTP continuity")
	}
}
