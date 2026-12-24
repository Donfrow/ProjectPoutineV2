// browsermedia joins one authorized browser WebRTC attempt to the private V2
// station. FreeSWITCH and the voice observer retain switch lifecycle authority.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
	"projectpoutinev2/internal/voicewire"
)

const (
	mediaPort    = voicewire.BrowserPort
	mediaAddress = "127.0.0.1:28572"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if len(args) == 1 && args[0] == "private-station" {
		return runPrivateStation(ctx)
	}
	if len(args) == 1 && args[0] == "callback-station" {
		return runCallbackStation(ctx)
	}
	if len(args) != 1 || (args[0] != "run" && args[0] != "health") {
		return errors.New("voice browser media accepts run, health or callback-station")
	}
	if os.Getenv("VOICE_BROWSER_ENABLED") != "true" {
		if args[0] == "run" {
			<-ctx.Done()
		}
		return nil
	}
	if args[0] == "health" {
		conn, err := net.DialTimeout("tcp4", mediaAddress, time.Second)
		if err != nil {
			return errors.New("browser media loopback listener unavailable")
		}
		return conn.Close()
	}
	binding := os.Getenv("VOICE_BINDING_GENERATION")
	if !voicewire.IsUUID(binding) {
		return errors.New("browser media binding is invalid")
	}
	ingress, err := newIngress(os.Getenv("VOICE_INGRESS_ADDRESS"))
	if err != nil {
		return err
	}
	defer ingress.client.CloseIdleConnections()
	api, closeListener, err := newPeerAPI()
	if err != nil {
		return err
	}
	defer closeListener()
	log.Print("browser_media reason=listener_ready")
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	lastStatus := noContent
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			var offer voicewire.BrowserOffer
			status := ingress.post(ctx, voicewire.BrowserClaimPath, voicewire.BrowserMessage{Binding: binding}, &offer)
			if status != lastStatus && status != noContent && status != 200 {
				log.Printf("browser_media reason=claim_unavailable http=%d", status)
			}
			lastStatus = status
			if status == 200 {
				log.Print("browser_media reason=claim_received")
				serveAttempt(ctx, api, ingress, binding, offer)
			}
		}
	}
}

func newPeerAPI() (*webrtc.API, func() error, error) {
	return peerAPI(false)
}

func peerAPI(private bool) (*webrtc.API, func() error, error) {
	port := mediaPort
	if private {
		port = voicewire.PrivateBrowserPort
	}
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
	if err != nil {
		return nil, nil, errors.New("browser media could not bind pod loopback")
	}
	mux := webrtc.NewICETCPMux(nil, listener, 8)
	setting := webrtc.SettingEngine{}
	setting.SetNetworkTypes([]webrtc.NetworkType{webrtc.NetworkTypeTCP4})
	setting.SetLite(true)
	setting.SetIncludeLoopbackCandidate(true)
	setting.SetIPFilter(func(ip net.IP) bool { return ip.IsLoopback() && ip.To4() != nil })
	setting.SetICEMulticastDNSMode(ice.MulticastDNSModeDisabled)
	setting.SetICETCPMux(mux)
	setting.DisableActiveTCP(true)
	setting.SetICETimeouts(2*time.Second, 3*time.Second, 500*time.Millisecond)
	setting.SetReceiveMTU(1200)
	engine := webrtc.MediaEngine{}
	if err := engine.RegisterCodec(webrtc.RTPCodecParameters{RTPCodecCapability: pcmu, PayloadType: 0}, webrtc.RTPCodecTypeAudio); err != nil {
		_ = mux.Close()
		return nil, nil, errors.New("browser PCMU configuration invalid")
	}
	return webrtc.NewAPI(webrtc.WithSettingEngine(setting), webrtc.WithMediaEngine(&engine)), mux.Close, nil
}
