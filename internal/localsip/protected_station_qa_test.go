//go:build callbackstationqa

package localsip

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

const (
	protectedTestGeneration = "01234567-89ab-4cde-8123-456789abcdef"
	protectedTestAttempt    = "abcdef01-2345-4678-89ab-cdef01234567"
	protectedTestCapability = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	protectedTestTarget     = "sip:7004@127.0.0.1:5074"
	protectedTestContact    = "sip:freeswitch@127.0.0.1:5074;transport=udp"
	protectedTestPeerSDP    = "v=0\r\nc=IN IP4 127.0.0.1\r\nm=audio 16386 RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\n"
)

func TestProtectedStationOwnsFixedLoopbackSocket(t *testing.T) {
	for _, invalid := range []struct{ name, generation, attempt, capability string }{
		{"missing generation", "", protectedTestAttempt, protectedTestCapability},
		{"upper-case generation", strings.ToUpper(protectedTestGeneration), protectedTestAttempt, protectedTestCapability},
		{"malformed attempt", protectedTestGeneration, protectedTestAttempt + "\r\n", protectedTestCapability},
		{"nil attempt", protectedTestGeneration, "00000000-0000-0000-0000-000000000000", protectedTestCapability},
		{"short capability", protectedTestGeneration, protectedTestAttempt, protectedTestCapability[:63]},
		{"upper-case capability", protectedTestGeneration, protectedTestAttempt, strings.ToUpper(protectedTestCapability)},
		{"non-hex capability", protectedTestGeneration, protectedTestAttempt, protectedTestCapability[:63] + ";"},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			dialog, err := NewProtectedStationDialog(invalid.generation, invalid.attempt, invalid.capability)
			if dialog != nil {
				_ = dialog.CloseProtectedStation()
			}
			if err == nil || dialog != nil {
				t.Fatal("invalid credentials obtained the protected socket")
			}
		})
	}
	dialog := newProtectedTestDialog(t)
	if address, ok := dialog.conn.LocalAddr().(*net.UDPAddr); !ok || address.String() != "127.0.0.1:5076" {
		t.Fatalf("unexpected protected local UDP address: %v", dialog.conn.LocalAddr())
	}
	if peer, ok := dialog.conn.RemoteAddr().(*net.UDPAddr); !ok || peer.String() != "127.0.0.1:5074" {
		t.Fatalf("unexpected protected remote UDP address: %v", dialog.conn.RemoteAddr())
	}
	if second, err := NewProtectedStationDialog(protectedTestGeneration, protectedTestAttempt, protectedTestCapability); err == nil || second != nil {
		if second != nil {
			_ = second.CloseProtectedStation()
		}
		t.Fatal("a second protected dialog acquired the already-bound socket")
	}
	if err := dialog.CloseProtectedStation(); err != nil {
		t.Fatal(err)
	}
	_ = newProtectedTestDialog(t)
}

func TestTaggedBuildKeepsStockStationDefaults(t *testing.T) {
	conn, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	dialog := NewDialog(conn, Station)
	if err := dialog.SetStationCode("0123456789abcdef0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	invite := dialog.request("INVITE", string(Station), dialog.inviteBranch, 1, "<"+string(Station)+">", "")
	if !bytes.HasPrefix(invite, []byte("INVITE sip:7004@127.0.0.1:5060 SIP/2.0\r\n")) ||
		!bytes.Contains(invite, []byte("\r\nFrom: <sip:mediaqa@127.0.0.1>;tag=")) ||
		!bytes.Contains(invite, []byte("\r\nX-Poutine-Station: ")) || bytes.Contains(invite, []byte("X-Poutine-Station-Capability")) {
		t.Fatal("the tagged build changed stock station SIP defaults")
	}
}

func TestProtectedStationEstablishRetriesExactInviteAndPinsBye(t *testing.T) {
	switchSIP := openProtectedTestSwitch(t)
	dialog := newProtectedTestDialog(t)
	if _, err := dialog.Establish(t.Context(), 5081); err == nil {
		t.Fatal("protected station accepted a different RTP port")
	}
	assertProtectedTestSilence(t, switchSIP)
	if err := dialog.SetStationCode("0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("protected station accepted the stock station credential setter")
	}
	if _, err := dialog.EnableStationHold(); err == nil {
		t.Fatal("protected station enabled stock re-INVITE handling")
	}
	result := startProtectedTestEstablish(t.Context(), dialog)
	invite := readProtectedTestSIP(t, switchSIP)
	assertProtectedTestInvite(t, invite)
	if duplicate := readProtectedTestSIP(t, switchSIP); !bytes.Equal(duplicate, invite) {
		t.Fatal("protected SIP retry altered the original transaction bytes")
	}
	sendProtectedTestSIP(t, switchSIP, protectedTestResponse(t, invite, "200 OK", "Contact: <"+protectedTestContact+">\r\n", protectedTestPeerSDP))
	answer := awaitProtectedTestResult(t, result)
	if answer.err != nil || answer.port != 16386 {
		t.Fatalf("protected station did not attach to the exact SIP answer: port=%d err=%v", answer.port, answer.err)
	}
	ack := readProtectedTestSIP(t, switchSIP)
	if !strings.HasPrefix(string(ack), "ACK "+protectedTestContact+" SIP/2.0\r\n") ||
		!strings.Contains(string(ack), "CSeq: 1 ACK\r\n") || strings.Contains(string(ack), protectedTestCapability) {
		t.Fatal("protected station ACK did not use the exact sanitized Contact")
	}
	if _, err := dialog.Establish(t.Context(), 5080); err == nil {
		t.Fatal("protected station reopened a used dialog")
	}
	assertProtectedTestSilence(t, switchSIP)

	byeResult := make(chan error, 1)
	byeContext, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	go func() { byeResult <- dialog.AwaitRemoteBye(byeContext) }()
	bye := protectedTestBye(t, invite)
	for _, alteration := range [][2]string{
		{"sip:agent@127.0.0.1:5076", "sip:mediaqa@127.0.0.1:5076"},
		{"127.0.0.1:5074;branch=", "127.0.0.1:5060;branch="},
		{"127.0.0.1:5074;branch=", "127.0.0.1;branch="},
		{";tag=protected-peer", ";tag=other-peer"},
	} {
		sendProtectedTestSIP(t, switchSIP, strings.Replace(bye, alteration[0], alteration[1], 1))
		assertProtectedTestSilence(t, switchSIP)
	}
	wrongSource, err := net.ListenUDP("udp4", loopback(0))
	if err != nil {
		t.Fatal(err)
	}
	defer wrongSource.Close()
	sendProtectedTestSIP(t, wrongSource, bye)
	assertProtectedTestSilence(t, switchSIP)
	sendProtectedTestSIP(t, switchSIP, bye)
	terminal := readProtectedTestSIP(t, switchSIP)
	if !strings.HasPrefix(string(terminal), "SIP/2.0 200 OK\r\n") ||
		!strings.Contains(string(terminal), "CSeq: 9 BYE\r\n") || strings.Contains(string(terminal), protectedTestCapability) {
		t.Fatal("protected station did not acknowledge the matched remote terminal")
	}
	select {
	case err := <-byeResult:
		if err != nil {
			t.Fatal(err)
		}
	case <-byeContext.Done():
		t.Fatal(byeContext.Err())
	}
	dialog.Cleanup(t.Context())
	assertProtectedTestSilence(t, switchSIP)
}

func TestProtectedStationRejectsPositiveReplyWithoutWritingFallbackAck(t *testing.T) {
	switchSIP := openProtectedTestSwitch(t)
	for _, invalid := range []struct{ name, status, headers, body string }{
		{"stock Contact", "200 OK", "Contact: <sip:freeswitch@127.0.0.1:5060>\r\n", protectedTestPeerSDP},
		{"implicit port", "200 OK", "Contact: <sip:freeswitch@127.0.0.1>\r\n", protectedTestPeerSDP},
		{"non-loopback Contact", "200 OK", "Contact: <sip:freeswitch@192.0.2.1:5074>\r\n", protectedTestPeerSDP},
		{"Route", "200 OK", "Contact: <" + protectedTestContact + ">\r\nRoute: <sip:proxy@127.0.0.1:5074;lr>\r\n", protectedTestPeerSDP},
		{"Record-Route", "200 OK", "Contact: <" + protectedTestContact + ">\r\nRecord-Route: <sip:proxy@127.0.0.1:5074;lr>\r\n", protectedTestPeerSDP},
		{"wrong SDP endpoint", "200 OK", "Contact: <" + protectedTestContact + ">\r\n", strings.Replace(protectedTestPeerSDP, "127.0.0.1", "192.0.2.1", 1)},
		{"early media", "183 Session Progress", "Contact: <" + protectedTestContact + ">\r\n", protectedTestPeerSDP},
	} {
		t.Run(invalid.name, func(t *testing.T) {
			dialog := newProtectedTestDialog(t)
			result := startProtectedTestEstablish(t.Context(), dialog)
			invite := readProtectedTestSIP(t, switchSIP)
			sendProtectedTestSIP(t, switchSIP, protectedTestResponse(t, invite, invalid.status, invalid.headers, invalid.body))
			got := awaitProtectedTestResult(t, result)
			if got.err == nil || got.port != 0 || strings.Contains(got.err.Error(), protectedTestCapability) {
				t.Fatal("malformed or early reply exposed a protected attachment or capability")
			}
			assertProtectedTestSilence(t, switchSIP)
		})
	}
}

func TestProtectedStationCancellationWhileReadingCannotAcknowledgePositiveReply(t *testing.T) {
	switchSIP := openProtectedTestSwitch(t)
	dialog := newProtectedTestDialog(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := startProtectedTestEstablish(ctx, dialog)
	invite := readProtectedTestSIP(t, switchSIP)
	sendProtectedTestSIP(t, switchSIP, protectedTestResponse(t, invite, "100 Trying", "", ""))
	// Leave the exchange waiting for a final reply after the allowed 100.
	select {
	case <-result:
		t.Fatal("protected exchange ended before cancellation and the positive reply")
	case <-time.After(40 * time.Millisecond):
	}
	cancel()
	sendProtectedTestSIP(t, switchSIP, protectedTestResponse(t, invite, "200 OK", "Contact: <"+protectedTestContact+">\r\n", protectedTestPeerSDP))
	got := awaitProtectedTestResult(t, result)
	if !errors.Is(got.err, context.Canceled) || got.port != 0 || dialog.remoteTo != "" || len(dialog.ack) != 0 || dialog.target != protectedTestTarget {
		t.Fatalf("cancelled exchange exposed a protected attachment: port=%d err=%v", got.port, got.err)
	}
	assertProtectedTestSilence(t, switchSIP)
}

func TestProtectedStationRejectsTruncatedPositiveDatagramWithoutAck(t *testing.T) {
	switchSIP := openProtectedTestSwitch(t)
	dialog := newProtectedTestDialog(t)
	ctx, cancel := context.WithTimeout(t.Context(), 350*time.Millisecond)
	defer cancel()
	result := startProtectedTestEstablish(ctx, dialog)
	invite := readProtectedTestSIP(t, switchSIP)
	const protectedReadBufferSize = 8192
	const paddingHeader = "X-Fixture-Padding: "
	headers := "Contact: <" + protectedTestContact + ">\r\n" + paddingHeader
	base := protectedTestResponse(t, invite, "200 OK", headers+"\r\n", protectedTestPeerSDP)
	if len(base) >= protectedReadBufferSize {
		t.Fatal("fixture positive response cannot be padded to the exact read buffer length")
	}
	prefix := protectedTestResponse(t, invite, "200 OK",
		headers+strings.Repeat("x", protectedReadBufferSize-len(base))+"\r\n", protectedTestPeerSDP)
	parsed, valid := parseReply([]byte(prefix))
	if len(prefix) != protectedReadBufferSize || !valid || parsed.code != 200 || parsed.body != protectedTestPeerSDP ||
		parsed.one("contact") != "<"+protectedTestContact+">" ||
		!dialog.matches(parsed, "INVITE", dialog.inviteBranch, 1) {
		t.Fatal("fixture prefix was not a complete matching SIP 200 response")
	}
	// A receive that silently cuts the packet at 8192 could accept the prefix.
	sendProtectedTestSIP(t, switchSIP, prefix+"unexpected UDP tail")
	got := awaitProtectedTestResult(t, result)
	if got.err == nil || got.port != 0 || dialog.remoteTo != "" || len(dialog.ack) != 0 || dialog.target != protectedTestTarget {
		t.Fatalf("oversized datagram exposed a protected attachment: port=%d err=%v", got.port, got.err)
	}
	assertProtectedTestSilence(t, switchSIP)
}

func TestProtectedStationUncertainCleanupCancelsOriginalTransaction(t *testing.T) {
	switchSIP := openProtectedTestSwitch(t)
	dialog := newProtectedTestDialog(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := startProtectedTestEstablish(ctx, dialog)
	invite := readProtectedTestSIP(t, switchSIP)
	cancel()
	if got := awaitProtectedTestResult(t, result); got.err == nil || got.port != 0 {
		t.Fatal("interrupted SIP INVITE produced an attachment")
	}
	cleaned := make(chan struct{})
	go func() {
		dialog.Cleanup(ctx)
		close(cleaned)
	}()
	cancelRequest := readProtectedTestSIP(t, switchSIP)
	if !strings.HasPrefix(string(cancelRequest), "CANCEL "+protectedTestTarget+" SIP/2.0\r\n") ||
		!strings.Contains(string(cancelRequest), "CSeq: 1 CANCEL\r\n") || strings.Contains(string(cancelRequest), protectedTestCapability) ||
		protectedTestHeader(t, cancelRequest, "Via") != protectedTestHeader(t, invite, "Via") ||
		protectedTestHeader(t, cancelRequest, "Call-ID") != protectedTestHeader(t, invite, "Call-ID") {
		t.Fatal("uncertain protected cleanup did not cancel the exact original transaction")
	}
	sendProtectedTestSIP(t, switchSIP, protectedTestResponse(t, invite, "487 Request Terminated", "", ""))
	ack := readProtectedTestSIP(t, switchSIP)
	if !strings.HasPrefix(string(ack), "ACK "+protectedTestTarget+" SIP/2.0\r\n") ||
		!strings.Contains(string(ack), "CSeq: 1 ACK\r\n") || strings.Contains(string(ack), protectedTestCapability) ||
		protectedTestHeader(t, ack, "Via") != protectedTestHeader(t, invite, "Via") {
		t.Fatal("uncertain protected cleanup did not acknowledge the original negative transaction")
	}
	select {
	case <-cleaned:
	case <-time.After(2 * time.Second):
		t.Fatal("protected cleanup did not finish after the matching negative response")
	}
	assertProtectedTestSilence(t, switchSIP)
}

type protectedTestResult struct {
	port int
	err  error
}

func newProtectedTestDialog(t *testing.T) *Dialog {
	t.Helper()
	dialog, err := NewProtectedStationDialog(protectedTestGeneration, protectedTestAttempt, protectedTestCapability)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dialog.CloseProtectedStation() })
	return dialog
}

func openProtectedTestSwitch(t *testing.T) *net.UDPConn {
	t.Helper()
	conn, err := net.ListenUDP("udp4", loopback(5074))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func startProtectedTestEstablish(ctx context.Context, dialog *Dialog) <-chan protectedTestResult {
	result := make(chan protectedTestResult, 1)
	go func() {
		port, err := dialog.Establish(ctx, 5080)
		result <- protectedTestResult{port, err}
	}()
	return result
}

func awaitProtectedTestResult(t *testing.T, result <-chan protectedTestResult) protectedTestResult {
	t.Helper()
	select {
	case got := <-result:
		return got
	case <-time.After(4 * time.Second):
		t.Fatal("protected station did not finish the bounded SIP exchange")
		return protectedTestResult{}
	}
}

func readProtectedTestSIP(t *testing.T, conn *net.UDPConn) []byte {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var data [8192]byte
	n, from, err := conn.ReadFromUDP(data[:])
	if err != nil || from == nil || from.String() != "127.0.0.1:5076" || n == len(data) {
		t.Fatalf("could not witness a complete datagram from the exact protected socket: %v, %v", from, err)
	}
	return data[:n]
}

func assertProtectedTestSilence(t *testing.T, conn *net.UDPConn) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(60 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	var data [8192]byte
	_, _, err := conn.ReadFromUDP(data[:])
	var timeout net.Error
	if !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatalf("expected no SIP write on the fixture socket, got %v", err)
	}
}

func sendProtectedTestSIP(t *testing.T, conn *net.UDPConn, data string) {
	t.Helper()
	if n, err := conn.WriteToUDP([]byte(data), loopback(5076)); err != nil || n != len(data) {
		t.Fatalf("could not send the exact synthetic SIP datagram: %v", err)
	}
}

func assertProtectedTestInvite(t *testing.T, invite []byte) {
	t.Helper()
	head, body, found := strings.Cut(string(invite), "\r\n\r\n")
	wantCapability := "X-Poutine-Station-Capability: " + protectedTestGeneration + "." + protectedTestAttempt + "." + protectedTestCapability
	if !found || !strings.HasPrefix(head, "INVITE "+protectedTestTarget+" SIP/2.0\r\n") ||
		!strings.Contains(head, "\r\nContact: <sip:agent@127.0.0.1:5076>\r\n") ||
		!strings.Contains(head, "\r\nFrom: <sip:agent@127.0.0.1:5076>;tag=") ||
		!strings.Contains(head, "\r\nTo: <"+protectedTestTarget+">\r\n") ||
		!strings.Contains(head, "\r\n"+wantCapability+"\r\n") || strings.Count(head, protectedTestCapability) != 1 ||
		strings.Contains(head, "\r\nX-Poutine-Station: ") ||
		body != "v=0\r\no=mediaqa 1 1 IN IP4 127.0.0.1\r\ns=V2 loopback audio\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\nm=audio 5080 RTP/AVP 0\r\na=rtpmap:0 PCMU/8000\r\na=ptime:20\r\na=sendrecv\r\n" {
		t.Fatal("protected initial INVITE did not match the fixed transport, scope, or SDP")
	}
}

func protectedTestHeader(t *testing.T, request []byte, name string) string {
	t.Helper()
	for _, line := range strings.Split(string(request), "\r\n") {
		if value, found := strings.CutPrefix(line, name+": "); found {
			return value
		}
	}
	t.Fatalf("missing expected SIP header %s", name)
	return ""
}

func protectedTestResponse(t *testing.T, invite []byte, status, headers, body string) string {
	t.Helper()
	if body != "" {
		headers += "Content-Type: application/sdp\r\n"
	}
	return fmt.Sprintf("SIP/2.0 %s\r\nVia: %s\r\nFrom: %s\r\nTo: %s;tag=protected-peer\r\nCall-ID: %s\r\nCSeq: 1 INVITE\r\n%sContent-Length: %d\r\n\r\n%s",
		status, protectedTestHeader(t, invite, "Via"), protectedTestHeader(t, invite, "From"), protectedTestHeader(t, invite, "To"),
		protectedTestHeader(t, invite, "Call-ID"), headers, len(body), body)
}

func protectedTestBye(t *testing.T, invite []byte) string {
	t.Helper()
	return fmt.Sprintf("BYE sip:agent@127.0.0.1:5076 SIP/2.0\r\nVia: SIP/2.0/UDP 127.0.0.1:5074;branch=z9hG4bK-qa-terminal\r\nFrom: %s;tag=protected-peer\r\nTo: %s\r\nCall-ID: %s\r\nCSeq: 9 BYE\r\nContent-Length: 0\r\n\r\n",
		protectedTestHeader(t, invite, "To"), protectedTestHeader(t, invite, "From"), protectedTestHeader(t, invite, "Call-ID"))
}
