package main

import (
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"

	"projectpoutinev2/internal/reportwire"
)

const exportPath = "reporting/exports"

func reportBody(day time.Time, daily bool) string {
	return fmt.Sprintf(`{"from":"%s","to":"%s","zone":"America/Toronto","daily":%t}`,
		day.Format(time.DateOnly), day.AddDate(0, 0, 2).Format(time.DateOnly), daily)
}

type exportEndpoint struct {
	client       *http.Client
	base, cookie string
}

func (e exportEndpoint) issue(t *testing.T, body string) string {
	t.Helper()
	var reply struct{ ID string }
	coreQAResponse(t, e.client, coreQARequest(e.base, e.cookie, exportPath, body), 201, &reply)
	if len(reply.ID) != 26 {
		t.Fatal("missing opaque report identifier")
	}
	return exportPath + "/" + reply.ID
}

type exportResponse struct {
	status int
	body   []byte
	header http.Header
	err    error
}

func (e exportEndpoint) download(path string) exportResponse {
	resp, err := e.client.Do(coreQARequest(e.base, e.cookie, path, ""))
	if err != nil {
		return exportResponse{err: err}
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return exportResponse{resp.StatusCode, b, resp.Header, err}
}

func (res exportResponse) rows(t *testing.T) [][]string {
	t.Helper()
	coreCheck(t, res.err)
	if res.status != 200 || res.header.Get("Content-Type") != reportwire.ContentType ||
		res.header.Get("Content-Disposition") != reportwire.Disposition || res.header.Get("Cache-Control") != "private, no-store" {
		t.Fatalf("expected a non-cacheable CSV attachment, got status %d", res.status)
	}
	rows, err := csv.NewReader(bytes.NewReader(res.body)).ReadAll()
	coreCheck(t, err)
	return rows
}

// REP-2. Rolling back just this profile must keep the original 16-column API.
func testExportRollback(t *testing.T, srv *httptest.Server, analyst string, day time.Time) {
	e := exportEndpoint{srv.Client(), srv.URL, analyst}
	path := e.issue(t, strings.Replace(reportBody(day, false), `,"daily":false`, "", 1))
	rows := e.download(path).rows(t)
	if len(rows) != 3 || len(rows[0]) != 16 || rows[1][5] != "Tenant" || rows[2][5] != "Queue" || e.download(path).status != 404 {
		t.Fatal("legacy embedded report or single-use enforcement changed")
	}
	t.Log("REP-2 embedded CSV rollback and replay denial passed")
}

// Each gateway is pinned to a different real export process by loopback DNS.
// All requests still use production HTTPS identities, cookies and authorization.
func testExportReplicas(t *testing.T, f coreFixture, app *application, dirs map[string]string, day time.Time,
	analyst, sibling, peer, foreign string, killA, restartA func(), lost <-chan *httptest.ResponseRecorder) {
	t.Helper()
	const mode = "report-exports"
	const addr = "127.0.0.1:18543"
	g, err := newCoreGateway(mode, dirs["platform-tenant"], false, false)
	coreCheck(t, err)
	g.transport.DialContext = func(ctx context.Context, network, host string) (net.Conn, error) {
		if host != coreHost(mode)+":8443" {
			return nil, fmt.Errorf("wrong export destination")
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	defer g.transport.CloseIdleConnections()
	probe := &http.Client{Transport: g.transport, Timeout: time.Second}
	stopB := launchCore(t, mode, addr, dirs[mode], probe)
	defer stopB(syscall.SIGTERM)
	other := &application{identity: app.identity, core: g}
	srv := httptest.NewUnstartedServer(other.routes())
	other.host = srv.Listener.Addr().String()
	other.origin = "https://" + other.host
	srv.StartTLS()
	defer srv.Close()
	a := exportEndpoint{f.client, f.base, analyst}
	b := exportEndpoint{srv.Client(), srv.URL, analyst}
	b.client.Timeout = 10 * time.Second
	body := reportBody(day, true)
	f.call(analyst, exportPath, strings.Replace(body, "{", `{"tenantId":"`+f.other+`",`, 1), 401, nil)
	f.call(analyst, exportPath, strings.Replace(body, "{", `{"userId":"`+f.task+`",`, 1), 401, nil)
	f.call(analyst, exportPath, strings.Replace(body, "Toronto", "Invalid", 1), 422, nil)
	f.call(f.admin, exportPath, body, 403, nil)
	path := a.issue(t, body)
	for _, cookie := range []string{sibling, peer, foreign} {
		f.call(cookie, path, "", 404, nil)
	}
	f.call(f.admin, path, "", 403, nil)
	f.call(analyst, path+"?preview=1", "", 404, nil)
	f.call(analyst, "ignored/../"+path, "", 404, nil)
	f.call(analyst, strings.Replace(path, "reporting/", "reporting/a%2Fb/../", 1), "", 404, nil)
	f.call(analyst, strings.Replace(path, "exports/", "exports//", 1), "", 404, nil)
	for _, kind := range []string{"HEAD", "Range", "duplicate"} {
		req := coreQARequest(a.base, a.cookie, path, "")
		want := 404
		switch kind {
		case "HEAD":
			req.Method = http.MethodHead
			want = 405
		case "Range":
			req.Header.Set("Range", "bytes=0-1")
		case "duplicate":
			req.Header.Add("Cookie", sibling)
			want = 401
		}
		resp, err := a.client.Do(req)
		coreCheck(t, err)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("unsafe %s claim returned %d", kind, resp.StatusCode)
		}
	}
	// Change the source after issue. B must serve the original snapshot.
	rename := func(name string) {
		_, err := f.db.ExecContext(t.Context(), "UPDATE v2_routing.queues SET name=$1 WHERE tenant_id=$2 AND id=$3", name, f.tenant, f.queue)
		coreCheck(t, err)
	}
	rename("=Formula")
	killA()
	f.call(analyst, exportPath, body, 503, nil)
	f.call(analyst, path, "", 503, nil)
	rows := b.download(path).rows(t)
	if len(rows) != 5 || len(rows[0]) != 18 || rows[2][6] != "Priority" || rows[3][5] != "Day" ||
		rows[3][7] != "1" || rows[3][16] != day.Format(time.DateOnly) || rows[4][7] != "0" || rows[4][17] != "0" {
		t.Fatal("snapshot changed or missing daily and empty-day rows")
	}
	restartA()
	f.call(analyst, path, "", 404, nil)
	old := b.issue(t, body)
	path = a.issue(t, body)
	f.call(analyst, old, "", 404, nil)
	start := make(chan struct{})
	results := make(chan exportResponse, 2)
	for _, endpoint := range []exportEndpoint{a, b} {
		go func() { <-start; results <- endpoint.download(path) }()
	}
	close(start)
	first, second := <-results, <-results
	if first.status == 404 {
		first, second = second, first
	}
	if second.status != 404 || first.rows(t)[2][6] != "'=Formula" {
		t.Fatalf("expected one formula-safe claim, got %d and %d", first.status, second.status)
	}
	rename("Priority")
	path = a.issue(t, body)
	_, err = f.db.ExecContext(t.Context(), "UPDATE v2_exports.slots SET expires_at=clock_timestamp() WHERE tenant_id=$1", f.tenant)
	coreCheck(t, err)
	f.call(analyst, path, "", 404, nil)
	path = a.issue(t, body)
	req := coreQARequest(a.base, a.cookie, path, "")
	req.Header.Set("Test-Drop-Reply", "yes")
	req.Close = true
	if resp, err := a.client.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("lost claim response was retried")
	}
	select {
	case rec := <-lost:
		if rec.Code != 200 {
			t.Fatal("claim did not commit before reply loss")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing lost export reply")
	}
	if b.download(path).status != 404 {
		t.Fatal("ambiguous download was replayable")
	}
	b.download(a.issue(t, body)).rows(t)
	t.Log("REP-2 HRP-5 export isolation, replica failure, atomic race, formula labels, expiry and lost response passed")
}
