package main

import (
	"strings"
	"testing"
)

func TestREP2RejectBroadenedHistoryAndWorkQueries(t *testing.T) {
	for _, raw := range []string{"queue=Sales&queue=Billing", "agentId=another", "queue=%ff", "queue=bad%", "queue=a;other",
		"queue=%00", "queue=Sales%0d%0aX", "queue=", "queue=" + strings.Repeat("a", 4096)} {
		if _, err := workParameters(raw, "queue"); err == nil {
			t.Fatal("accepted malformed search")
		}
	}
	q, err := workParameters("queue=Sales%20%26%20Support", "queue")
	if err != nil || q.Get("queue") != "Sales & Support" {
		t.Fatal("queue name was changed")
	}
}
