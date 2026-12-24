package customapi

import (
	"sync/atomic"
	"testing"
)

func TestStatusScopeInBothOrders(t *testing.T) {
	for _, wrong := range []string{"customer", "conversation"} {
		for _, early := range []bool{false, true} {
			var now atomic.Int64
			now.Store(epoch)
			var on atomic.Bool
			on.Store(true)
			f, url := serve(t, t.TempDir(), &now, &on)
			m := message(1)
			m.Conversation = "thread"
			st := Event{ID: m.ID, Kind: "status", Customer: m.Customer, Conversation: m.Conversation, Status: "delivered", At: m.At}
			if wrong == "customer" {
				st.Customer = "other"
			} else {
				st.Conversation = "other"
			}
			first, second := m, st
			if early {
				first, second = st, m
			}
			deliver(t, url, lab, batch(first), 200)
			deliver(t, url, lab, batch(message(2), second), 409)
			s, err := f.load()
			if err != nil || len(s.Conflicts) != 1 || len(s.Messages)+len(s.Status) != 1 {
				t.Fatal("mismatch or batch prefix accepted")
			}
			if early && len(s.Outbox) != 0 || !early && len(s.Status) != 0 {
				t.Fatal("mismatched receipt staged")
			}
		}
	}
}
