package voicewire

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type stationPairRoundTripFunc func(*http.Request) (*http.Response, error)

func (roundTrip stationPairRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return roundTrip(req)
}

func TestSubmitCallbackStationPairExactAcknowledgment(t *testing.T) {
	at := time.Date(2026, 12, 8, 14, 20, 21, 3000, time.UTC)
	pair := CallbackStationPair{
		Tenant: "12345678-0000-4000-8000-000000000001", Attempt: "12345678-0000-4000-8000-000000000002",
		Runtime: "12345678-0000-4000-8000-000000000003", SwitchCore: "12345678-0000-4000-8000-000000000004",
		AdapterBoot: "12345678-0000-4000-8000-000000000005", ObservationID: "12345678-0000-4000-8000-000000000006",
		Leg: "12345678-0000-4000-8000-000000000007", CommitAt: at,
		Park:     CallbackStationPairFact{Sequence: 100, RawAt: at.Add(-time.Microsecond)},
		Terminal: CallbackStationPairFact{Sequence: 101, RawAt: at.Add(-2 * time.Microsecond)},
	}
	wantBody, err := json.Marshal(pair)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(wantBody)
	wantAck := CallbackStationPairAck{Outcome: "replayed", Digest: hex.EncodeToString(digest[:]), RecordedAt: at.Add(time.Second)}
	ackBytes, err := json.Marshal(wantAck)
	if err != nil {
		t.Fatal(err)
	}
	ackLine := string(ackBytes) + "\n"
	for _, tc := range []struct {
		name   string
		status int
		body   string
		valid  bool
	}{
		{"exact replay", http.StatusOK, ackLine, true},
		{"reply lost", 0, "", false},
		{"forbidden", http.StatusForbidden, ackLine, false},
		{"wrong digest", http.StatusOK, strings.Replace(ackLine, wantAck.Digest, strings.Repeat("0", 64), 1), false},
		{"wrong outcome", http.StatusOK, strings.Replace(ackLine, "replayed", "conflict", 1), false},
		{"clock predates commit", http.StatusOK, strings.Replace(ackLine, "14:20:22", "14:20:20", 1), false},
		{"duplicate status", http.StatusOK, strings.Replace(ackLine, `"replayed",`, `"replayed","outcome":"replayed",`, 1), false},
		{"noncanonical", http.StatusOK, " " + ackLine, false},
		{"oversize", http.StatusOK, ackLine + strings.Repeat(" ", maxStationPairAckBytes), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: stationPairRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				body, err := io.ReadAll(req.Body)
				if req.Method != http.MethodPost || req.URL.String() != "https://"+ServerName+CallbackStationPairPath ||
					req.Header.Get("Content-Type") != "application/json" || req.GetBody != nil || err != nil || !bytes.Equal(body, wantBody) {
					t.Fatal("witness did not send one canonical, non-rewindable private pair")
				}
				if tc.status == 0 {
					return nil, io.EOF
				}
				return &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": []string{"application/json"}},
					Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			ack, err := SubmitCallbackStationPair(t.Context(), client, pair)
			if calls != 1 || (tc.valid && (err != nil || ack != wantAck)) ||
				(!tc.valid && (err == nil || ack != (CallbackStationPairAck{}))) {
				t.Fatalf("submissions=%d, ack=%+v, err=%v", calls, ack, err)
			}
		})
	}
}
