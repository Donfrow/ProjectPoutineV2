package whatsapp

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func labThread(t *testing.T, dir string, now *int64) (*Fixture, string, AssignmentGuard) {
	t.Helper()
	f := openLab(t, dir, binding, now)
	url := hook(t, f)
	expect(t, url, inboundText(binding, "wamid.+/a==", "hello", *now), 200)
	s, err := f.load()
	if err != nil {
		t.Fatal(err)
	}
	key := s.Threads["99"].Task
	s.Outbox["link/"+key] = "interaction"
	if err = f.save(s); err != nil {
		t.Fatal(err)
	}
	return f, url, func(task string, run func(Assignment) error) error {
		if task != key {
			return ErrUnavailable
		}
		return run(Assignment{Access{binding.Tenant, binding.Connection, key, "session", "user", "3"}, "active"})
	}
}

func localCloud(t *testing.T, h http.HandlerFunc) (Sender, CloudConfig) {
	t.Helper()
	peer := httptest.NewTLSServer(h)
	t.Cleanup(peer.Close)
	pool := x509.NewCertPool()
	pool.AddCert(peer.Certificate())
	cert := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw}))
	cfg := CloudConfig{"v24.0", "8.8.8.8", token, cert}
	return cloudSender(cfg.Version, binding.Phone, cfg.Token, peer.Listener.Addr().String(), &tls.Config{ServerName: "example.com", RootCAs: pool, MinVersion: tls.VersionTLS12}), cfg
}

func TestCloudDelivery(t *testing.T) {
	now := int64(epoch)
	dir := t.TempDir()
	f, url, guard := labThread(t, dir, &now)
	var calls atomic.Int32
	marker := make(chan string, 4)
	provider, _ := localCloud(t, func(w http.ResponseWriter, r *http.Request) {
		var wire struct {
			Product     string `json:"messaging_product"`
			Type, To    string
			Text        struct{ Body string }
			Correlation string `json:"biz_opaque_callback_data"`
		}
		if r.Method != "POST" || r.Host != graphHost || r.URL.Path != "/v24.0/456/messages" || r.Header.Get("Authorization") != "Bearer "+token ||
			json.NewDecoder(r.Body).Decode(&wire) != nil || wire.Product != "whatsapp" || wire.Type != "text" || wire.To != "99" || wire.Text.Body != "reply" || !strings.HasPrefix(wire.Correlation, "pp.") {
			t.Error("invalid Cloud payload or destination")
		}
		marker <- wire.Correlation
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"messaging_product":"whatsapp","contacts":[{"wa_id":"99","input":"99"}],"messages":[{"id":"wamid.1"}]}`)
		case 2:
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error":{"code":130429}}`)
		default:
			w.WriteHeader(500)
		}
	})
	r := Request{"first", "text", "reply"}
	// A canceled TLS dial cannot have reached the provider. The next reply
	// must remain possible without a delivery receipt for that attempt.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	noDial := func(_ context.Context, send Send, gate func(func() error) error) Outcome {
		return provider(canceled, send, gate)
	}
	beforeSend := Request{"canceled", "text", "reply"}
	first, err := f.Delivery(t.Context(), "interaction", guard, noDial, &beforeSend)
	if err != nil || len(first.Replies) != 1 || first.Replies[0].Status != "failed" || calls.Load() != 0 {
		t.Fatal("canceled connection was treated as a possible delivery", err)
	}
	now += 6
	deliver := func(req *Request, want string) Delivery {
		t.Helper()
		view, err := f.Delivery(t.Context(), "interaction", guard, provider, req)
		if err != nil || len(view.Replies) == 0 || view.Replies[len(view.Replies)-1].Status != want {
			t.Fatalf("status want %s, got %#v %v", want, view, err)
		}
		return view
	}
	if got := deliver(&r, "accepted"); got.CanReply || got.Reason != "throttled" {
		t.Fatal("missing pair throttle")
	}
	deliver(&r, "accepted")
	<-marker
	expect(t, url, status("read"), 200)
	expect(t, url, strings.Replace(status("sent"), `"status":"sent"`, `"status":"failed","status":"sent"`, 1), 400)
	expect(t, url, status("sent"), 200)
	deliver(nil, "read")
	changed := r
	changed.Text = "changed"
	if _, err := f.Delivery(t.Context(), "interaction", guard, provider, &changed); !errors.Is(err, ErrConflict) {
		t.Fatal("request rebound")
	}
	r.ID = "second"
	if _, err := f.Delivery(t.Context(), "interaction", guard, provider, &r); !errors.Is(err, ErrThrottle) {
		t.Fatal("bypassed pair throttle")
	}
	now += 6
	deliver(&r, "failed")
	<-marker
	now += 10
	f.Close()
	f = openLab(t, dir, binding, &now)
	if deliver(nil, "failed").Reason != "throttled" {
		t.Fatal("lost provider throttle")
	}
	now += 110
	r.ID = "third"
	if deliver(&r, "unknown").Reason != "unconfirmed" {
		t.Fatal("uncertain send did not pause replies")
	}
	opaque := <-marker
	f.Close()
	f = openLab(t, dir, binding, &now)
	url = hook(t, f)
	now += 10
	deliver(&r, "unknown")
	r.ID = "fourth"
	if _, err := f.Delivery(t.Context(), "interaction", guard, provider, &r); !errors.Is(err, ErrConflict) {
		t.Fatal("sent over unconfirmed delivery")
	}
	receipt := event(binding, "statuses", fmt.Sprintf(`{"id":"wamid.2==","recipient_id":"99","status":"delivered","timestamp":"%d","biz_opaque_callback_data":"%s"}`, now, opaque))
	if post(url, receipt, "wrong") != 403 {
		t.Fatal("unsigned status accepted")
	}
	deliver(nil, "unknown")
	expect(t, url, receipt, 200)
	expect(t, url, receipt, 200)
	if !deliver(nil, "delivered").CanReply || calls.Load() != 3 {
		t.Fatal("lost receipt or duplicated send")
	}
	expect(t, url, strings.Replace(receipt, "wamid.2==", "wamid.3", 1), 409)
	if deliver(nil, "conflict").CanReply {
		t.Fatal("rebound provider receipt")
	}
}

func TestCloudTransport(t *testing.T) {
	for _, tc := range []struct {
		code         int
		body, status string
	}{
		{200, `{"messaging_product":"whatsapp","contacts":[{"wa_id":"98"}],"messages":[{"id":"wamid.1"}]}`, "unknown"},
		{200, `{"messaging_product":"whatsapp","contacts":[{"wa_id":"99"}],"messages":[{"id":"wamid.1","id":"wamid.2"}]}`, "unknown"},
		{400, `{"error":{"code":100}}`, "failed"},
		{408, `{"error":{"code":408}}`, "unknown"},
		{307, `{}`, "unknown"},
	} {
		var calls atomic.Int32
		provider, cfg := localCloud(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Location", "https://example.invalid")
			w.WriteHeader(tc.code)
			fmt.Fprint(w, tc.body)
		})
		if _, err := NewSender(cfg, binding.Phone); err != nil {
			t.Fatal(err)
		}
		for _, ip := range []string{"localhost", "127.0.0.1", "10.0.1.2", "::1", "192.0.2.1", "169.254.169.254", "8.8.8.8:443"} {
			cfg.IP = ip
			if _, err := NewSender(cfg, binding.Phone); err == nil {
				t.Fatal("invalid IP allowed")
			}
		}
		reply := Send{Request: Request{"id", "text", "reply"}, Recipient: "99"}
		result := provider(t.Context(), reply, func(write func() error) error { return write() })
		if result.Status != tc.status || calls.Load() != 1 {
			t.Fatal(tc.code, result)
		}
	}
}

func TestCloudDispatchFences(t *testing.T) {
	for _, reason := range []string{"stopped", "expired", "revoked", "interrupted"} {
		t.Run(reason, func(t *testing.T) {
			now := int64(epoch)
			dir := t.TempDir()
			f, url, guard := labThread(t, dir, &now)
			request := Request{"first", "text", "reply"}
			revoked := false
			check := func(task string, run func(Assignment) error) error {
				if revoked {
					return ErrUnavailable
				}
				return guard(task, run)
			}
			provider := func(ctx context.Context, send Send, gate func(func() error) error) Outcome {
				switch reason {
				case "stopped":
					expect(t, url, inboundText(binding, "stop", " STOP ", now), 200)
				case "expired":
					now += 86400
				case "revoked":
					revoked = true
				case "interrupted":
					f.Close()
				}
				if gate(func() error { t.Fatal("invalid dispatch"); return nil }) == nil {
					t.Fatal("gate unexpectedly released")
				}
				return Outcome{Status: "failed"}
			}
			view, err := f.Delivery(t.Context(), "interaction", check, provider, &request)
			switch reason {
			case "interrupted":
				now += 121
				f = openLab(t, dir, binding, &now)
				view, err = f.Delivery(t.Context(), "interaction", guard, provider, &request)
				if err != nil || view.Reason != "unconfirmed" || view.Replies[0].Status != "unknown" {
					t.Fatal(view, err)
				}
			case "revoked":
				if !errors.Is(err, ErrUnavailable) {
					t.Fatal("revoked actor received history")
				}
			default:
				if err != nil || view.Reason != reason || view.CanReply {
					t.Fatal(view, err)
				}
			}
		})
	}
}
