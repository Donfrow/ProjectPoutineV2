//go:build callbackstationqa

package callbackreceipt

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"projectpoutinev2/internal/wirejson"
)

const goldenReceiptScope = `{"scope":{"tenant":"00000000-0000-4000-8000-000000000001","binding":"00000000-0000-4000-8000-000000000002","observation":"00000000-0000-4000-8000-000000000003","runtime":"00000000-0000-4000-8000-000000000004","adapterBoot":"00000000-0000-4000-8000-000000000005","switchCore":"00000000-0000-4000-8000-000000000006","attempt":"00000000-0000-4000-8000-000000000007","station":"00000000-0000-4000-8000-000000000008","recipient":"00000000-0000-4000-8000-000000000009","tokenDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","deadline":"2026-12-07T20:00:06Z","parkAt":"2026-12-07T20:00:00.123456Z","parkSequence":10},`

const (
	goldenBridge            = goldenReceiptScope + `"kind":"bridge","leg":"00000000-0000-4000-8000-000000000008","peer":"00000000-0000-4000-8000-000000000009","sequence":11,"at":"2026-12-07T20:00:01Z"}`
	goldenStationTerminal   = goldenReceiptScope + `"kind":"station_terminal","leg":"00000000-0000-4000-8000-000000000008","sequence":12,"at":"2026-12-07T20:00:05Z"}`
	goldenRecipientTerminal = goldenReceiptScope + `"kind":"recipient_terminal","leg":"00000000-0000-4000-8000-000000000009","sequence":13,"at":"2026-12-07T20:00:03.999999Z"}`
	goldenRecipientNoAnswer = goldenReceiptScope + `"kind":"recipient_no_answer","leg":"00000000-0000-4000-8000-000000000009","sequence":13,"at":"2026-12-07T20:00:03.999999Z","timerUtcMicros":1796673604000000}`
)

func TestCallbackReceiptCanonicalGolden(t *testing.T) {
	for _, tc := range []struct {
		name, body, digest string
	}{
		{"bridge", goldenBridge, "c36325279b41a5a8910c4c3dc4900b9b2488b75b992096975583852a85be00e2"},
		{"station terminal", goldenStationTerminal, "a66e934710d1a33da9da961f797e7befdeb743635553cc75907712a8ceafe96d"},
		{"recipient terminal", goldenRecipientTerminal, "4984d08e48d2393b77c9ab80dc7f4a7621041bebe55c832b53b87b9efef185ad"},
		{"recipient no answer", goldenRecipientNoAnswer, "1624d25e09bed88bb990c9125ba8a13a57c286794c26566d28ce787cb903b0fa"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var receipt Receipt
			if !wirejson.Decode([]byte(tc.body), &receipt) || !receipt.Valid() {
				t.Fatal("canonical golden receipt was rejected")
			}
			got, err := receipt.CanonicalBody()
			if err != nil || string(got) != tc.body {
				t.Fatalf("canonical receipt changed: %s (%v)", got, err)
			}
			if got := receipt.Digest(); got != tc.digest {
				t.Fatalf("receipt digest = %s, want %s", got, tc.digest)
			}
		})
	}
}

func TestRecipientNoAnswerTimerBounds(t *testing.T) {
	var receipt Receipt
	if !wirejson.Decode([]byte(goldenRecipientNoAnswer), &receipt) {
		t.Fatal("could not decode canonical test receipt")
	}
	for _, tc := range []struct {
		name  string
		timer int64
		valid bool
	}{
		{"before Park", receipt.Scope.ParkAt.UnixMicro() - 1, false},
		{"at Park", receipt.Scope.ParkAt.UnixMicro(), true},
		{"raw terminal UTC is before fresh timer", receipt.TimerUTCMicros, true},
		{"before cutoff", receipt.Scope.Deadline.UnixMicro() - 1, true},
		{"at cutoff", receipt.Scope.Deadline.UnixMicro(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := receipt
			candidate.TimerUTCMicros = tc.timer
			if got := candidate.Valid(); got != tc.valid {
				t.Fatalf("valid = %t, want %t for timer %s", got, tc.valid, strconv.FormatInt(tc.timer, 10))
			}
		})
	}
}

func TestCallbackReceiptHandlerRejectsMalformedNoAnswer(t *testing.T) {
	const timer = `,"timerUtcMicros":1796673604000000`
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		// With no database, 503 means the handler accepted the exact body
		// and reached the durable ingress boundary.
		{"canonical", goldenRecipientNoAnswer, http.StatusServiceUnavailable},
		{"missing timer", strings.Replace(goldenRecipientNoAnswer, timer, "", 1), http.StatusBadRequest},
		{"null timer", strings.Replace(goldenRecipientNoAnswer, "1796673604000000", "null", 1), http.StatusBadRequest},
		{"zero timer", strings.Replace(goldenRecipientNoAnswer, "1796673604000000", "0", 1), http.StatusBadRequest},
		{"negative timer", strings.Replace(goldenRecipientNoAnswer, "1796673604000000", "-1", 1), http.StatusBadRequest},
		{"fractional timer", strings.Replace(goldenRecipientNoAnswer, "1796673604000000", "1796673604000000.0", 1), http.StatusBadRequest},
		{"exponent timer", strings.Replace(goldenRecipientNoAnswer, "1796673604000000", "1796673604000000e0", 1), http.StatusBadRequest},
		{"duplicate timer", strings.Replace(goldenRecipientNoAnswer, timer, timer+timer, 1), http.StatusBadRequest},
		{"case-varied timer", strings.Replace(goldenRecipientNoAnswer, "timerUtcMicros", "TimerUtcMicros", 1), http.StatusBadRequest},
		{"wrong leg", strings.Replace(goldenRecipientNoAnswer, `"leg":"00000000-0000-4000-8000-000000000009"`, `"leg":"00000000-0000-4000-8000-000000000008"`, 1), http.StatusBadRequest},
		{"explicit empty peer", strings.Replace(goldenRecipientNoAnswer, `"sequence":13`, `"peer":"","sequence":13`, 1), http.StatusBadRequest},
		{"legacy receipt with timer", goldenRecipientTerminal[:len(goldenRecipientTerminal)-1] + timer + "}", http.StatusBadRequest},
		{"legacy receipt with zero timer", goldenBridge[:len(goldenBridge)-1] + `,"timerUtcMicros":0}`, http.StatusBadRequest},
		{"legacy receipt with null timer", goldenStationTerminal[:len(goldenStationTerminal)-1] + `,"timerUtcMicros":null}`, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leaf := &x509.Certificate{DNSNames: []string{WitnessName}, Raw: []byte{1}}
			req := httptest.NewRequest(http.MethodPost, "https://"+ReceiverName+Path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.TLS = &tls.ConnectionState{
				Version: tls.VersionTLS13, PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}},
			}
			response := httptest.NewRecorder()
			NewHandler(nil, ReceiverName).ServeHTTP(response, req)
			if response.Code != tc.status {
				t.Fatalf("receipt handler status = %d, want %d", response.Code, tc.status)
			}
		})
	}
}
