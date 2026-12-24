package voicewire

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

func TestPhysicalNoAnswerReceiptTimeAndDigest(t *testing.T) {
	start := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	recipient := "13000000-0000-4000-8000-000000000007"
	report := CallbackNoAnswerRecipient{
		CallbackNoAnswerScope: CallbackNoAnswerScope{
			Tenant: "13000000-0000-4000-8000-000000000001", Attempt: "13000000-0000-4000-8000-000000000002",
			Runtime: "13000000-0000-4000-8000-000000000003", SwitchCore: "13000000-0000-4000-8000-000000000004",
			AdapterBoot: "13000000-0000-4000-8000-000000000005",
		},
		Station: "13000000-0000-4000-8000-000000000006", Recipient: recipient,
		ReadinessNonce: "13000000-0000-4000-8000-000000000008", OriginalDeadline: start.Add(7 * time.Second),
		ReadyUntil: start.Add(3 * time.Second), Progress: CallbackNoAnswerEvent{recipient, 10, start},
		Terminal:   CallbackNoAnswerEvent{recipient, 11, start.Add(2100 * time.Millisecond)},
		ObservedAt: start.Add(2200 * time.Millisecond), NativeProgressUTCMicros: start.UnixMicro(),
		NativeProgressMonoMicros: 1_000_000, TimerUTCMicros: start.Add(2 * time.Second).UnixMicro(),
		TimerMonoMicros: 3_000_000, Branch: "z9hG4bKprotected-branch", CSeq: 1,
	}
	if !report.Valid() {
		t.Fatal("exact ordered proof was rejected")
	}
	report.Terminal.RawAt = start.Add(1994 * time.Millisecond)
	if !report.Valid() {
		t.Fatal("bounded cached terminal clock was rejected")
	}
	report.Terminal.RawAt = start.Add(1949 * time.Millisecond)
	if report.Valid() {
		t.Fatal("old terminal clock was accepted")
	}
	report.Terminal.RawAt = start.Add(2100 * time.Millisecond)
	report.TimerMonoMicros--
	if report.Valid() {
		t.Fatal("premature monotonic winner was accepted")
	}
	body := []byte("immutable report")
	digest := sha256.Sum256(body)
	receipt := CallbackNoAnswerReceipt{"replayed", hex.EncodeToString(digest[:]), start}
	if !receipt.Matches(body) || receipt.Matches([]byte("changed report")) {
		t.Fatal("acknowledgment did not bind the exact report bytes")
	}
}
