package stationrelay

import (
	"fmt"
	"strings"
	"testing"
)

func TestRecipientPeerByePreservesOriginalDialog(t *testing.T) {
	scope := RecipientAdmissionScope{
		Nonce: "edc58494-1878-4c08-a8b8-a23f66f42ed0", Recipient: "e6b895ed-8d28-4ae0-b7e7-f6020d50339a",
	}
	original := recipientAdmissionSIP{method: "INVITE", callID: scope.Recipient, cseq: 2177, branch: "z9hG4bK-original",
		from: "<sip:switch@127.0.0.1:5072>;tag=original-switch", to: "<sip:recipient@127.0.0.1:5078>"}
	const contact = "sip:mod_sofia@127.0.0.1:5072;transport=udp"
	invite := []byte("INVITE sip:recipient@127.0.0.1:5078 SIP/2.0\r\nContact: <" + contact + ">\r\n\r\n")
	target, err := recipientPeerByeContact(invite)
	if err != nil || target != contact {
		t.Fatal("fixed original switch Contact rejected:", err)
	}
	finalTo := original.to + ";tag=recipient-park-" + scope.Nonce
	body, transaction, err := recipientPeerByeRequest(scope, original, finalTo, target)
	if err != nil || transaction.sequence != original.cseq+1 || transaction.branch == original.branch ||
		!strings.Contains(string(body), "BYE "+contact+" SIP/2.0\r\n") ||
		!strings.Contains(string(body), "\r\nFrom: "+finalTo+"\r\nTo: "+original.from+"\r\nCall-ID: "+scope.Recipient+"\r\nCSeq: 2178 BYE\r\n") {
		t.Fatal("outbound BYE did not preserve its exact original dialog and separate transaction:", err)
	}
	exact := fmt.Sprintf("SIP/2.0 200 OK\r\nv: SIP/2.0/UDP 127.0.0.1:5078;branch=%s;received=127.0.0.1\r\n"+
		"f: %s\r\nt: %s\r\ni: %s\r\nCSeq: %d BYE\r\nl: 0\r\n\r\n",
		transaction.branch, finalTo, original.from, scope.Recipient, transaction.sequence)
	if !transaction.confirms([]byte(exact)) {
		t.Fatal("matching exact SIP BYE transaction acknowledgement was rejected")
	}
	for _, response := range []string{
		strings.Replace(exact, "200 OK", "481 Call Does Not Exist", 1),
		strings.Replace(exact, transaction.branch, original.branch, 1),
		strings.Replace(exact, finalTo, original.to, 1),
		strings.Replace(exact, "original-switch", "different-switch", 1),
		strings.Replace(exact, scope.Recipient, scope.Nonce, 1),
		strings.Replace(exact, "2178 BYE", "2177 BYE", 1),
		strings.Replace(exact, "2178 BYE", "2178 INVITE", 1),
		strings.Replace(exact, "l: 0", "Content-Length: 0\r\nl: 0", 1),
		strings.Replace(exact, "127.0.0.1:5078", "127.0.0.1:5077", 1),
		exact + "data",
	} {
		if transaction.confirms([]byte(response)) {
			t.Fatalf("accepted contradictory SIP response: %q", response)
		}
	}
	for _, incorrect := range []string{
		strings.Replace(string(invite), "5072", "5074", 1),
		strings.Replace(string(invite), "127.0.0.1:5072", "192.0.2.1:5072", 1),
		strings.Replace(string(invite), "Contact: ", "m: <"+contact+">\r\nContact: ", 1),
		strings.Replace(string(invite), "Contact: ", "Record-Route: <sip:127.0.0.1:5072;lr>\r\nContact: ", 1),
	} {
		if _, err := recipientPeerByeContact([]byte(incorrect)); err == nil {
			t.Fatalf("accepted nonexact or routed peer Contact: %q", incorrect)
		}
	}
}
