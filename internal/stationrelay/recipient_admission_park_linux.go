package stationrelay

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"projectpoutinev2/internal/localsip"
)

// ReadAndParkRecipientAdmission binds before the exact V4 admission scope is
// installed. This reader can answer only with a Park-purpose native receipt.
func ReadAndParkRecipientAdmission(ctx context.Context, ready func(), receiveScope func(context.Context) (RecipientAdmissionScope, error),
	report func(RecipientAdmissionReceipt) error) error {
	return readAndParkRecipientAdmission(ctx, ready, receiveScope, report, nil, nil, false, nil)
}

func ReadAndParkRecipientBridgeMedia(ctx context.Context, ready func(), receiveScope func(context.Context) (RecipientAdmissionScope, error),
	report func(RecipientAdmissionReceipt) error, observed func(int), openReporter func() (*PhysicalPickupMediaReporter, error), oneWay bool) error {
	if observed == nil || openReporter == nil {
		return errors.New("recipient Park media observer is unavailable")
	}
	return readAndParkRecipientAdmission(ctx, ready, receiveScope, report, observed, openReporter, oneWay, nil)
}

func ReadAndParkRecipientBridgeMediaWithPeerBye(ctx context.Context, ready func(), receiveScope func(context.Context) (RecipientAdmissionScope, error),
	report func(RecipientAdmissionReceipt) error, observed func(int), openReporter func() (*PhysicalPickupMediaReporter, error),
	confirmed func(uint32)) error {
	if observed == nil || openReporter == nil || confirmed == nil {
		return errors.New("recipient peer BYE requires its exact media and acknowledgement observers")
	}
	return readAndParkRecipientAdmission(ctx, ready, receiveScope, report, observed, openReporter, false, confirmed)
}

func readAndParkRecipientAdmission(ctx context.Context, ready func(), receiveScope func(context.Context) (RecipientAdmissionScope, error),
	report func(RecipientAdmissionReceipt) error, mediaObserved func(int), openReporter func() (*PhysicalPickupMediaReporter, error),
	oneWay bool, peerBye func(uint32)) error {
	if os.Geteuid() != recipientAdmissionReaderUID || ready == nil || receiveScope == nil || report == nil {
		return errors.New("recipient Park reader prerequisites are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	conn, err := openTimestampedRecipientSocket()
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	rtp, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		return err
	}
	defer rtp.Close()
	ready()
	scope, err := receiveScope(ctx)
	if err != nil || !scope.Valid() || !time.Now().Before(scope.EffectiveDeadline) {
		return errors.New("recipient Park reader scope is unavailable")
	}
	admission, cancelAdmission := context.WithDeadline(ctx, scope.EffectiveDeadline)
	defer cancelAdmission()
	if err := conn.SetDeadline(scope.EffectiveDeadline); err != nil {
		return err
	}
	packet, ns, err := readTimestampedRecipientDatagram(conn)
	if err != nil || admission.Err() != nil || !validRecipientKernelTime(scope, ns) {
		return errors.New("recipient Park reader lacked a timely loopback datagram")
	}
	invite, err := parseRecipientAdmissionSIP(scope, packet)
	if err != nil || invite.method != "INVITE" {
		return errors.New("recipient Park reader did not receive the exact SIP INVITE")
	}
	var peerContact string
	if peerBye != nil {
		peerContact, err = recipientPeerByeContact(packet)
		if err != nil {
			return err
		}
	}
	var mediaPort int
	if mediaObserved != nil {
		_, offer, _ := strings.Cut(string(packet), "\r\n\r\n")
		mediaPort, err = localsip.LoopbackPCMUOfferPort(offer)
		if err != nil {
			return err
		}
	}
	receipt, err := submitRecipientAdmissionPacket(admission, scope, invite, packet, ns, 2, recipientParkDomain)
	if err != nil {
		return err
	}
	var mediaReporter *PhysicalPickupMediaReporter
	if openReporter != nil {
		mediaReporter, err = openReporter()
		if err != nil {
			return err
		}
		if oneWay && mediaReporter == nil {
			return errors.New("recipient one-way mode requires exact pickup media credentials")
		}
		if peerBye != nil && mediaReporter == nil {
			return errors.New("recipient peer BYE requires exact pickup media credentials")
		}
	}
	connectedMedia, err := newRecipientConnectedMedia(rtp, mediaReporter, oneWay)
	if err != nil {
		return err
	}
	if admission.Err() != nil || !scope.EffectiveDeadline.After(time.Now()) {
		return errors.New("recipient Park final response window closed")
	}
	finalTo := invite.to + ";tag=recipient-park-" + scope.Nonce
	response := recipientParkResponse(invite, finalTo, int(rtp.LocalAddr().(*net.UDPAddr).Port))
	if err := writeRecipientSIPBytes(conn, response); err != nil {
		return err
	}
	cancelAdmission()
	if err := report(receipt); err != nil {
		return err
	}
	if mediaObserved != nil {
		media, cancel := context.WithCancel(ctx)
		defer cancel()
		if mediaReporter != nil {
			mediaDone := make(chan struct{})
			var mediaErr error
			started := false
			onACK := func() {
				started = true
				mediaScope := PhysicalPickupMediaScope{
					Attempt: scope.Attempt, Runtime: scope.Runtime, SwitchCore: scope.SwitchCore, AdapterBoot: scope.AdapterBoot,
					Station: scope.Station, Recipient: scope.Recipient, Nonce: scope.Nonce, Deadline: scope.OriginalDeadline,
				}
				if connectedMedia != nil {
					go connectedMedia.loadPlan(media, mediaScope)
				}
				go runRecipientBridgeMedia(media, rtp, mediaPort, mediaObserved, mediaReporter, oneWay, connectedMedia)
				go func() {
					mediaErr = mediaReporter.Run(media, mediaScope, nil)
					close(mediaDone)
				}()
			}
			var drainErr error
			if peerBye != nil {
				drainErr = drainRecipientParkPeerBye(ctx, conn, scope, invite, packet, response, finalTo, peerContact,
					onACK, mediaDone, func() error { return mediaErr }, peerBye)
			} else {
				drainErr = drainRecipientParkDialog(ctx, conn, scope, invite, packet, response, finalTo, onACK)
			}
			cancel()
			if started {
				<-mediaDone
				return errors.Join(drainErr, mediaErr)
			}
			return drainErr
		}
		go runRecipientBridgeMedia(media, rtp, mediaPort, mediaObserved, nil, false, nil)
	}
	return drainRecipientParkDialog(ctx, conn, scope, invite, packet, response, finalTo, nil)
}

func recipientParkResponse(invite recipientAdmissionSIP, to string, port int) []byte {
	const headers = "Contact: <sip:recipient@127.0.0.1:5078>\r\nContent-Type: application/sdp\r\n"
	sdp := fmt.Sprintf("v=0\r\no=recipient 1 1 IN IP4 127.0.0.1\r\ns=Local callback\r\nc=IN IP4 127.0.0.1\r\n"+
		"t=0 0\r\nm=audio %d RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=ptime:20\r\na=sendrecv\r\n", port)
	return recipientSIPResponse(invite, "200 OK", to, headers, sdp)
}

func drainRecipientParkDialog(ctx context.Context, conn *net.UDPConn, scope RecipientAdmissionScope, original recipientAdmissionSIP,
	invite, response []byte, finalTo string, onACK func()) error {
	deadline := scope.OriginalDeadline.Add(2 * time.Second)
	if parent, ok := ctx.Deadline(); ok && parent.Before(deadline) {
		deadline = parent
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	acknowledged := false
	for range 12 {
		packet, _, err := readTimestampedRecipientDatagram(conn)
		if err != nil || ctx.Err() != nil {
			return errors.New("recipient Park dialog ended before exact BYE")
		}
		message, err := parseRecipientAdmissionSIP(scope, packet)
		if err != nil || message.from != original.from {
			return errors.New("recipient Park activity changed the exact dialog")
		}
		switch {
		case message.method == "INVITE" && bytes.Equal(invite, packet):
			if acknowledged || !scope.EffectiveDeadline.After(time.Now()) {
				continue
			}
			if err := conn.SetWriteDeadline(scope.EffectiveDeadline); err != nil {
				return err
			}
			if err := writeRecipientSIPBytes(conn, response); err != nil {
				return err
			}
			if err := conn.SetWriteDeadline(deadline); err != nil {
				return err
			}
		case message.method == "ACK" && message.to == finalTo &&
			message.cseq == original.cseq && message.branch != original.branch:
			if !acknowledged && onACK != nil {
				onACK()
			}
			acknowledged = true
		case message.method == "BYE" && acknowledged && message.to == finalTo &&
			message.cseq > original.cseq && message.branch != original.branch:
			return writeRecipientSIP(conn, message, "200 OK", finalTo)
		default:
			return errors.New("recipient Park expected an ACK and BYE on the exact original dialog")
		}
	}
	return errors.New("recipient Park dialog exceeded its datagram budget")
}
