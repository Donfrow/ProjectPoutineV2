//go:build linux && securepauseqa && timedivrqa

package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

// Negotiate PCMU and RFC 4733. Leave the socket reader to the speech check.
func startResolutionCall(t *testing.T, ctx context.Context, events <-chan timedIVREvent) *timedIVRCall {
	t.Helper()
	openSocket := func() *net.UDPConn {
		conn, err := net.ListenUDP("udp4", qaLoopback(0))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	call := &timedIVRCall{sip: openSocket(), rtp: openSocket(), callID: qaCallbackUUID(t) + "@127.0.0.1",
		inviteBranch: "z9hG4bK-" + qaCallbackUUID(t), to: "<" + timedIVRTarget + ">", target: timedIVRTarget,
		digitRequests: make(chan chan timedIVRDigit, 1)}
	call.contact = fmt.Sprintf("<sip:timed-ivr@127.0.0.1:%d>", call.sip.LocalAddr().(*net.UDPAddr).Port)
	call.from = call.contact + ";tag=" + qaCallbackUUID(t)
	sdp := fmt.Sprintf("v=0\r\no=timed-ivr 1 1 IN IP4 127.0.0.1\r\ns=Timed IVR\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\n"+
		"m=audio %d RTP/AVP 0 %d\r\na=rtpmap:0 PCMU/8000\r\na=rtpmap:%d telephone-event/8000\r\na=fmtp:%d 0-15\r\na=ptime:20\r\na=sendrecv\r\n",
		call.rtp.LocalAddr().(*net.UDPAddr).Port, timedIVRDTMF, timedIVRDTMF, timedIVRDTMF)
	call.started = time.Now()
	call.send(t, "INVITE", call.inviteBranch, 1, sdp)
	head, body := call.reply(t, "INVITE", call.inviteBranch, 1)
	call.to = head["to"]
	if qaCallbackSIPParameter(call.to, "tag") == "" {
		t.Fatal("timed IVR received an untagged SIP answer")
	}
	call.target = timedIVRContact(t, head["contact"])
	call.send(t, "ACK", "z9hG4bK-"+qaCallbackUUID(t), 1, "")
	call.peer = qaLoopback(timedIVRPeerPort(t, body))
	media, cancel := context.WithCancel(ctx)
	call.stopMedia = cancel
	go call.sendMedia(media)
	call.park = call.awaitNative(t, ctx, events, "CHANNEL_PARK", "")
	return call
}

func TestResolutionSurveySIP(t *testing.T) {
	if os.Getenv("V2_VOICE_SECURE_PAUSE_QA") != "1" {
		t.Skip("isolated native switch only")
	}
	pw := os.Getenv("V2_VOICE_SECURE_PAUSE_QA_PASSWORD")
	if os.Geteuid() != 65532 || !eslValidPassword(pw) {
		t.Fatal("isolated fixture required")
	}
	prompt, err := os.ReadFile("/voice-config/resolved.PCMU")
	if err != nil || len(prompt) < 8000 {
		t.Fatal("missing prompt")
	}
	for _, want := range []string{"1", "timeout"} {
		if !t.Run(want, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 23*time.Second)
			defer cancel()
			qaWait(t, ctx, 1200*time.Millisecond)
			events := qaHoldEvents(t, ctx, pw)
			c := startResolutionCall(t, ctx, timedIVREvents(t, ctx, pw))
			defer c.close()
			a := qaTransferEvent(t, ctx, events, "survey admission", func(e qaNativeTransferEvent) bool {
				return e.parked("voice-switch", "7003", eslAdmissionID) && e.leg == c.park.fields["Unique-ID"]
			})
			// A failed assertion must not leave a parked survey running during
			// the next test. Never initiate a hangup on the successful path.
			defer func() {
				if !t.Failed() {
					return
				}
				cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
				defer stop()
				trial := qaCallbackTrial{t: t, ctx: cleanup, password: pw}
				if trial.api("uuid_exists "+a.leg) == "true" {
					trial.api("uuid_kill " + a.leg + " NORMAL_CLEARING")
					for trial.api("uuid_exists "+a.leg) == "true" {
						qaWait(t, cleanup, 20*time.Millisecond)
					}
				}
			}()
			qaWait(t, ctx, 1200*time.Millisecond)
			code, digest := qaStationCode(t)
			agent, _, bye := qaOpenHeldStation(t, ctx, code)
			b := qaTransferEvent(t, ctx, events, "survey station", func(e qaNativeTransferEvent) bool {
				return e.parked("voice-switch", "7004", eslStationID) && e.core == a.core && e.digest == digest
			})
			qaBridgeTransferLegs(t, ctx, pw, a.leg, b.leg, eslAdmissionID)
			qaTransferEvent(t, ctx, events, "survey bridge", func(e qaNativeTransferEvent) bool { return e.bridge(a, b) })
			conn, reader, err := qaESL(ctx, pw)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if eslCommand(conn, reader, "event json CHANNEL_HANGUP_COMPLETE\n\n") != nil || conn.SetDeadline(time.Now().Add(18*time.Second)) != nil {
				t.Fatal("subscribe")
			}
			q := qaCallbackTrial{t: t, ctx: ctx, password: pw}
			qaWait(t, ctx, 250*time.Millisecond)
			start := time.Now()
			if !strings.HasPrefix(q.api(endEffect(voicewire.EndCommand{BridgeCommand: voicewire.BridgeCommand{Caller: a.leg}, Survey: true})), "+OK") {
				t.Fatal("transfer failed")
			}
			qaAwaitHoldBye(t, ctx, bye)
			agent.cancel()
			// Station BYE and the caller's new dialplan run independently.
			// Wait for the actual marker on this UUID, without extending the
			// absolute caller deadline or treating an absent leg as success.
			for until := time.Now().Add(time.Second); ; {
				marker := q.api("uuid_getvar " + a.leg + " poutine_voice_observer")
				if marker == "v2-survey" {
					break
				}
				if !time.Now().Before(until) || q.api("uuid_exists "+a.leg) != "true" {
					t.Fatal("missing live survey after station release")
				}
				qaWait(t, ctx, 20*time.Millisecond)
			}
			// Drop all queued pre-transfer frames. Count only distinct speech
			// frames matching the deployed prompt, never the former station.
			qaDrainNativeRTP(c.rtp)
			var buf [8192]byte
			c.rtp.SetReadDeadline(time.Now().Add(3 * time.Second))
			heard := make(map[int]bool)
			for len(heard) < 12 {
				n, peer, err := c.rtp.ReadFromUDP(buf[:])
				if err != nil {
					t.Fatal("no survey audio", err)
				}
				if n != 172 || peer.Port != c.peer.Port || !peer.IP.Equal(c.peer.IP) || buf[1]&127 != 0 {
					continue
				}
				loud := 0
				for _, u := range buf[12:n] {
					if u&127 < 95 {
						loud++
					}
				}
				if loud > 15 {
					if offset := bytes.Index(prompt, buf[12:n]); offset >= 0 {
						heard[offset] = true
					}
				}
				if time.Since(start) > 4*time.Second {
					t.Fatal("missing survey prompt")
				}
			}
			if want == "1" {
				sent := make(chan timedIVRDigit, 1)
				c.digitRequests <- sent
				select {
				case <-sent:
				case <-ctx.Done():
					t.Fatal("DTMF not sent")
				}
			}
			c.sip.SetReadDeadline(start.Add(17 * time.Second))
			n, from, err := c.sip.ReadFromUDP(buf[:])
			if err != nil || from.String() != "127.0.0.1:5060" || !strings.HasPrefix(string(buf[:n]), "BYE ") {
				t.Fatal("missing caller BYE", err)
			}
			fields := map[string]string{}
			for _, line := range strings.Split(string(buf[:n]), "\r\n") {
				if k, v, ok := strings.Cut(line, ":"); ok {
					fields[strings.ToLower(k)] = strings.TrimSpace(v)
				}
			}
			if fields["call-id"] != c.callID || !strings.HasSuffix(fields["cseq"], " BYE") {
				t.Fatal("wrong dialog")
			}
			reply := fmt.Sprintf("SIP/2.0 200 OK\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\nContent-Length: 0\r\n\r\n", fields["via"], fields["from"], fields["to"], c.callID, fields["cseq"])
			if _, err = c.sip.WriteToUDP([]byte(reply), from); err != nil {
				t.Fatal(err)
			}
			for {
				frame, err := readESLFrame(reader)
				if err != nil {
					t.Fatal(err)
				}
				event, err := decodeESLEvent(frame.body)
				if err != nil {
					t.Fatal(err)
				}
				if event.LegID == a.leg {
					if event.Survey != want || event.Kind != "hangup" || event.CoreID != a.core {
						t.Fatalf("terminal kind %q, outcome %q", event.Kind, event.Survey)
					}
					break
				}
			}
			elapsed := time.Since(start)
			if want == "timeout" && elapsed < 9*time.Second {
				t.Fatal("premature timeout")
			}
			t.Logf("caller released after %s", elapsed)
		}) {
			return
		}
	}
	t.Log("RESOLUTION_SURVEY_SIP_VERIFIED")
}
