package guardedweb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPinnedLoopback(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		switch r.URL.Path {
		case "/ok":
			w.Write([]byte(`{"data":{"key":"ok"}}`))
		case "/redirect":
			http.Redirect(w, r, "/ok", 307)
		case "/error":
			w.WriteHeader(503)
		case "/gzip":
			w.Header().Set("Content-Encoding", "gzip")
			w.Write([]byte("compressed"))
		case "/large":
			w.Write([]byte(strings.Repeat("x", 65537)))
		default:
			t.Error("unexpected destination")
		}
	}))
	defer server.Close()
	for _, url := range []string{"https://example.com:443/ok", "https://127.0.0.1:443@localhost:80/ok", server.URL + "/../ok", server.URL + "/ok?secret=x", server.URL + "//other", strings.Replace(server.URL, "https", "http", 1)} {
		if _, err := New("t", url, server.Certificate()); err == nil {
			t.Fatalf("accepted %s", url)
		}
	}
	for _, path := range []string{"/ok", "/redirect", "/error", "/gzip", "/large"} {
		c, err := New("t", server.URL+path, server.Certificate())
		if err != nil {
			t.Fatal(err)
		}
		before := count.Load()
		if _, err := c.Post(context.Background(), "other", "press", nil, nil); err != ErrDenied {
			t.Fatal("wrong tenant")
		}
		got, err := c.Post(context.Background(), "t", "press", map[string]string{"value": "ok"}, map[string]string{"field": "/data/key"})
		if path == "/ok" {
			if err != nil || got["field"] != "ok" {
				t.Fatal(err)
			}
		} else if err != ErrUnknown || got != nil {
			t.Fatalf("unexpected %s outcome", path)
		}
		if count.Load() != before+1 {
			t.Fatal("retry or redirect")
		}
	}
	c, _ := New("t", server.URL+"/ok", server.Certificate())
	got, err := c.Post(context.Background(), "t", "atomic", nil, map[string]string{"valid": "/data/key", "bad": "/missing"})
	if got != nil || err != ErrUnknown {
		t.Fatal("partial response applied")
	}
}
