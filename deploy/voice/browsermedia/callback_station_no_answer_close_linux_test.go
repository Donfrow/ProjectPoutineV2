package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/localsip"
)

func testStationCloseInput() (callbackStationPlan, callbackStationNoAnswerClose) {
	plan := callbackStationPlan{
		Tenant: "3c292085-5d28-4040-8c85-e33ac9d82569", Runtime: "a347c389-da97-4840-afe5-40e3af45e7d6",
		Attempt: "a5652660-cc15-4e9e-870e-7b530a0d4828", SwitchCore: "411dc987-8424-43bc-84b9-b7ddcd250960",
		AdapterBoot: "fe64ed54-c0ba-4bb0-9ef2-6767a202c865", Nonce: "825c4e21-40cb-49ce-9d1a-d931099b8018",
		Deadline: time.Now().UTC().Truncate(time.Microsecond).Add(4 * time.Second), ConnectedLease: true,
	}
	return plan, callbackStationNoAnswerClose{Tenant: plan.Tenant, Runtime: plan.Runtime,
		Attempt: plan.Attempt, SwitchCore: plan.SwitchCore, AdapterBoot: plan.AdapterBoot, BrowserNonce: plan.Nonce,
		RecipientReceiptDigest: strings.Repeat("a", 64), CloseUntil: plan.Deadline.Add(-time.Second)}
}

func stationCloseTestFrame(t *testing.T, close callbackStationNoAnswerClose) []byte {
	t.Helper()
	body, err := json.Marshal(close)
	if err != nil {
		t.Fatal(err)
	}
	return append(body, '\n')
}

func TestCallbackStationNoAnswerCloseFrame(t *testing.T) {
	plan, command := testStationCloseInput()
	valid := stationCloseTestFrame(t, command)
	if got, err := readCallbackStationNoAnswerClose(bytes.NewReader(valid), plan); err != nil || got != command {
		t.Fatalf("exact frame mismatch: %v", err)
	}
	for name, invalid := range map[string][]byte{
		"missing frame": nil, "missing LF": valid[:len(valid)-1], "noncanonical": append([]byte(" "), valid...),
		"more than one command": bytes.Repeat(valid, 2), "oversized": bytes.Repeat([]byte("x"), 1025),
		"unknown field":    []byte("{\"unexpected\":true," + string(valid[1:])),
		"duplicate tenant": []byte("{\"tenant\":\"" + command.Tenant + "\"," + string(valid[1:])),
		"another core":     bytes.Replace(valid, []byte(plan.SwitchCore), []byte(plan.Attempt), 1),
		"another nonce":    bytes.Replace(valid, []byte(plan.Nonce), []byte(plan.Attempt), 1),
		"unbound digest":   bytes.Replace(valid, []byte(command.RecipientReceiptDigest), []byte(strings.Repeat("0", 64)), 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := readCallbackStationNoAnswerClose(bytes.NewReader(invalid), plan); err == nil {
				t.Fatal("unexpected frame accepted")
			}
		})
	}
	command.CloseUntil = plan.Deadline.Add(time.Microsecond)
	if _, err := readCallbackStationNoAnswerClose(bytes.NewReader(stationCloseTestFrame(t, command)), plan); err == nil {
		t.Fatal("command extended the original closing window")
	}
	if enabled, err := callbackStationNoAnswerMode("1", plan); err != nil || !enabled {
		t.Fatal("exact protected mode was rejected")
	}
	if _, err := callbackStationNoAnswerMode("", plan); err == nil {
		t.Fatal("ordinary mode accepted no-answer authority")
	}
	plan.SwitchCore = ""
	if _, err := callbackStationNoAnswerMode("1", plan); err == nil {
		t.Fatal("no-answer mode accepted an ordinary provision")
	}
	if enabled, err := callbackStationNoAnswerMode("", plan); err != nil || enabled {
		t.Fatal("ordinary unmodified mode was rejected")
	}
}

func TestCallbackStationNoAnswerOriginalDialogUDP(t *testing.T) {
	for _, name := range []string{"exact 200", "wrong transaction", "foreign close frame", "expired frame", "lost owner", "unexpected remote BYE"} {
		t.Run(name, func(t *testing.T) {
			plan, command := testStationCloseInput()
			ctx, cancel := context.WithDeadline(t.Context(), plan.Deadline)
			defer cancel()
			switchSIP, err := net.ListenUDP("udp4", localAddress(5074))
			if err != nil {
				t.Fatal(err)
			}
			defer switchSIP.Close()
			dialog, err := localsip.NewProtectedStationDialog(plan.AdapterBoot, plan.Attempt, strings.Repeat("a", 64))
			if err != nil {
				t.Fatal(err)
			}
			defer dialog.CloseProtectedStation()
			finished := make(chan error, 1)
			go func() { _, err := dialog.Establish(ctx, 5080); finished <- err }()
			invite := readStationCloseTestSIP(t, switchSIP, time.Second)
			if !strings.HasPrefix(invite, "INVITE sip:7004@127.0.0.1:5074 SIP/2.0\r\n") {
				t.Fatalf("unexpected INVITE: %s", invite)
			}
			contact := "sip:freeswitch@127.0.0.1:5074;transport=udp"
			const sdp = "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio 16386 RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\n"
			sendStationCloseTestSIP(t, switchSIP, stationCloseTestResponse(invite, stationCloseTestHeader(invite, "To")+";tag=recipient-a",
				"Contact: <"+contact+">\r\nContent-Type: application/sdp\r\n", sdp))
			if err := <-finished; err != nil {
				t.Fatal(err)
			}
			ack := readStationCloseTestSIP(t, switchSIP, time.Second)
			if !strings.HasPrefix(ack, "ACK "+contact+" SIP/2.0\r\n") || stationCloseTestHeader(ack, "CSeq") != "1 ACK" {
				t.Fatal("ordinary original ACK did not use the exact protected contact")
			}
			if name == "foreign close frame" {
				command.BrowserNonce = plan.Runtime
			}
			if name == "expired frame" {
				command.CloseUntil = time.Now().UTC().Truncate(time.Microsecond).Add(-time.Millisecond)
			}
			input, writer := io.Pipe()
			defer input.Close()
			defer writer.Close()
			var output bytes.Buffer
			go func() {
				finished <- runCallbackStationNoAnswerClose(ctx, dialog, input, &output, plan, func() bool { return name != "lost owner" })
			}()
			if name == "unexpected remote BYE" {
				remote := fmt.Sprintf("BYE sip:agent@127.0.0.1:5076 SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:5074;branch=z9hG4bK-remote\r\nFrom: %s;tag=recipient-a\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: 9 BYE\r\nContent-Length: 0\r\n\r\n",
					stationCloseTestHeader(invite, "To"), stationCloseTestHeader(invite, "From"), stationCloseTestHeader(invite, "Call-ID"))
				sendStationCloseTestSIP(t, switchSIP, remote)
				if reply := readStationCloseTestSIP(t, switchSIP, time.Second); !strings.HasPrefix(reply, "SIP/2.0 200 OK") {
					t.Fatal("expected a compliant response to the peer's BYE")
				}
			} else {
				frame := stationCloseTestFrame(t, command)
				go func() { _, _ = writer.Write(frame); _ = writer.Close() }()
			}
			if name == "exact 200" || name == "wrong transaction" {
				bye := readStationCloseTestSIP(t, switchSIP, time.Second)
				if !strings.HasPrefix(bye, "BYE "+contact+" SIP/2.0\r\n") || stationCloseTestHeader(bye, "CSeq") != "2 BYE" ||
					stationCloseTestHeader(bye, "Call-ID") != stationCloseTestHeader(invite, "Call-ID") ||
					stationCloseTestHeader(bye, "From") != stationCloseTestHeader(invite, "From") ||
					stationCloseTestHeader(bye, "To") != stationCloseTestHeader(invite, "To")+";tag=recipient-a" ||
					strings.Contains(bye, strings.Repeat("a", 64)) {
					t.Fatal("authorized close did not use the original dialog with a fresh BYE transaction")
				}
				reply := stationCloseTestResponse(bye, stationCloseTestHeader(bye, "To"), "", "")
				if name == "wrong transaction" {
					reply = strings.Replace(reply, "CSeq: 2 BYE", "CSeq: 3 BYE", 1)
				}
				sendStationCloseTestSIP(t, switchSIP, reply)
			}
			if err := <-finished; name == "exact 200" {
				if err != nil || output.String() != "STATION_BROWSER_NO_ANSWER_CLOSE_CONFIRMED "+plan.Attempt+" "+plan.Nonce+" "+command.RecipientReceiptDigest+"\n" {
					t.Fatalf("missing exact close acknowledgment: %v %q", err, output.String())
				}
			} else if err == nil || output.Len() != 0 {
				t.Fatalf("nonmatching close produced confirmation: %v", err)
			}
			if name == "foreign close frame" || name == "expired frame" || name == "lost owner" || name == "unexpected remote BYE" {
				_ = switchSIP.SetReadDeadline(time.Now().Add(30 * time.Millisecond))
				if n, address, err := switchSIP.ReadFromUDP(make([]byte, 8192)); err == nil {
					t.Fatalf("unauthorized close emitted %d bytes from %s", n, address)
				}
			}
		})
	}
}

func stationCloseTestHeader(packet, name string) string {
	for _, line := range strings.Split(packet, "\r\n") {
		if value, has := strings.CutPrefix(line, name+": "); has {
			return value
		}
	}
	return ""
}

func stationCloseTestResponse(packet, to, extra, body string) string {
	return fmt.Sprintf("SIP/2.0 200 OK\r\nVia: %s\r\nFrom: %s\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: %s\r\n%sContent-Length: %d\r\n\r\n%s",
		stationCloseTestHeader(packet, "Via"), stationCloseTestHeader(packet, "From"), to, stationCloseTestHeader(packet, "Call-ID"),
		stationCloseTestHeader(packet, "CSeq"), extra, len(body), body)
}

func readStationCloseTestSIP(t *testing.T, server *net.UDPConn, timeout time.Duration) string {
	t.Helper()
	_ = server.SetReadDeadline(time.Now().Add(timeout))
	buffer := make([]byte, 8192)
	n, address, err := server.ReadFromUDP(buffer)
	if err != nil || address.String() != "127.0.0.1:5076" {
		t.Fatalf("expected datagram from original SIP owner: %v %v", address, err)
	}
	return string(buffer[:n])
}

func sendStationCloseTestSIP(t *testing.T, server *net.UDPConn, packet string) {
	t.Helper()
	if _, err := server.WriteToUDP([]byte(packet), localAddress(5076)); err != nil {
		t.Fatal(err)
	}
}
