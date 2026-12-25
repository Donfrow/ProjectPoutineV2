package whatsapp

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const key = "12345678901234567890123456789012"
const token = "abcdefgh12345678abcdefgh12345678"
const epoch = 1760000000

var binding = Binding{"tenant", "connector", "123", "456"}

func openLab(t *testing.T, dir string, b Binding, now *int64) *Fixture {
	t.Helper()
	f, err := Open(dir, b, key, token, func() time.Time { return time.Unix(*now, 0) })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
func hook(t *testing.T, f *Fixture) string {
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return server.URL
}
func event(b Binding, field, body string) string {
	return fmt.Sprintf(`{"object":"whatsapp_business_account","entry":[{"id":"%s","changes":[{"field":"messages","value":{"messaging_product":"whatsapp","metadata":{"phone_number_id":"%s"},"%s":[%s]}}]}]}`, b.Business, b.Phone, field, body)
}
func inboundText(b Binding, id, text string, at int64) string {
	return event(b, "messages", fmt.Sprintf(`{"id":"%s","from":"99","timestamp":"%d","type":"text","text":{"body":"%s"}}`, id, at, text))
}
func status(state string) string {
	return event(binding, "statuses", fmt.Sprintf(`{"id":"wamid.1","recipient_id":"99","status":"%s","timestamp":"1760000000"}`, state))
}
func post(url, body, secret string) int {
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(body))
	req.Header.Set("X-Hub-Signature-256", fmt.Sprintf("sha256=%x", mac.Sum(nil)))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	return res.StatusCode
}
func expect(t *testing.T, url, body string, code int) {
	t.Helper()
	if got := post(url, body, key); got != code {
		t.Fatalf("callback got %d want %d", got, code)
	}
}
func TestSignedWebhook(t *testing.T) {
	now := int64(epoch)
	dir := t.TempDir()
	f := openLab(t, dir, binding, &now)
	url := hook(t, f)
	for _, v := range []string{token, "wrong"} {
		res, err := http.Get(url + "?hub.mode=subscribe&hub.challenge=123&hub.verify_token=" + v)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if v == token && (res.StatusCode != 200 || string(body) != "123") || v != token && res.StatusCode != 403 {
			t.Fatal("challenge verification")
		}
	}
	msg := inboundText(binding, "m", "Hello", now)
	if post(url, msg, "wrong") != 403 || post(url, "{", "wrong") != 403 {
		t.Fatal("signature must precede decoding")
	}
	other := Binding{"tenant2", "connector", "888", "999"}
	expect(t, url, inboundText(other, "m", "Other", now), 403)
	expect(t, url, strings.Replace(msg, "456", "457", 1), 403)
	expect(t, url, inboundText(binding, "future", "x", now+301), 400)
	expect(t, url, inboundText(binding, "expired", "x", now-retention), 200)
	expect(t, url, msg, 200)
	expect(t, url, " "+msg, 200)
	expect(t, url, inboundText(binding, "m", "changed", now), 409)
	expect(t, url, event(binding, "messages", `{"id":"media","from":"99","type":"image","timestamp":"1760000000","image":{"url":"https://never.example/secret"}}`), 200)
	raw, _ := os.ReadFile(f.path)
	s, err := f.load()
	if err != nil || len(s.Inbox) != 2 || len(s.Outbox) != 3 || !s.Inbox["m"].Conflict || s.Inbox["m"].Content != "Hello" || !strings.Contains(s.Inbox["media"].Content, "Unsupported") || strings.Contains(string(raw), "never.example") {
		t.Fatal("unsafe replay, attachment or routing")
	}
	second := openLab(t, dir, other, &now)
	expect(t, hook(t, second), inboundText(other, "m", "Other", now), 200)
	oth, _ := second.load()
	if oth.Inbox["m"].Content != "Other" || oth.Inbox["m"].Task == s.Inbox["m"].Task {
		t.Fatal("identity collision")
	}
	f.Deactivate()
	expect(t, url, msg, 403)
	bad := openLab(t, t.TempDir(), binding, &now)
	bad.path += "/missing/snapshot"
	expect(t, hook(t, bad), msg, 503)
}

func TestReplyAndEarlyReceipts(t *testing.T) {
	now := int64(epoch)
	dir := t.TempDir()
	f := openLab(t, dir, binding, &now)
	url := hook(t, f)
	expect(t, url, inboundText(binding, "msg", "first", now), 200)
	s, _ := f.load()
	x := Access{"tenant", "connector", s.Inbox["msg"].Task, "session", "user", "1"}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var data map[string]string
		if r.URL.Path != "/456/messages" || json.NewDecoder(r.Body).Decode(&data) != nil || data["to"] != "99" || data["body"] != "ok" {
			t.Error("incorrect recipient or payload")
		}
		switch data["request_id"] {
		case "one":
			if post(url, status("delivered"), key) != 200 || post(url, status("sent"), key) != 200 {
				t.Error("early receipt failure")
			}
			io.WriteString(w, `{"id":"wamid.1"}`)
		case "lost":
			w.WriteHeader(503)
		default:
			t.Error("unexpected send")
		}
	}))
	defer server.Close()
	a := Agent{f, func(Access) (Assignment, error) { return Assignment{x, "WrapUp"}, nil }, server.Listener.Addr().(*net.TCPAddr)}
	send := func(id, kind, text string, want error) Send {
		t.Helper()
		out, err := a.Reply(context.Background(), x, Request{id, kind, text})
		if err != want {
			t.Fatalf("reply %s: got %v want %v", id, err, want)
		}
		return out
	}
	foreign := x
	foreign.Tenant = "other"
	if _, err := a.Reply(context.Background(), foreign, Request{"one", "text", "ok"}); err == nil {
		t.Fatal("cross tenant send")
	}
	send("tpl", "template", "ok", ErrUnavailable)
	send("image", "image", "https://never.example", ErrUnavailable)
	if send("one", "text", "ok", nil).State != "delivered" {
		t.Fatal("early status lost")
	}
	expect(t, url, status("read"), 200)
	expect(t, url, status("delivered"), 200)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	a.Fixture = openLab(t, dir, binding, &now)
	url = hook(t, a.Fixture)
	if send("one", "text", "ok", nil).State != "read" {
		t.Fatal("status regression")
	}
	send("one", "text", "edit", ErrConflict)
	expect(t, url, status("failed"), 409)
	if send("one", "text", "ok", nil).State != "unknown" {
		t.Fatal("conflicting delivery claim escaped quarantine")
	}
	send("blocked", "text", "ok", ErrUnavailable)
	now += 86400
	send("expired", "text", "ok", ErrWindow)
	if page, err := a.History(x, ""); err != nil || len(page) != 1 || page[0].Content != "first" {
		t.Fatal("expired reply window hid history")
	}
	send("tpl", "template", "ok", ErrUnavailable)
	expect(t, url, inboundText(binding, "new", "more", now), 200)
	send("still-blocked", "text", "ok", ErrUnavailable)
	if err := a.Fixture.CloseTask(x.Task); err != nil {
		t.Fatal(err)
	}
	expect(t, url, inboundText(binding, "successor", "next", now), 200)
	s, _ = a.Fixture.load()
	x.Task = s.Inbox["successor"].Task
	if send("lost", "text", "ok", nil).State != "unknown" || send("lost", "text", "ok", nil).State != "unknown" {
		t.Fatal("unknown outcome")
	}
	send("retry", "text", "ok", ErrUnavailable)
	if calls.Load() != 2 {
		t.Fatal("duplicate provider effect")
	}
}

func TestStopAndOwnership(t *testing.T) {
	now := int64(epoch)
	f := openLab(t, t.TempDir(), binding, &now)
	url := hook(t, f)
	expect(t, url, inboundText(binding, "m", "ok", now), 200)
	s, _ := f.load()
	x := Access{"tenant", "connector", s.Inbox["m"].Task, "session", "user", "1"}
	current := x
	current.Generation = "2"
	a := Agent{f, func(Access) (Assignment, error) { return Assignment{current, "Active"}, nil }, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}}
	deny := func() {
		t.Helper()
		if _, err := a.Reply(context.Background(), x, Request{"id", "text", "ok"}); err != ErrUnavailable {
			t.Fatal("unexpected send")
		}
	}
	deny()
	current = x
	expect(t, url, inboundText(binding, "stop", " stop ", now), 200)
	if f.CloseTask(x.Task) != nil {
		t.Fatal("close failed")
	}
	if _, err := a.History(x, ""); err == nil {
		t.Fatal("closed history exposed")
	}
	expect(t, url, inboundText(binding, "again", "more", now), 200)
	s, _ = f.load()
	if s.Inbox["again"].Task == x.Task || f.CloseTask(x.Task) == nil {
		t.Fatal("terminal replay affected successor")
	}
	x.Task = s.Inbox["again"].Task
	current = x
	deny()
}
func TestExclusiveWriterAndRouteExpiry(t *testing.T) {
	now := int64(epoch)
	dir := t.TempDir()
	f := openLab(t, dir, binding, &now)
	if duplicate, err := Open(dir, binding, key, token, time.Now); err == nil {
		duplicate.Close()
		t.Fatal("second writer acquired active connection")
	}
	url := hook(t, f)
	expect(t, url, inboundText(binding, "first", "start", now), 200)
	expect(t, url, inboundText(binding, "older", "late", now-1), 200)
	expect(t, url, inboundText(binding, "last", "end", now+1), 200)
	s, _ := f.load()
	route := "route/" + s.Inbox["first"].Task
	for _, step := range []struct {
		delta  int64
		anchor string
	}{{retention - 1, "first"}, {retention, "last"}, {retention + 1, ""}} {
		now = epoch + step.delta
		expect(t, url, inboundText(binding, "expired", "ignored", now-retention), 200)
		s, err := f.load()
		if err != nil || s.Outbox[route] != step.anchor {
			t.Fatalf("unexpected route after %d: %q", step.delta, s.Outbox[route])
		}
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	resumed := openLab(t, dir, binding, &now)
	expect(t, url, inboundText(binding, "closed", "ignored", now), 403)
	expect(t, hook(t, resumed), inboundText(binding, "new", "fresh", now), 200)
}
func TestConflictingStopSurvivesExpiry(t *testing.T) {
	t.Run("rejected batch", testRejectedBatchStop)
	now := int64(epoch)
	dir := t.TempDir()
	f := openLab(t, dir, binding, &now)
	url := hook(t, f)
	expect(t, url, inboundText(binding, "m", "hello", now), 200)
	stop := inboundText(binding, "m", "  STOP ", now)
	if post(url, stop, "bad") != 403 {
		t.Fatal("unsigned STOP")
	}
	before, _ := f.load()
	if len(before.OptOut) != 0 {
		t.Fatal("spoofed opt-out")
	}
	expect(t, url, stop, 409)
	deny := func(f *Fixture, id string) {
		s, err := f.load()
		if err != nil || s.Inbox[id].Task == "" {
			t.Fatal("missing task")
		}
		x := Access{"tenant", "connector", s.Inbox[id].Task, "session", "user", "1"}
		a := Agent{f, func(Access) (Assignment, error) { return Assignment{x, "Active"}, nil }, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}}
		if _, err := a.Reply(context.Background(), x, Request{"blocked", "text", "hi"}); err != ErrUnavailable {
			t.Fatal("opt-out permitted reply")
		}
	}
	deny(f, "m")
	s, _ := f.load()
	if !s.Inbox["m"].Conflict || s.Inbox["m"].Content != "hello" || len(s.Outbox) != 2 {
		t.Fatal("conflict altered original")
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	now += retention + 1
	f = openLab(t, dir, binding, &now)
	expect(t, hook(t, f), inboundText(binding, "new", "fresh", now), 200)
	deny(f, "new")
	s, _ = f.load()
	if len(s.Inbox) != 1 || len(s.Sends) != 0 {
		t.Fatal("expiry or opt-out failure")
	}
}

func testRejectedBatchStop(t *testing.T) {
	stop := `{"id":"stop","from":"99","type":"text","timestamp":"1760000000","text":{"body":" STOP "}}`
	withStatus := func(status string) string {
		return strings.Replace(event(binding, "messages", stop), `"messages":`, `"statuses":[{"id":"wamid.3","recipient_id":"99","timestamp":"1760000000","status":`+status+`}],"messages":`, 1)
	}
	var batch strings.Builder
	batch.WriteString(stop)
	for i := 1; i < capacity; i++ {
		fmt.Fprintf(&batch, `,{"id":"other%d","from":"99","type":"text","timestamp":"1760000000","text":{"body":"hello"}}`, i)
	}
	for _, tc := range []struct {
		name, payload string
		code          int
	}{
		{"unsupported status", withStatus(`"unsupported"`), 400},
		{"malformed status", withStatus(`123`), 400},
		{"invalid sibling first", event(binding, "messages", `{},`+stop), 400},
		{"capacity", event(binding, "messages", batch.String()), 503},
		{"storage failure", event(binding, "messages", stop), 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := int64(epoch)
			dir := t.TempDir()
			f, url, guard := labThread(t, dir, &now)
			sender := func(context.Context, Send, func(func() error) error) Outcome {
				t.Fatal("released reply despite STOP")
				return Outcome{}
			}
			direct := func() error {
				_, err := f.Delivery(t.Context(), "interaction", guard, sender, &Request{"reply", "text", "test"})
				return err
			}
			// Neither an unrelated account nor an expired control event may
			// change consent, even when a signed batch fails.
			expect(t, url, strings.Replace(event(binding, "messages", stop), `"456"`, `"987"`, 1), 403)
			expect(t, url, inboundText(binding, "expired", "STOP", now-retention), 200)
			view, err := f.Delivery(t.Context(), "interaction", guard, sender, nil)
			if err != nil || !view.CanReply {
				t.Fatal("invalid STOP changed consent")
			}
			path := f.path
			if tc.name == "storage failure" {
				f.path = dir + "/missing/snapshot"
			}
			expect(t, url, tc.payload, tc.code)
			if tc.name == "storage failure" {
				f.path = path
				if direct() != ErrUnavailable {
					t.Fatal("writer used stale consent after storage failure")
				}
				return
			}
			if direct() != ErrConflict {
				t.Fatal("reply permitted after rejected batch")
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			f = openLab(t, dir, binding, &now)
			if direct() != ErrConflict {
				t.Fatal("lost STOP across restart")
			}
			s, err := f.load()
			if err != nil || len(s.Inbox) != 1 || len(s.Receipts) != 0 || len(s.Sends) != 0 || !s.OptOut[digest("99")] || !s.Threads["99"].Stopped {
				t.Fatal("failed to isolate consent from rejected batch")
			}
		})
	}
}
