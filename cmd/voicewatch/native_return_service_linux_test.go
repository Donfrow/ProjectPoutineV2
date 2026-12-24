//go:build linux && securepauseqa

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"projectpoutinev2/internal/localsip"
	vm "projectpoutinev2/internal/voicemailreturn"
	"projectpoutinev2/internal/wirejson"
	"testing"
	"time"
)

type returnQAExchange func(vm.Exchange) vm.Permit

func (x returnQAExchange) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	var e vm.Exchange
	data, err := io.ReadAll(io.LimitReader(r.Body, 2048))
	if err != nil || !wirejson.Decode(data, &e) || !e.Valid() {
		return nil, io.ErrUnexpectedEOF
	}
	body, err := json.Marshal(x(e))
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body)), Header: make(http.Header)}, nil
}

// Only the authenticated platform exchange is substituted. The worker,
// loopback recipient, switch, station and both RTP directions are native.
func TestNativeServingReturn(t *testing.T) {
	if os.Getenv("V2_VOICE_SECURE_PAUSE_QA") != "1" {
		t.Skip("isolated switch only")
	}
	password := os.Getenv("V2_VOICE_SECURE_PAUSE_QA_PASSWORD")
	if !eslValidPassword(password) || os.Geteuid() != 65532 {
		t.Fatal("disposable switch identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 14*time.Second)
	defer cancel()
	q := &qaCallbackTrial{t: t, ctx: ctx, password: password, events: qaCallbackNativeEvents(t, ctx, password)}
	type incoming struct {
		raw string
		rtp *net.UDPConn
	}
	invite := make(chan incoming, 1)
	done := make(chan error, 1)
	go func() { done <- serveReturnObserved(true, func(s string, c *net.UDPConn) { invite <- incoming{s, c} }) }()
	qaWait(t, ctx, 1100*time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("recipient socket: %v", err)
	default:
	}
	p := vm.Permit{Attempt: qaCallbackUUID(t), RecipientLeg: qaCallbackUUID(t), Recipient: qaCallbackUUID(t), State: "dialing", Deadline: time.Now().Add(4 * time.Second)}
	claim := vm.Exchange{Binding: qaCallbackUUID(t), Observation: qaCallbackUUID(t)}
	var agent, recipient qaCallbackNative
	defer func() {
		if !t.Failed() {
			return
		}
		for _, leg := range []string{agent.leg, p.RecipientLeg} {
			if eslUUID(leg) && q.api("uuid_exists "+leg) == "true" {
				q.killBridgeLeg(leg)
			}
		}
	}()
	var station, media *qaTransferLeg
	client := &http.Client{Transport: returnQAExchange(func(e vm.Exchange) vm.Permit {
		if e.Attempt != p.Attempt || e.RecipientLeg != p.RecipientLeg || e.Binding != claim.Binding || e.Observation != claim.Observation {
			t.Fatal("wrong native return identity")
		}
		switch e.Result {
		case "waiting":
			if p.State != "dialing" {
				t.Fatal("repeated dial")
			}
			p.State = "waiting"
			p.Deadline = time.Now().Add(5 * time.Second)
			select {
			case packet := <-invite:
				req, err := qaParseCallbackSIPRequest(packet.raw, time.Now(), 5060)
				if err != nil || req.callID != p.RecipientLeg || req.target != "sip:recipient-"+p.Recipient+"@127.0.0.1:5091" {
					t.Fatalf("unbound dial %v", err)
				}
				r := &qaCallbackRecipient{rtp: packet.rtp, invite: req}
				media = r.media(t, ctx, req, 60)
			case <-ctx.Done():
				t.Fatal("missing SIP invite")
			}
			recipient = q.await("recipient park", func(v qaCallbackNative) bool {
				return v.leg == p.RecipientLeg && v.kind == "CHANNEL_PARK" && v.marker == "v2-voicemail-return"
			})
		case "poll":
			if media == nil || p.State != "waiting" {
				t.Fatal("premature station")
			}
			cue, stop := context.WithTimeout(ctx, time.Second)
			defer stop()
			if !qaHearVoicemailCue(media.rtp, media.peer, cue) {
				t.Fatal("recipient wait tone missing")
			}
			qaWait(t, ctx, time.Second)
			code, digest := qaStationCode(t)
			station = qaOpenTransferLeg(t, ctx, localsip.Station, code, 61)
			agent = q.await("station park", func(v qaCallbackNative) bool {
				return v.parked("voice-switch", "7004", eslStationID) && v.core == recipient.core && v.digest == digest
			})
			if agent.at.Before(recipient.at) || agent.leg == recipient.leg {
				t.Fatal("wrong order")
			}
			p.Station, p.State = agent.leg, "joining"
		case "connected":
			if e.Station != agent.leg || p.State != "joining" || !time.Now().Before(p.Deadline) {
				t.Fatal("late or foreign pickup")
			}
			p.State = "connected"
		default:
			t.Fatalf("unexpected return result %s", e.Result)
		}
		return p
	})}
	runReturn(ctx, client, password, claim, p)
	if p.State != "connected" {
		t.Fatal("missing confirmed pickup")
	}
	q.await("exact bridge", func(v qaCallbackNative) bool {
		return v.bridge(recipient.qaNativeTransferEvent, agent.qaNativeTransferEvent)
	})
	qaVerifyTransferMedia(t, ctx, media, station)
	if err := station.sip.TerminateConfirmed(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("missing recipient BYE")
	}
	q.await("recipient release", func(v qaCallbackNative) bool { return v.leg == p.RecipientLeg && v.kind == "CHANNEL_HANGUP_COMPLETE" })
	t.Log("NATIVE_SERVING_RETURN_VERIFIED")
}
