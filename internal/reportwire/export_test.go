package reportwire

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const id = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"

func TestExactRoutes(t *testing.T) {
	for _, tc := range []struct {
		method, path, header string
		want                 bool
	}{
		{"POST", "", "", true},
		{"GET", "/" + id, "", true},
		{"GET", "", "", false},
		{"POST", "/" + id, "", false},
		{"HEAD", "/" + id, "", false},
		{"GET", "/" + id + "?", "", false},
		{"GET", "/" + id + "?preview=1", "", false},
		{"POST", "?preview=1", "", false},
		{"GET", "/" + id, "If-Match", false},
		{"GET", "/" + id, "Range", false},
		{"GET", "/" + id, "Sec-Purpose", false},
		{"POST", "", "Content-Type", false},
		{"GET", "/%41" + id[1:], "", false},
		{"GET", "/" + id[:25], "", false},
		{"GET", "/" + strings.ToLower(id), "", false},
		{"GET", "/" + id + "/other", "", false},
	} {
		r := httptest.NewRequest(tc.method, Path+tc.path, nil)
		r.Header.Set("Content-Type", "application/json")
		if tc.header != "" {
			r.Header.Add(tc.header, "")
		}
		if ValidRequest(r) != tc.want {
			t.Errorf("%s %s %s", tc.method, tc.path, tc.header)
		}
	}
}

func TestConsumeNeverReplayed(t *testing.T) {
	var claims atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/warm" {
			w.WriteHeader(204)
			return
		}
		if r.ContentLength != 0 || r.Method != "GET" {
			t.Error("unexpected request body or method")
		}
		claims.Add(1)
		panic(http.ErrAbortHandler) // upstream consumes, then disconnects
	}))
	defer srv.Close()
	client := srv.Client()
	client.Timeout = 3 * time.Second
	warm, err := client.Get(srv.URL + "/warm")
	if err != nil {
		t.Fatal(err)
	}
	warm.Body.Close()
	req, err := http.NewRequest("GET", srv.URL+Path+"/"+id, nil)
	if err != nil {
		t.Fatal(err)
	}
	Prepare(req)
	var reused atomic.Bool
	trace := &httptrace.ClientTrace{GotConn: func(info httptrace.GotConnInfo) { reused.Store(info.Reused) }}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	if res, err := client.Do(req); err == nil {
		res.Body.Close()
		t.Fatal("lost response was accepted")
	}
	if got := claims.Load(); got != 1 || !reused.Load() {
		t.Fatalf("%d requests reached the one-use endpoint, reused=%t", got, reused.Load())
	}
}

func TestValidateBeforeWriting(t *testing.T) {
	const ticket = `{"id":"` + id + `"}`
	base := "3.44.1,UTC,2026-12-24T00:00:00Z,2026-12-25T00:00:00Z,2026-12-25T05:23:00Z,"
	total := base + "Tenant,,3,2,3,0,0,2,0,0,"
	legacy := strings.Join(CSVHeader(false), ",") + "\r\n" + total + "\r\n"
	daily := strings.Join(CSVHeader(true), ",") + "\r\n" + total + ",,1\r\n"
	withDay := daily + base + "Day,,3,2,,,,2,,,,2026-12-24,1\r\n"
	for _, tc := range []struct {
		method          string
		status          int
		body, badHeader string
		want            bool
	}{
		{"GET", 200, legacy, "", true},
		{"GET", 200, withDay, "", true},
		{"GET", 200, daily, "", false},
		{"GET", 200, legacy, "Set-Cookie", true},
		{"GET", 200, legacy, "Content-Range", false},
		{"GET", 200, legacy, "Content-Disposition", false},
		{"GET", 200, legacy, "Cache-Control", false},
		{"GET", 200, legacy, "Content-Type", false},
		{"GET", 200, legacy, "Content-Encoding", false},
		{"GET", 200, strings.Repeat("x", MaxCSVBytes+1), "", false},
		{"GET", 200, "<html>error</html>", "", false},
		{"GET", 200, legacy + "incomplete,row\r\n", "", false},
		{"GET", 200, legacy + base + "Queue,=SUM(1),,,1,0,0,0,,,\r\n", "", false},
		{"GET", 200, legacy + base + "Queue,'=SUM(1),,,1,0,0,0,,,\r\n", "", true},
		{"GET", 206, legacy, "", false},
		{"GET", 201, ticket, "", false},
		{"GET", 404, `{"error":"expired"}`, "", true},
		{"GET", 404, `{"error":"expired","secret":"no"}`, "", false},
		{"POST", 201, ticket, "", true},
		{"POST", 201, ticket, "Location", false},
		{"POST", 201, `{"id":"bad"}`, "", false},
		{"POST", 201, `{"id":"bad","id":"` + id + `"}`, "", false},
		{"POST", 201, `{"id":"` + id + `","other":"bad"}`, "", false},
		{"POST", 202, ticket, "", false},
		{"POST", 200, ticket, "", false},
		{"POST", 429, `{"error":"full"}`, "", true},
		{"POST", 307, ticket, "Location", false},
	} {
		h := http.Header{"Content-Type": {"application/json"}, "Cache-Control": {"no-store"}, "Retry-After": {"3"}}
		if tc.method == "GET" && tc.status == 200 {
			h.Set("Content-Type", ContentType)
			h.Set("Cache-Control", "private, no-store")
			h.Set("Content-Disposition", Disposition)
		}
		if tc.badHeader != "" {
			h.Add(tc.badHeader, "unsafe")
		}
		w := httptest.NewRecorder()
		res := &http.Response{StatusCode: tc.status, Header: h, Body: io.NopCloser(strings.NewReader(tc.body))}
		ok := CopyResponse(w, tc.method, res)
		if ok != tc.want || !ok && (w.Body.Len() != 0 || len(w.Header()) != 0) ||
			ok && (w.Code != tc.status || w.Body.String() != tc.body || w.Header().Get("Set-Cookie") != "" || (tc.status == 429) != (w.Header().Get("Retry-After") == "3")) {
			t.Errorf("%s %d %s bytes=%d accepted=%t want=%t", tc.method, tc.status, tc.badHeader, len(tc.body), ok, tc.want)
		}
	}
}
