package main

import (
	"encoding/binary"
	"strings"
	"testing"
)

func TestContactOnlyAllowsTheFixture(t *testing.T) {
	for _, valid := range []string{"<sip:7001@127.0.0.1:5060;transport=udp>", "sip:127.0.0.1"} {
		if _, ok := responseContact(valid); !ok {
			t.Errorf("rejected loopback response contact %q", valid)
		}
	}
	for _, invalid := range []string{
		"<sip:7001@127.0.0.1:5061>", "<sip:7001@127.0.0.2:5060>",
		"<sip:7001@127.0.0.1:5060;maddr=192.0.2.10>", "<sip:7001@192.0.2.10>",
		"<sip:7001@127.0.0.1>,<sip:7001@192.0.2.10>", "<sips:7001@127.0.0.1>",
	} {
		if _, ok := responseContact(invalid); ok {
			t.Errorf("accepted unsupported response contact %q", invalid)
		}
	}
}

func TestSwitchByeMustMatchTheEstablishedParkDialog(t *testing.T) {
	dialog := sipDialog{localPort: 34901, id: "fixture@127.0.0.1", from: "localtag",
		remoteTo: "<sip:7002@127.0.0.1:5060>;tag=remotetag"}
	const request = "BYE sip:mediaqa@127.0.0.1:34901;transport=udp SIP/2.0\r\n" +
		"Via: SIP/2.0/UDP 127.0.0.1:5060;branch=z9hG4bK-fixture\r\n" +
		"From: <sip:7002@127.0.0.1:5060>;tag=remotetag\r\nTo: <sip:mediaqa@127.0.0.1>;tag=localtag\r\n" +
		"Call-ID: fixture@127.0.0.1\r\nCSeq: 172 BYE\r\nContent-Length: 0\r\n\r\n"
	if reply, mismatch := dialog.remoteByeReply([]byte(request)); mismatch != "" {
		t.Fatal("did not accept the matching switch BYE")
	} else if parsed, valid := parseReply(reply); !valid || parsed.code != 200 || parsed.one("cseq") != "172 BYE" ||
		parsed.one("call-id") != dialog.id {
		t.Fatal("did not construct the matching 200 response")
	}
	for _, mutate := range [][2]string{
		{"34901", "34902"},
		{"127.0.0.1:5060;branch", "192.0.2.8:5060;branch"},
		{"remotetag\r\n", "othertag\r\n"},
		{"localtag\r\n", "othertag\r\n"},
		{"fixture@127.0.0.1\r\n", "other@127.0.0.1\r\n"},
		{"172 BYE", "172 INVITE"},
	} {
		if _, mismatch := dialog.remoteByeReply([]byte(strings.Replace(request, mutate[0], mutate[1], 1))); mismatch == "" {
			t.Errorf("accepted a BYE with changed value %s", mutate[1])
		}
	}
}

func TestReplyLengthAndDialogCorrelation(t *testing.T) {
	const header = "SIP/2.0 200 OK\r\nVia: SIP/2.0/UDP 127.0.0.1:5080;branch=z9hG4bK-test;rport=5080\r\n" +
		"f: <sip:mediaqa@127.0.0.1>;tag=from\r\nTo: <sip:7001@127.0.0.1>;tag=to\r\ni: test@127.0.0.1\r\nCSeq: 1 INVITE\r\n"
	reply, ok := parseReply([]byte(header + "Content-Length: 3\r\n\r\nabc"))
	dialog := sipDialog{id: "test@127.0.0.1", from: "from"}
	if !ok || !dialog.matches(reply, "INVITE", "z9hG4bK-test", 1) || dialog.matches(reply, "BYE", "z9hG4bK-test", 1) ||
		dialog.matches(reply, "INVITE", "z9hG4bK-wrong", 1) {
		t.Fatal("reply was accepted for an unrelated transaction or rejected for its own transaction")
	}
	for _, malformed := range []string{"Content-Length: 2\r\n\r\nabc", "l: 3\r\nContent-Length: 3\r\n\r\nabc"} {
		if _, ok := parseReply([]byte(header + malformed)); ok {
			t.Errorf("accepted invalid or duplicate content length: %q", malformed)
		}
	}
}

func TestSDPOnlyAllowsLoopbackPCMU(t *testing.T) {
	const valid = "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio 16386 RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\n"
	if port, err := mediaPort(valid); err != nil || port != 16386 {
		t.Fatalf("accepted fixture returned %d, %v", port, err)
	}
	for _, invalid := range []string{
		valid + "c=IN IP4 192.0.2.10\r\n", valid + "a=recvonly\r\n", valid + "a=rtpmap:0 PCMA/8000\r\n",
		"c=IN IP4 127.0.0.1\r\nm=audio 5060 RTP/AVP 0\r\n", "c=IN IP4 127.0.0.1\r\nm=audio 16384 RTP/AVP 8\r\n",
	} {
		if _, err := mediaPort(invalid); err == nil {
			t.Errorf("accepted unsupported SDP %q", invalid)
		}
	}
}

func TestRTPParsesHeaderAndExactSamples(t *testing.T) {
	var seed [32]byte
	payload := samples(seed, 0)
	if payload == samples(seed, 1) {
		t.Fatal("different frame indexes generated identical sample patterns")
	}
	// A CSRC, one extension word and two bytes of padding surround the samples.
	packet := make([]byte, 24+samplesPerRTP+2)
	packet[0], packet[1] = 0xb1, 0x80
	binary.BigEndian.PutUint16(packet[2:], 65535)
	binary.BigEndian.PutUint32(packet[4:], 160)
	binary.BigEndian.PutUint32(packet[8:], 41)
	binary.BigEndian.PutUint16(packet[18:], 1)
	copy(packet[24:], payload[:])
	packet[len(packet)-1] = 2
	frame, ok := parseRTP(packet)
	if !ok || frame.sequence != 65535 || frame.timestamp != 160 || frame.ssrc != 41 || string(frame.samples) != string(payload[:]) {
		t.Fatal("RTP header parsing did not preserve the exact PCMU sample bytes")
	}
	binary.BigEndian.PutUint16(packet[18:], 65535)
	if _, ok := parseRTP(packet); ok {
		t.Fatal("accepted a truncated RTP extension")
	}
}
