package localsip

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func TestStationReinviteMaintainsExactDialogAndMediaTuple(t *testing.T) {
	dialog := Dialog{localPort: 34901, id: "fixture@127.0.0.1", from: "stationtag",
		remoteTo: "<sip:7004@127.0.0.1:5060>;tag=switchtag", initialTarget: string(Station)}
	changes, err := dialog.EnableStationHold()
	if err != nil {
		t.Fatal(err)
	}
	dialog.stationMedia.localRTP, dialog.stationMedia.peerRTP = 39991, 16384
	message := func(method, cseq, body string) []byte {
		return []byte(fmt.Sprintf("%s sip:mediaqa@127.0.0.1:34901 SIP/2.0\r\n"+
			"Via: SIP/2.0/UDP 127.0.0.1:5060;branch=z9hG4bK-fixture\r\n"+
			"From: <sip:7004@127.0.0.1:5060>;tag=switchtag\r\n"+
			"To: <sip:mediaqa@127.0.0.1>;tag=stationtag\r\nCall-ID: fixture@127.0.0.1\r\n"+
			"CSeq: %s %s\r\nContent-Type: application/sdp\r\nContent-Length: %d\r\n\r\n%s",
			method, cseq, method, len(body), body))
	}
	const sdp = "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio 16384 RTP/AVP 0 101\r\na=rtpmap:0 PCMU/8000\r\n"
	receive := func(raw []byte) []byte {
		t.Helper()
		reply, handled := dialog.remoteMediaReply(raw)
		if !handled {
			t.Fatal("recognized dialog request was not handled")
		}
		return reply
	}
	hold := message("INVITE", "21", sdp+"a=sendonly\r\n")
	if reply := receive(bytes.Replace(hold, []byte("switchtag"), []byte("other-tag"), 1)); reply != nil {
		t.Fatal("renegotiation accepted different SIP dialog identity")
	}
	if reply := string(receive(message("INVITE", "21", strings.Replace(sdp, "16384", "16386", 1)))); !strings.HasPrefix(reply, "SIP/2.0 488") {
		t.Fatal("renegotiation accepted a new switch RTP port")
	}
	reply := receive(hold)
	if !bytes.HasPrefix(reply, []byte("SIP/2.0 200 OK")) ||
		!bytes.Contains(reply, []byte("m=audio 39991 RTP/AVP 0")) ||
		!bytes.Contains(reply, []byte("a=recvonly")) || !bytes.Equal(reply, receive(hold)) {
		t.Fatal("hold did not preserve RTP and provide an idempotent inverse SDP direction")
	}
	if changedReply := receive(message("INVITE", "21", sdp+"a=sendrecv\r\n")); changedReply != nil {
		t.Fatal("altered re-INVITE replay used an existing sequence")
	}
	receive(message("ACK", "20", ""))
	if len(changes) != 0 {
		t.Fatal("stale ACK established a media direction")
	}
	receive(message("ACK", "21", ""))
	receive(message("ACK", "21", ""))
	if len(changes) != 1 || <-changes != "recvonly" {
		t.Fatal("exact ACK did not publish exactly one held media direction")
	}
	if reply := string(receive(message("INVITE", "22", sdp+"a=sendrecv\r\n"))); !strings.Contains(reply, "a=sendrecv") {
		t.Fatal("resume did not retain bidirectional SDP")
	}
	receive(message("ACK", "22", ""))
	if len(changes) != 1 || <-changes != "sendrecv" {
		t.Fatal("resume ACK did not restore the negotiated direction")
	}
}

func TestOnlyFreshStationOptsIntoNativeReinvite(t *testing.T) {
	for _, dialog := range []*Dialog{
		{initialTarget: string(Admission)},
		{initialTarget: string(Station), inviteSent: true},
	} {
		if _, err := dialog.EnableStationHold(); err == nil {
			t.Fatal("re-INVITE accepted outside a new station dialog")
		}
	}
}
