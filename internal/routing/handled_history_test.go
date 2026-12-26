package routing

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestHRP5HandledHistoryCursor(t *testing.T) {
	start := time.Date(2026, 11, 1, 4, 0, 0, 0, time.UTC)
	f := HistoryFilter{From: start, To: start.Add(25 * time.Hour), Channel: "sms"}
	const task = "351b47b4-ae03-4e1e-9f4c-df7c527c922a"
	row := HandledLeg{TaskID: task, AcceptedAt: start.Add(99 * time.Microsecond), revision: 4}
	f.Cursor = historyCursor(row)
	after, err := f.validate()
	if err != nil || after.TaskID != task || !after.AcceptedAt.Equal(row.AcceptedAt) || after.revision != 4 {
		t.Fatalf("missing exact pickup key for repeated-hour page: %+v, %v", after, err)
	}
	for _, cursor := range []string{"!", f.Cursor + "=", f.Cursor + "\n", historyCursor(HandledLeg{TaskID: task, AcceptedAt: f.To, revision: 4}),
		historyCursor(HandledLeg{TaskID: task, AcceptedAt: start, revision: 0}),
		historyCursor(HandledLeg{TaskID: "bad", AcceptedAt: start, revision: 4})} {
		f.Cursor = cursor
		if _, err := f.validate(); !errors.Is(err, ErrHistoryFilter) {
			t.Fatal("accepted an invalid or out-of-range cursor")
		}
	}
}

func TestREP2HistoryRefusesInvalidInputBeforeDatabase(t *testing.T) {
	const id = "66b2fdc6-aa44-4339-bdd8-b5989db2796a"
	start := time.Now()
	end := start.Add(time.Hour)
	s := &Store{}
	for _, f := range []HistoryFilter{
		{}, {From: start, To: start}, {From: start, To: start.Add(34 * 24 * time.Hour)},
		{From: start, To: end, Channel: "mailbox"}, {From: start, To: end, TaskID: "invalid"},
		{From: start, To: end, Queue: "a\x00"}, {From: start, To: end, Disposition: strings.Repeat("é", 101)},
	} {
		if _, err := s.HandledHistory(context.Background(), id, id, f); !errors.Is(err, ErrHistoryFilter) {
			t.Fatalf("unexpected validation result: %v", err)
		}
	}
	if _, err := s.HandledHistory(context.Background(), id, id, HistoryFilter{From: start, To: end}); !errors.Is(err, ErrNotFound) {
		t.Fatal("missing verified session accepted")
	}
}
