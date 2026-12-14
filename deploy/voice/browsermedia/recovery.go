package main

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/pion/webrtc/v4"
	"projectpoutinev2/internal/voicewire"
)

type stationSession struct {
	api                *webrtc.API
	ingress            *ingressClient
	binding, stationID string
	media              *stationMedia
}

func (station *stationSession) lease(ctx context.Context, requestID string) bool {
	msg := voicewire.BrowserMessage{Binding: station.binding, RequestID: requestID}
	status := station.ingress.post(ctx, voicewire.BrowserLeasePath, msg, nil)
	if status != noContent {
		log.Printf("browser_media reason=lease_unavailable http=%d", status)
	}
	return status == noContent
}

func (station *stationSession) keep(ctx context.Context, stop context.CancelFunc, peer *browserPeer) {
	defer stop()
	ticker := time.NewTicker(750 * time.Millisecond)
	defer ticker.Stop()
	requestID := station.stationID
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if peer.ready() {
			if !station.lease(ctx, requestID) {
				return
			}
			continue
		}
		station.media.attach(nil)
		peer.close()
		if requestID != station.stationID {
			log.Print("browser_media reason=recovered_peer_lost")
			return
		}
		replacement, id, ending := station.recover(ctx)
		if ending {
			// Agent End is executed by the switch observer. Preserve silence and
			// let the original dialog receive that native BYE.
			<-ctx.Done()
			return
		}
		if replacement == nil {
			return
		}
		defer replacement.close()
		station.media.attach(replacement)
		requestID, peer = id, replacement
		log.Print("browser_media reason=recovery_attached")
	}
}

type recoveryCandidate struct {
	peer      *browserPeer
	requestID string
	deadline  time.Time
}

func (station *stationSession) recover(ctx context.Context) (*browserPeer, string, bool) {
	deadline := time.Now().Add(voicewire.BrowserRecoveryLimit)
	if hard, ok := ctx.Deadline(); ok {
		deadline = deadlineMin(deadline, hard)
	}
	wait, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	base := voicewire.BrowserRecoveryMessage{Binding: station.binding, StationID: station.stationID}
	var allowed voicewire.BrowserRecoveryDeadline
	status := station.ingress.post(wait, voicewire.BrowserRecoveryLostPath, base, &allowed)
	if status == http.StatusConflict {
		return nil, "", true
	}
	if status != http.StatusOK || !allowed.Deadline.After(time.Now()) {
		log.Printf("browser_media reason=recovery_lost_denied http=%d", status)
		return nil, "", false
	}
	log.Print("browser_media reason=recovery_silent")
	deadline = deadlineMin(deadline, allowed.Deadline)
	recovery, cancelRecovery := context.WithDeadline(wait, deadline)
	defer cancelRecovery()

	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	candidates := make(chan recoveryCandidate)
	claimed := false
	for {
		select {
		case <-recovery.Done():
			log.Print("browser_media reason=recovery_window_closed")
			return nil, "", false
		case candidate := <-candidates:
			if recovery.Err() != nil || !candidate.deadline.After(time.Now()) || !candidate.peer.ready() {
				candidate.peer.close()
				continue
			}
			msg := base
			msg.RequestID = candidate.requestID
			attach, cancelAttach := context.WithDeadline(recovery, candidate.deadline)
			status := station.ingress.post(attach, voicewire.BrowserRecoveryAttachPath, msg, nil)
			attached := status == noContent && attach.Err() == nil && candidate.peer.ready()
			cancelAttach()
			if attached {
				return candidate.peer, candidate.requestID, false
			}
			candidate.peer.close()
			log.Printf("browser_media reason=recovery_attach_denied http=%d", status)
			if status == http.StatusConflict {
				status = station.ingress.post(recovery, voicewire.BrowserRecoveryClaimPath, base, nil)
				return nil, "", status == http.StatusConflict
			}
			return nil, "", false
		case <-ticker.C:
			var offer voicewire.BrowserRecoveryOffer
			status := station.ingress.post(recovery, voicewire.BrowserRecoveryClaimPath, base, &offer)
			switch status {
			case noContent:
			case http.StatusConflict:
				return nil, "", true
			case http.StatusOK:
				if claimed || !voicewire.IsUUID(offer.RequestID) || offer.RequestID == station.stationID ||
					!voicewire.BrowserSDP(offer.Offer, false) || !offer.Deadline.After(time.Now()) {
					return nil, "", false
				}
				claimed = true
				offer.Deadline = deadlineMin(deadline, offer.Deadline)
				go station.prepareCandidate(ctx, recovery, base, offer, candidates)
			default:
				log.Printf("browser_media reason=recovery_claim_denied http=%d", status)
				return nil, "", false
			}
		}
	}
}

func deadlineMin(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func (station *stationSession) prepareCandidate(call, recovery context.Context, msg voicewire.BrowserRecoveryMessage,
	offer voicewire.BrowserRecoveryOffer, results chan<- recoveryCandidate,
) {
	setup, cancel := context.WithDeadline(recovery, offer.Deadline)
	defer cancel()
	peer, err := newBrowserPeer(call, station.api, station.media)
	if err != nil {
		log.Print("browser_media reason=recovery_peer_create_failed")
		return
	}
	transferred := false
	defer func() {
		if !transferred {
			peer.close()
		}
	}()
	msg.RequestID = offer.RequestID
	msg.Answer = negotiate(setup, peer.pc, offer.Offer)
	if msg.Answer == "" {
		return
	}
	if status := station.ingress.post(setup, voicewire.BrowserRecoveryResultPath, msg, nil); status != noContent {
		log.Printf("browser_media reason=recovery_result_denied http=%d", status)
		return
	}
	if !waitReady(setup, peer.pc, peer.sender) {
		log.Print("browser_media reason=recovery_peer_not_ready")
		return
	}
	select {
	case <-setup.Done():
	case results <- recoveryCandidate{peer, offer.RequestID, offer.Deadline}:
		transferred = true
	}
}
