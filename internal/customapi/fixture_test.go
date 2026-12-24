package customapi

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

var lab = Binding{"tenant", "connection", "account", "lab_task"}
var secret = bytes.Repeat([]byte("a"), 32)

const epoch = 1780000000

func message(i int) Event {
	return Event{Kind: "message", ID: fmt.Sprint(i), Customer: "customer", Text: "synthetic", At: epoch}
}
func serve(t *testing.T, dir string, now *atomic.Int64, on *atomic.Bool) (*Fixture, string) {
	t.Helper()
	f, err := Open(dir, lab, secret, func() time.Time { return time.Unix(now.Load(), 0) }, func(b Binding) bool { return on.Load() && b == lab })
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(f)
	t.Cleanup(func() { server.Close(); f.Close() })
	return f, server.URL + lab.Path()
}
func deliver(t *testing.T, url string, b Binding, e Envelope, want int) {
	t.Helper()
	body, _ := json.Marshal(e)
	req, _ := http.NewRequest("POST", url, bytes.NewReader(body))
	mac := hmac.New(sha256.New, secret)
	fmt.Fprintf(mac, "v1\nPOST\n%s\n%s\n%s\n", b.Path(), b.Account, b.TaskType)
	mac.Write(body)
	req.Header.Set("X-Custom-Signature", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != want {
		t.Fatalf("HTTP %d want %d", res.StatusCode, want)
	}
}
func batch(events ...Event) Envelope { return Envelope{1, lab.Account, events} }
func TestWebhook(t *testing.T) {
	var now atomic.Int64
	now.Store(epoch)
	var on atomic.Bool
	on.Store(true)
	dir := t.TempDir()
	f, url := serve(t, dir, &now, &on)
	m := message(1)
	e := batch(m)
	wrong := lab
	wrong.Tenant = "other"
	deliver(t, url, wrong, e, 403)
	wrong = lab
	wrong.Account = "other"
	deliver(t, url, wrong, e, 403)
	deliver(t, url, lab, Envelope{1, "different", e.Events}, 403)
	deliver(t, url, lab, Envelope{2, lab.Account, e.Events}, 400)
	on.Store(false)
	deliver(t, url, lab, e, 403)
	on.Store(true)
	future := message(2)
	future.At += 301
	deliver(t, url, lab, batch(m, future), 400)
	if _, _, err := f.Lookup(lab, m.ID); err == nil {
		t.Fatal("partial batch")
	}
	status := Event{ID: m.ID, Kind: "status", Customer: m.Customer, At: m.At, Status: "delivered"}
	deliver(t, url, lab, batch(status), 200)
	status.Status = "sent"
	deliver(t, url, lab, batch(m, m, status), 200)
	first, st, err := f.Lookup(lab, m.ID)
	if err != nil || first.Event != m || st.Status != "delivered" {
		t.Fatal("wrong projection")
	}
	if _, _, err := f.Lookup(wrong, m.ID); err == nil {
		t.Fatal("scope bypass")
	}
	f.Close()
	f, url = serve(t, dir, &now, &on)
	deliver(t, url, lab, e, 200)
	s, _ := f.load()
	if len(s.Outbox) != 2 || s.Messages[m.ID] != first {
		t.Fatal("replay changed facts")
	}
	m.Text = "altered"
	deliver(t, url, lab, batch(message(2), m), 409)
	s, _ = f.load()
	if len(s.Messages) != 1 || len(s.Conflicts) != 1 || s.Messages[m.ID] != first {
		t.Fatal("non-atomic conflict")
	}
	if _, _, err := f.Lookup(lab, m.ID); err == nil {
		t.Fatal("conflicting receipt not quarantined")
	}
}
func TestDurableThrottle(t *testing.T) {
	var now atomic.Int64
	now.Store(epoch)
	var on atomic.Bool
	on.Store(true)
	dir := t.TempDir()
	f, url := serve(t, dir, &now, &on)
	var e []Event
	for i := range rate {
		e = append(e, message(i))
	}
	deliver(t, url, lab, batch(e[:33]...), 400)
	deliver(t, url, lab, batch(e[:32]...), 200)
	deliver(t, url, lab, batch(e[32:]...), 200)
	f.Close()
	f, url = serve(t, dir, &now, &on)
	deliver(t, url, lab, batch(e[0]), 200)
	deliver(t, url, lab, batch(message(rate)), 429)
	now.Add(60)
	deliver(t, url, lab, batch(message(rate)), 200)
	now.Add(retention)
	deliver(t, url, lab, batch(e[0]), 200)
	if _, _, err := f.Lookup(lab, e[0].ID); err == nil {
		t.Fatal("expired replay")
	}
}
func TestCanonicalFields(t *testing.T) {
	if uniqueFields([]byte(`{"status":"failed","\u017ftatus":"read"}`)) {
		t.Fatal("accepted Unicode case-fold alias")
	}
	for _, invalid := range []string{`{"version":1,"version":1}`, `{"events":[{"id":"first","ID":"second"}]}`, `{"events":[{"id":"old","id":"new"}]}`} {
		if uniqueFields([]byte(invalid)) {
			t.Fatal("accepted ambiguous JSON")
		}
	}
}
