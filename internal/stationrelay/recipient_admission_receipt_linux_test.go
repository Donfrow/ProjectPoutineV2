package stationrelay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRecipientAdmissionKernelNanoseconds(t *testing.T) {
	seconds, nanos := uint64(1765521234), uint64(456789123)
	control := make([]byte, unix.CmsgSpace(16))
	binary.NativeEndian.PutUint64(control[:8], uint64(unix.CmsgLen(16)))
	binary.NativeEndian.PutUint32(control[8:12], unix.SOL_SOCKET)
	binary.NativeEndian.PutUint32(control[12:16], unix.SO_TIMESTAMPNS_NEW)
	binary.NativeEndian.PutUint64(control[16:24], seconds)
	binary.NativeEndian.PutUint64(control[24:32], nanos)
	if actual, err := recipientKernelNS(control, 0); err != nil || actual != int64(seconds)*int64(time.Second)+int64(nanos) {
		t.Fatalf("raw kernel nanoseconds changed: %d %v", actual, err)
	}
	wrongType := bytes.Clone(control)
	binary.NativeEndian.PutUint32(wrongType[12:16], unix.SO_TIMESTAMPNS_OLD)
	overflow := bytes.Clone(control)
	binary.NativeEndian.PutUint64(overflow[16:24], 1<<52)
	for _, scenario := range []struct {
		data  []byte
		flags int
	}{
		{control, unix.MSG_TRUNC}, {control, unix.MSG_CTRUNC}, {nil, 0},
		{append(bytes.Clone(control), control...), 0}, {wrongType, 0}, {overflow, 0},
	} {
		if _, err := recipientKernelNS(scenario.data, scenario.flags); err == nil {
			t.Fatal("accepted truncated, duplicate, old or invalid kernel control data")
		}
	}
}

func TestRecipientAdmissionSIPAndReceiptPin(t *testing.T) {
	const id = "e0297dc2-34df-4235-9b80-56ddfeab8c30"
	const recipient = "0a8e3254-b64d-4b89-a5f9-4dca18049ca5"
	const station = "eba8c944-a461-4142-8c51-5336434d1501"
	const branch = "z9hG4bK-exact"
	const body = "v=0\r\n"
	now := time.Now().UTC().Truncate(time.Microsecond)
	keySeed := sha256.Sum256([]byte("native recipient verifier fixture"))
	key := ed25519.NewKeyFromSeed(keySeed[:])
	scope := RecipientAdmissionScope{
		Nonce: id, SwitchCore: id, Runtime: id, AdapterBoot: id, Attempt: id, CapabilityDigest: strings.Repeat("a", 64),
		Station: station, Recipient: recipient, OriginalDeadline: now.Add(5 * time.Second),
		EffectiveDeadline: now.Add(time.Second), ReceiptPublicKey: hex.EncodeToString(key.Public().(ed25519.PublicKey)),
	}
	packet := []byte(fmt.Sprintf("INVITE %s SIP/2.0\r\nVia: %s;branch=%s;rport\r\n"+
		"From: <sip:agent@127.0.0.1>;tag=agent\r\nTo: <sip:recipient@127.0.0.1:5078>\r\n"+
		"Call-ID: %s\r\nCSeq: 3 INVITE\r\nX-Poutine-Callback-Attempt: %s\r\nContent-Length: %d\r\n\r\n%s",
		recipientAdmissionTarget, recipientAdmissionVia, branch, recipient, id, len(body), body))
	sip, err := parseRecipientAdmissionSIP(scope, packet)
	if err != nil || sip.method != "INVITE" || sip.branch != branch || sip.cseq != 3 {
		t.Fatalf("exact SIP transaction was denied: %v", err)
	}
	for _, bad := range []string{
		strings.Replace(string(packet), "CSeq: 3 INVITE", "CSeq: 03 INVITE", 1),
		strings.Replace(string(packet), "Call-ID: ", "i: "+recipient+"\r\nCall-ID: ", 1),
		strings.Replace(string(packet), ";rport", ";branch="+branch+";rport", 1),
		strings.Replace(string(packet), "5072;branch=", "5073;branch=", 1),
	} {
		if _, err := parseRecipientAdmissionSIP(scope, []byte(bad)); err == nil {
			t.Fatal("accepted altered or ambiguous SIP identity")
		}
	}
	digest := sha256.Sum256(packet)
	receipt := RecipientAdmissionReceipt{Branch: branch, CSeq: sip.cseq, WireDigest: hex.EncodeToString(digest[:]),
		NativeSentUs: now.Add(-3 * time.Millisecond).UnixMicro(), KernelRxNs: now.Add(-2*time.Millisecond + 391*time.Nanosecond).UnixNano(),
		NativeCommitUs: now.Add(-time.Millisecond).UnixMicro()}
	transcript := fmt.Sprintf("station-v2 recipient-admission-receipt %s %s %s %s %s %s %s %d %d %s %d %d %d %d %s",
		scope.SwitchCore, scope.Runtime, scope.AdapterBoot, scope.Attempt, scope.CapabilityDigest, scope.Station, scope.Recipient,
		scope.OriginalDeadline.UnixMicro(), scope.EffectiveDeadline.UnixMicro(), receipt.Branch, receipt.CSeq,
		receipt.NativeSentUs, receipt.KernelRxNs, receipt.NativeCommitUs, receipt.WireDigest)
	receipt.Signature = hex.EncodeToString(ed25519.Sign(key, []byte(transcript)))
	reply := fmt.Sprintf("+OK recipient-admission-receipt %s %d %d %d %d %s %s", receipt.Branch, receipt.CSeq,
		receipt.NativeSentUs, receipt.KernelRxNs, receipt.NativeCommitUs, receipt.WireDigest, receipt.Signature)
	actual, err := parseNativeRecipientAdmissionReceipt(reply)
	if err != nil || actual != receipt || !actual.Verify(scope) {
		t.Fatal("exact native Ed25519 receipt was denied")
	}
	if actual.VerifyPark(scope) {
		t.Fatal("admission-only receipt authorized a Park answer")
	}
	park := receipt
	park.Signature = hex.EncodeToString(ed25519.Sign(key, []byte(strings.Replace(transcript,
		recipientAdmissionDomain, recipientParkDomain, 1))))
	parkReply := strings.Replace(strings.Replace(reply, recipientAdmissionDomain, recipientParkDomain, 1),
		receipt.Signature, park.Signature, 1)
	parkReceipt, err := parseNativeRecipientReceipt(parkReply, recipientParkDomain)
	if err != nil || parkReceipt != park || !parkReceipt.VerifyPark(scope) || parkReceipt.Verify(scope) {
		t.Fatal("Park-purpose receipt did not retain its distinct authenticated domain")
	}
	if _, err := parseNativeRecipientReceipt(reply, recipientParkDomain); err == nil {
		t.Fatal("Park receipt parser accepted an admission-only response")
	}
	actual.KernelRxNs++
	if actual.Verify(scope) {
		t.Fatal("native verifier accepted changed kernel nanoseconds")
	}
	actual = receipt
	scope.Recipient = "122f8eb4-98ce-4051-9a87-27d540d77468"
	if actual.Verify(scope) {
		t.Fatal("native verifier accepted a different prepared recipient")
	}
}
