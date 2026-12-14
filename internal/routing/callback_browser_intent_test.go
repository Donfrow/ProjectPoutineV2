package routing

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestCallbackBrowserFreshReceiptStaysInternal(t *testing.T) {
	request := CallbackBrowserRequest{
		AttemptID: "00000000-0000-4000-8000-000000000001", InteractionID: "00000000-0000-4000-8000-000000000002",
		RequestID: "00000000-0000-4000-8000-000000000003", Revision: 7,
	}
	record := callbackBrowserRecord{
		interaction: sql.NullString{String: request.InteractionID, Valid: true},
		request:     sql.NullString{String: request.RequestID, Valid: true},
		revision:    sql.NullInt64{Int64: request.Revision, Valid: true},
		deadline:    sql.NullTime{Time: time.Date(2026, 12, 8, 14, 30, 9, 0, time.UTC), Valid: true},
	}
	const visible = `{"attemptId":"00000000-0000-4000-8000-000000000001","interactionId":"00000000-0000-4000-8000-000000000002","requestId":"00000000-0000-4000-8000-000000000003","revision":7,"deadline":"2026-12-08T14:30:09Z","state":"pending"}`
	for _, test := range []struct {
		result string
		start  bool
		fresh  bool
	}{
		{result: "stored", start: true, fresh: true},
		{result: "replayed", start: true},
		{result: "pending"},
	} {
		record.result = test.result
		receipt, err := record.pending(request, nil, test.start)
		if err != nil || receipt.Fresh != test.fresh {
			t.Fatalf("%s receipt fresh = %t, unexpected error = %v", test.result, receipt.Fresh, err)
		}
		body, err := json.Marshal(receipt)
		if err != nil || string(body) != visible {
			t.Fatalf("%s receipt changed the public pending JSON: %s, %v", test.result, body, err)
		}
	}
	record.result = "stored"
	failedCommit := errors.New("commit unconfirmed")
	if got, err := record.pending(request, failedCommit, true); !errors.Is(err, failedCommit) || got != (CallbackBrowserIntent{}) {
		t.Fatal("an unconfirmed commit exposed a fresh receipt")
	}
	if got, err := record.pending(request, nil, false); err == nil || got != (CallbackBrowserIntent{}) {
		t.Fatal("a read-only poll accepted a fresh insert result")
	}
	record.result = "pending"
	if got, err := record.pending(request, nil, true); err == nil || got != (CallbackBrowserIntent{}) {
		t.Fatal("an undiscriminated legacy start result exposed authority")
	}
}
