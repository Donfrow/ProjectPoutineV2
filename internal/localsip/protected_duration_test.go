//go:build callbackstationqa

package localsip

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPrivateConnectedDialogDuration(t *testing.T) {
	if os.Getenv("V2_TEST_CALLBACK_SOAK") != "1" {
		t.Skip("requires isolated loopback test")
	}
	sw := openProtectedTestSwitch(t)
	d := newProtectedTestDialog(t)
	r := startProtectedTestEstablish(t.Context(), d)
	invite := readProtectedTestSIP(t, sw)
	assertProtectedTestInvite(t, invite)
	sendProtectedTestSIP(t, sw, protectedTestResponse(t, invite, "200 OK", "Contact: <"+protectedTestContact+">\r\n", protectedTestPeerSDP))
	if ans := awaitProtectedTestResult(t, r); ans.err != nil {
		t.Fatal(ans.err)
	}
	if !strings.HasPrefix(string(readProtectedTestSIP(t, sw)), "ACK ") {
		t.Fatal("no ACK")
	}
	invalid, cancel := context.WithTimeout(t.Context(), 16*time.Minute)
	defer cancel()
	if d.AwaitPrivateConnectedBye(context.Background()) == nil || d.AwaitPrivateConnectedBye(invalid) == nil {
		t.Fatal("missing or excessive bound passed")
	}
	ctx, stop := context.WithTimeout(t.Context(), 60*time.Second)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- d.AwaitPrivateConnectedBye(ctx) }()
	select {
	case err := <-done:
		t.Fatal("early end", err)
	case <-time.After(50 * time.Second):
	}
	bye := protectedTestBye(t, invite)
	sendProtectedTestSIP(t, sw, strings.Replace(bye, ";tag=protected-peer", ";tag=other-peer", 1))
	assertProtectedTestSilence(t, sw)
	sendProtectedTestSIP(t, sw, bye)
	if !strings.HasPrefix(string(readProtectedTestSIP(t, sw)), "SIP/2.0 200 OK") {
		t.Fatal("no response")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if d.AwaitPrivateConnectedBye(ctx) == nil {
		t.Fatal("second end accepted")
	}
}
