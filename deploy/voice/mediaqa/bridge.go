package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"regexp"
	"strings"
	"time"

	"projectpoutinev2/internal/localsip"
)

var stationCodePattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

func readStationCode() (string, error) {
	reader := bufio.NewScanner(os.Stdin)
	reader.Buffer(make([]byte, 64), 64)
	if !reader.Scan() || !stationCodePattern.MatchString(reader.Text()) {
		return "", errors.New("expected one bounded station code on stdin")
	}
	return reader.Text(), nil
}

func runBridgeFixture(ctx context.Context, mode string) error {
	station := strings.HasPrefix(mode, "bridge-station")
	extension, role, target := "7003", "caller", localsip.Admission
	if station {
		extension, role, target = "7004", "station", localsip.Station
	}
	sip, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		return fmt.Errorf("open local SIP fixture: %w", err)
	}
	defer sip.Close()
	rtp, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		return fmt.Errorf("open local RTP fixture: %w", err)
	}
	defer rtp.Close()
	dialog := localsip.NewDialog(sip, target)
	if station {
		if _, err := dialog.EnableStationHold(); err != nil {
			return err
		}
		code, err := readStationCode()
		if err != nil {
			return err
		}
		if err := dialog.SetStationCode(code); err != nil {
			return err
		}
	}
	defer dialog.Cleanup(ctx)
	port, err := dialog.Establish(ctx, rtp.LocalAddr().(*net.UDPAddr).Port)
	if err != nil {
		return err
	}
	fmt.Printf("V2 loopback %s bridge %s established.\n", extension, role)
	stream := newRTPStream(rtp, port)
	mediaCtx, stopMedia := context.WithCancel(ctx)
	defer stopMedia()
	if mode == "bridge-station-expire" {
		go stream.keepalive(mediaCtx)
		if err := dialog.AwaitRemoteBye(ctx); err != nil {
			return err
		}
		fmt.Println("V2 loopback 7004 received a matched switch BYE for an unbridged station.")
		return nil
	}

	proof := make(chan int, 1)
	source, expected := stationSamples(role)
	go stream.sendBridgeMedia(mediaCtx, source)
	go stream.receiveBridgeMedia(mediaCtx, expected, proof)
	proofCtx, stopProof := context.WithTimeout(ctx, 27*time.Second)
	defer stopProof()
	select {
	case <-proofCtx.Done():
		return errors.New("did not verify distinct peer PCMU frames before the fixture deadline")
	case frames := <-proof:
		fmt.Printf("V2 loopback %s verified %d distinct peer PCMU frames.\n", extension, frames)
	}

	if mode == "bridge-station" || mode == "bridge-caller-remote-bye" {
		if err := dialog.AwaitRemoteBye(ctx); err != nil {
			return err
		}
		fmt.Printf("V2 loopback %s received a matched switch BYE.\n", extension)
		return nil
	}
	hold := 2 * time.Second
	if mode == "bridge-caller-soak" {
		hold = 23 * time.Second
	}
	timer := time.NewTimer(hold)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	if err := dialog.Terminate(ctx); err != nil {
		return err
	}
	fmt.Printf("V2 loopback %s received a matched 200 reply to the client BYE.\n", extension)
	return nil
}

func stationSamples(role string) ([32]byte, [32]byte) {
	caller := sha256.Sum256([]byte("ProjectPoutine local bridge QA caller"))
	station := sha256.Sum256([]byte("ProjectPoutine local bridge QA station"))
	if role == "station" {
		return station, caller
	}
	return caller, station
}

func (stream *rtpStream) sendBridgeMedia(ctx context.Context, seed [32]byte) {
	cadence := time.NewTicker(20 * time.Millisecond)
	defer cadence.Stop()
	var sample uint8
	for {
		select {
		case <-ctx.Done():
			return
		case <-cadence.C:
			if stream.conn.SetWriteDeadline(until(ctx, 100*time.Millisecond)) != nil ||
				stream.send(samples(seed, sample)) != nil {
				return
			}
			sample++
		}
	}
}

func (stream *rtpStream) receiveBridgeMedia(ctx context.Context, seed [32]byte, proof chan<- int) {
	expected := make(map[string]struct{}, 256)
	for frame := range 256 {
		data := samples(seed, uint8(frame))
		expected[string(data[:])] = struct{}{}
	}
	buffer := make([]byte, 2048)
	const minimumPeerFrames = 12
	matched := 0
	for ctx.Err() == nil {
		if stream.conn.SetReadDeadline(until(ctx, 100*time.Millisecond)) != nil {
			return
		}
		length, sender, err := stream.conn.ReadFromUDP(buffer)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			continue
		}
		if err != nil {
			return
		}
		if !sender.IP.Equal(stream.peer.IP) || sender.Port != stream.peer.Port {
			continue
		}
		frame, valid := parseRTP(buffer[:length])
		if !valid {
			continue
		}
		if _, ok := expected[string(frame.samples)]; !ok {
			continue
		}
		delete(expected, string(frame.samples))
		matched++
		if matched == minimumPeerFrames {
			proof <- matched
			return
		}
	}
}
