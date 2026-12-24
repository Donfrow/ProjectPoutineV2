package main

import (
	"context"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"projectpoutinev2/internal/voicewire"
)

var pcmu = webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypePCMU, ClockRate: 8000, Channels: 1}

const noContent = 204
const setupLeasePeriod = 500 * time.Millisecond

type browserPeer struct {
	private   bool
	pc        *webrtc.PeerConnection
	sender    *webrtc.RTPSender
	output    chan rtp.Packet
	cancel    context.CancelFunc
	closeOnce sync.Once
}

func newBrowserPeer(ctx context.Context, api *webrtc.API, media *stationMedia) (*browserPeer, error) {
	pc, err := api.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		return nil, err
	}
	track, err := webrtc.NewTrackLocalStaticRTP(pcmu, "station", "voice")
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	sender, err := pc.AddTrack(track)
	if err != nil {
		_ = pc.Close()
		return nil, err
	}
	peerCtx, cancel := context.WithCancel(ctx)
	peer := &browserPeer{pc: pc, sender: sender, output: make(chan rtp.Packet, 5), cancel: cancel}
	pc.OnTrack(func(remote *webrtc.TrackRemote, _ *webrtc.RTPReceiver) {
		readBrowserAudio(remote, func(samples []byte) { media.input(peer, samples) })
	})
	go func() {
		for {
			if _, _, err := sender.ReadRTCP(); err != nil {
				return
			}
		}
	}()
	go func() {
		for peerCtx.Err() == nil {
			select {
			case <-peerCtx.Done():
				return
			case packet := <-peer.output:
				_ = track.WriteRTP(&packet)
			}
		}
	}()
	return peer, nil
}

func (peer *browserPeer) close() {
	peer.closeOnce.Do(func() {
		peer.cancel()
		_ = peer.pc.Close()
	})
}

func (peer *browserPeer) ready() bool {
	return pairReason(peer.pc, peer.sender, peer.private) == "verified"
}

func serveAttempt(ctx context.Context, api *webrtc.API, ingress *ingressClient, binding string, offer voicewire.BrowserOffer) {
	now := time.Now()
	if !voicewire.IsUUID(offer.RequestID) || !offer.Deadline.After(now) ||
		offer.Deadline.After(now.Add(voicewire.ParkLimit+2*time.Second)) {
		log.Print("browser_media reason=claim_scope_or_deadline")
		return
	}
	if _, ok := voicewire.StationDigest(offer.StationCode); !ok || !voicewire.BrowserSDP(offer.Offer, false) {
		log.Print("browser_media reason=claim_offer_invalid")
		return
	}
	media := new(stationMedia)
	nativeDeadline := offer.Deadline.Add(voicewire.MediaLimit - voicewire.ParkLimit)
	stationPace := offer.Deadline.Add(-voicewire.ParkLimit + 1200*time.Millisecond)
	if offer.NativeDeadline != nil {
		if offer.NativeDeadline.Before(offer.Deadline) || offer.NativeDeadline.After(now.Add(voicewire.MediaLimit)) {
			log.Print("browser_media reason=claim_native_deadline_invalid")
			return
		}
		nativeDeadline = *offer.NativeDeadline
		stationPace = now.Add(1200 * time.Millisecond)
	}
	session, stopSession := context.WithDeadline(ctx, nativeDeadline)
	defer stopSession()
	peer, err := newBrowserPeer(session, api, media)
	if err != nil {
		log.Print("browser_media reason=peer_create_failed")
		return
	}
	defer peer.close()

	setup, stopSetup := context.WithDeadline(ctx, offer.Deadline)
	defer stopSetup()
	answer := negotiate(setup, peer.pc, offer.Offer)
	if answer == "" {
		return
	}
	msg := voicewire.BrowserMessage{Binding: binding, RequestID: offer.RequestID, Answer: answer}
	if status := ingress.post(setup, voicewire.BrowserResultPath, msg, nil); status != noContent {
		log.Printf("browser_media reason=answer_rejected http=%d", status)
		return
	}
	log.Print("browser_media reason=answer_accepted")
	station := stationSession{api: api, ingress: ingress, binding: binding, stationID: offer.RequestID, media: media}
	if !waitForBrowserPeer(setup, peer.ready, func() bool { return peerStopped(peer.pc) }, func(ctx context.Context) bool {
		if station.lease(ctx, offer.RequestID) {
			return true
		}
		log.Print("browser_media reason=setup_grant_lost")
		return false
	}) {
		log.Printf("browser_media reason=peer_not_ready detail=%s", tcpPairReason(peer.pc, peer.sender))
		return
	}
	log.Print("browser_media reason=peer_verified")
	// Leave a full switch scheduler window between the caller and station.
	// The lab throttle admits one actual new SIP dialog per window.
	if wait := time.Until(stationPace); wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-setup.Done():
			log.Print("browser_media reason=station_pacing_expired")
			return
		}
	}
	runStation(session, setup, offer.StationCode, peer, &station)
}

func negotiate(ctx context.Context, pc *webrtc.PeerConnection, offer string) string {
	return negotiateStation(ctx, pc, offer, false)
}

func negotiateStation(ctx context.Context, pc *webrtc.PeerConnection, offer string, private bool) string {
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer}); err != nil {
		log.Print("browser_media reason=pion_offer_rejected")
		return ""
	}
	gathered := webrtc.GatheringCompletePromise(pc)
	answer, err := pc.CreateAnswer(nil)
	if err != nil || pc.SetLocalDescription(answer) != nil {
		log.Print("browser_media reason=pion_answer_failed")
		return ""
	}
	select {
	case <-gathered:
	case <-time.After(2 * time.Second):
		log.Print("browser_media reason=ice_gather_expired")
		return ""
	case <-ctx.Done():
		log.Print("browser_media reason=offer_deadline")
		return ""
	}
	result := stationAnswer(pc.LocalDescription().SDP, private)
	if result == "" {
		log.Print("browser_media reason=answer_shape_rejected")
	}
	return result
}

func passiveAnswer(sdp string) string {
	return stationAnswer(sdp, false)
}

func stationAnswer(sdp string, private bool) string {
	kept := make([]string, 0, 64)
	for _, line := range strings.Split(sdp, "\r\n") {
		if strings.HasPrefix(line, "a=candidate:") {
			fields := strings.Fields(line)
			// Pion advertises both RTP and RTCP components. The browser
			// voice leg negotiates RTCP multiplexing on component 1.
			if len(fields) >= 2 && fields[1] == "2" {
				continue
			}
		}
		if strings.EqualFold(line, "a=rtpmap:0 PCMU/8000/1") {
			line = "a=rtpmap:0 PCMU/8000"
		}
		kept = append(kept, line)
	}
	result := strings.Join(kept, "\r\n")
	if (private && !voicewire.PrivateBrowserAnswer(result)) || (!private && !voicewire.BrowserSDP(result, true)) {
		return ""
	}
	return result
}

func waitReady(ctx context.Context, pc *webrtc.PeerConnection, sender *webrtc.RTPSender) bool {
	return waitForBrowserPeer(ctx, func() bool { return verifiedTCPPair(pc, sender) },
		func() bool { return peerStopped(pc) }, nil)
}

func peerStopped(pc *webrtc.PeerConnection) bool {
	state := pc.ConnectionState()
	return state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed
}

func waitForBrowserPeer(ctx context.Context, ready, stopped func() bool, lease func(context.Context) bool) bool {
	ticks := time.NewTicker(60 * time.Millisecond)
	defer ticks.Stop()
	var leaseTicks <-chan time.Time
	if lease != nil {
		ticker := time.NewTicker(setupLeasePeriod)
		defer ticker.Stop()
		leaseTicks = ticker.C
	}
	for ctx.Err() == nil {
		if ready() {
			return true
		}
		if stopped() {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticks.C:
		case <-leaseTicks:
			checkCtx, cancel := context.WithTimeout(ctx, setupLeasePeriod)
			authorized := lease(checkCtx)
			cancel()
			if !authorized {
				return false
			}
		}
	}
	return false
}

func verifiedTCPPair(pc *webrtc.PeerConnection, sender *webrtc.RTPSender) bool {
	return tcpPairReason(pc, sender) == "verified"
}

func tcpPairReason(pc *webrtc.PeerConnection, sender *webrtc.RTPSender) string {
	return pairReason(pc, sender, false)
}

func pairReason(pc *webrtc.PeerConnection, sender *webrtc.RTPSender, private bool) string {
	port := uint16(mediaPort)
	if private {
		port = voicewire.PrivateBrowserPort
	}
	if state := pc.ConnectionState(); state != webrtc.PeerConnectionStateConnected {
		return state.String()
	}
	if sender.Transport() == nil {
		return "dtls_unavailable"
	}
	pair, err := sender.Transport().ICETransport().GetSelectedCandidatePair()
	if err != nil || pair == nil || pair.Local == nil || pair.Remote == nil {
		return "selected_pair_unavailable"
	}
	if pair.Local.Protocol != webrtc.ICEProtocolTCP || pair.Local.Typ != webrtc.ICECandidateTypeHost ||
		pair.Local.Address != "127.0.0.1" || pair.Local.Port != port || pair.Local.TCPType != "passive" {
		return "local_pair_unexpected"
	}
	if pair.Remote.Protocol != webrtc.ICEProtocolTCP || !net.ParseIP(pair.Remote.Address).IsLoopback() {
		return "remote_pair_unexpected"
	}
	return "verified"
}

func readBrowserAudio(track *webrtc.TrackRemote, output func([]byte)) {
	if !strings.EqualFold(track.Codec().MimeType, pcmu.MimeType) {
		return
	}
	for {
		packet, _, err := track.ReadRTP()
		if err != nil {
			return
		}
		if len(packet.Payload) == 0 || len(packet.Payload) > 480 {
			continue
		}
		output(packet.Payload)
	}
}
