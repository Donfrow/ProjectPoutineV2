//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/pion/webrtc/v4"
	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/localsip"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	callbackAdapterSocket  = "/station-ipc/control/adapter.sock"
	callbackControllerUID  = 65532
	callbackAdapterUID     = 65534
	callbackStationRTPPort = 5080
)

var (
	errCallbackStationStop    = errors.New("coordinator requested station stop")
	errCallbackStationIPCLost = errors.New("coordinator connection closed")
	errCallbackStationPeer    = errors.New("selected browser peer was lost")
	errCallbackStationIPCMode = errors.New("callback station IPC mode is not ready")
)

func TestCallbackStationBrowserAdapter(t *testing.T) {
	if os.Getenv("V2_CALLBACK_STATION_ADAPTER") != "1" {
		t.Skip("requires the private disposable V2 callback station coordinator")
	}
	if os.Geteuid() != callbackAdapterUID {
		t.Fatal("protected station browser adapter must run under its distinct fixture user")
	}

	startup, finishStartup := context.WithTimeout(t.Context(), 35*time.Second)
	conn, err := dialCallbackAdapter(startup)
	finishStartup()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	ctx, finish := context.WithTimeout(t.Context(), 90*time.Second)
	defer finish()
	lifecycle, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	messages := make(chan callbackAdapterMessage, 1)
	go readCallbackAdapter(lifecycle, conn, messages, stop)

	err = runCallbackBrowserStation(lifecycle, conn, messages, stop)
	if !errors.Is(err, errCallbackStationIPCLost) {
		// This proves the adapter has closed locally. PostgreSQL settlement
		// requires the coordinator's separate native terminal witness.
		closure := "closed"
		if err == nil && os.Getenv("V2_CALLBACK_STATION_ADAPTER_NATIVE_END") == "1" {
			closure = "remote_closed"
		}
		if closeErr := sendCallbackAdapter(conn, callbackAdapterMessage{Type: closure}); closeErr != nil && err == nil {
			err = closeErr
		}
	}
	switch {
	case errors.Is(err, errCallbackStationStop):
		t.Log("protected browser station closed after coordinator stop")
	case errors.Is(err, errCallbackStationIPCLost):
		t.Log("protected browser station closed after coordinator disconnect")
	case err != nil:
		t.Fatal(err)
	}
}

func dialCallbackAdapter(ctx context.Context) (*net.UnixConn, error) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := privateCallbackPath(filepath.Dir(callbackAdapterSocket), os.ModeDir, 0750)
		if err == nil {
			err = privateCallbackPath(callbackAdapterSocket, os.ModeSocket, 0660)
		}
		if err == nil {
			conn, dialErr := (&net.Dialer{}).DialContext(ctx, "unixpacket", callbackAdapterSocket)
			if dialErr == nil {
				socket := conn.(*net.UnixConn)
				if !callbackCoordinatorPeer(socket) {
					_ = socket.Close()
					return nil, errors.New("callback station coordinator process identity mismatch")
				}
				return socket, nil
			}
			err = dialErr
		}
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED) &&
			!errors.Is(err, errCallbackStationIPCMode) {
			return nil, err
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			return nil, errors.New("private callback station coordinator socket did not become ready")
		}
	}
}

func privateCallbackPath(path string, kind, access os.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != callbackControllerUID || stat.Gid != callbackControllerUID || info.Mode().Type() != kind {
		return errors.New("callback station IPC path has an unexpected owner or type")
	}
	if info.Mode().Perm() != access {
		if info.Mode().Perm()&0007 == 0 && info.Mode().Perm()&0020 == 0 {
			return errCallbackStationIPCMode
		}
		return errors.New("callback station IPC path is not private to the fixture")
	}
	return nil
}

func callbackCoordinatorPeer(conn *net.UnixConn) bool {
	raw, err := conn.SyscallConn()
	if err != nil {
		return false
	}
	var peer *unix.Ucred
	var peerErr error
	return raw.Control(func(fd uintptr) {
		peer, peerErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}) == nil && peerErr == nil && peer != nil && peer.Uid == callbackControllerUID
}

func readCallbackAdapter(ctx context.Context, conn *net.UnixConn, messages chan<- callbackAdapterMessage, stop context.CancelCauseFunc) {
	var payload [maxSignalBytes]byte
	for ctx.Err() == nil {
		n, _, flags, _, err := conn.ReadMsgUnix(payload[:], nil)
		if err != nil {
			stop(errCallbackStationIPCLost)
			return
		}
		var message callbackAdapterMessage
		if flags&(unix.MSG_TRUNC|unix.MSG_CTRUNC) != 0 || !wirejson.Decode(payload[:n], &message) {
			stop(errors.New("invalid callback station coordinator message"))
			return
		}
		if message == (callbackAdapterMessage{Type: "stop"}) {
			stop(errCallbackStationStop)
			return
		}
		select {
		case messages <- message:
		case <-ctx.Done():
			return
		default:
			stop(errors.New("overlapping callback station coordinator messages"))
			return
		}
	}
}

func sendCallbackAdapter(conn *net.UnixConn, message callbackAdapterMessage) error {
	payload, err := json.Marshal(message)
	if err != nil || len(payload) > maxSignalBytes {
		return errors.New("callback station adapter message exceeds its protocol bound")
	}
	if err := conn.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		return errors.New("could not bound callback station adapter write")
	}
	if n, err := conn.Write(payload); err != nil || n != len(payload) {
		return errCallbackStationIPCLost
	}
	return nil
}

func nextCallbackAdapterMessage(ctx context.Context, messages <-chan callbackAdapterMessage) (callbackAdapterMessage, error) {
	select {
	case message := <-messages:
		return message, context.Cause(ctx)
	case <-ctx.Done():
		return callbackAdapterMessage{}, context.Cause(ctx)
	}
}

func runCallbackBrowserStation(ctx context.Context, conn *net.UnixConn, messages <-chan callbackAdapterMessage, stop context.CancelCauseFunc) error {
	api, closeListener, err := newPeerAPI()
	if err != nil {
		return err
	}
	defer closeListener()

	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return errors.New("could not create the callback adapter boot ID")
	}
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	boot := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	if err := sendCallbackAdapter(conn, callbackAdapterMessage{Type: "hello", Generation: boot}); err != nil {
		return err
	}
	offer, err := nextCallbackAdapterMessage(ctx, messages)
	if err != nil {
		return err
	}
	if offer != (callbackAdapterMessage{Type: "offer", Offer: offer.Offer, Attempt: offer.Attempt, Deadline: offer.Deadline}) ||
		offer.Deadline == nil || !offer.Deadline.After(time.Now()) || !voicewire.IsUUID(offer.Attempt) ||
		!voicewire.BrowserSDP(offer.Offer, false) {
		return errors.New("invalid callback station browser offer")
	}

	setup, stopSetup := context.WithDeadline(ctx, *offer.Deadline)
	defer stopSetup()
	media := new(stationMedia)
	peer, err := newBrowserPeer(ctx, api, media)
	if err != nil {
		return errors.New("could not create the callback station browser peer")
	}
	defer peer.close()
	peer.pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		switch state {
		case webrtc.PeerConnectionStateDisconnected, webrtc.PeerConnectionStateFailed:
			stop(errCallbackStationPeer)
		}
	})
	answer := negotiate(setup, peer.pc, offer.Offer)
	if answer == "" {
		if setup.Err() != nil {
			return context.Cause(setup)
		}
		return errors.New("could not negotiate callback station browser audio")
	}
	if err := sendCallbackAdapter(conn, callbackAdapterMessage{Type: "answer", Answer: answer}); err != nil {
		return err
	}
	if !waitReady(setup, peer.pc, peer.sender) {
		if setup.Err() != nil {
			return context.Cause(setup)
		}
		return errCallbackStationPeer
	}
	if err := sendCallbackAdapter(conn, callbackAdapterMessage{Type: "ready"}); err != nil {
		return err
	}

	grant, err := nextCallbackAdapterMessage(setup, messages)
	if err != nil {
		return err
	}
	if !callbackGrantMatches(grant, boot, offer.Attempt, *offer.Deadline) {
		return errors.New("callback station grant changed the authorized browser scope or cutoff")
	}
	return runProtectedBrowserDialog(ctx, setup, conn, grant, peer, media)
}

func runProtectedBrowserDialog(ctx, setup context.Context, ipc *net.UnixConn, grant callbackAdapterMessage, peer *browserPeer, media *stationMedia) error {
	rtp, err := net.ListenUDP("udp4", localAddress(callbackStationRTPPort))
	if err != nil {
		return errors.New("could not bind the protected callback station RTP socket")
	}
	defer rtp.Close()
	dialog, err := localsip.NewProtectedStationDialog(grant.Generation, grant.Attempt, grant.Capability)
	if err != nil {
		return err
	}
	defer dialog.CloseProtectedStation()
	defer dialog.Cleanup(ctx)
	if setup.Err() != nil {
		return context.Cause(setup)
	}
	if !peer.ready() {
		return errCallbackStationPeer
	}
	port, err := dialog.Establish(setup, callbackStationRTPPort)
	if err != nil {
		if setup.Err() != nil {
			return context.Cause(setup)
		}
		return fmt.Errorf("protected callback station setup failed: %w", err)
	}
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if !peer.ready() {
		return errCallbackStationPeer
	}
	if err := sendCallbackAdapter(ipc, callbackAdapterMessage{Type: "established"}); err != nil {
		return err
	}

	call, stopCall := context.WithTimeout(ctx, 8*time.Second)
	media.attach(peer)
	sent, received := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(sent)
		sendPCMU(call, rtp, localAddress(port), media)
	}()
	go func() {
		defer close(received)
		receivePCMU(call, rtp, localAddress(port), media)
	}()
	defer func() {
		stopCall()
		media.attach(nil)
		_ = rtp.Close()
		<-sent
		<-received
	}()
	if err := dialog.AwaitRemoteBye(call); err != nil {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		return fmt.Errorf("protected callback station terminal SIP wait failed: %w", err)
	}
	return nil
}
