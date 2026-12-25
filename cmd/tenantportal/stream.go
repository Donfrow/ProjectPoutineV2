package main

import (
	"bufio"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"projectpoutinev2/internal/workspacewire"
)

// Leave capacity for ordinary requests on the shared 64-connection transport.
var streamSlots = make(chan struct{}, 32)

// TLS exposes CloseWrite. Hide that optional method from ReverseProxy so
// upstream EOF also releases a silent client and its portal slot immediately.
type streamConn struct{ net.Conn }

func (c streamConn) Write(b []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return 0, err
	}
	return c.Conn.Write(b)
}

type streamWriter struct{ http.ResponseWriter }

func (w streamWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err != nil {
		return nil, nil, err
	}
	// Hijacking removes normal HTTP deadlines, including the handshake write.
	if err := conn.SetReadDeadline(time.Now().Add(15 * time.Minute)); err != nil {
		conn.Close()
		return nil, nil, err
	}
	client := streamConn{conn}
	rw.Writer = bufio.NewWriter(client)
	return client, rw, nil
}

// Retain only the validated browser handshake and the already verified
// session. The private hop uses the portal's pinned tenant TLS transport.
func (p portal) proxyStream(w http.ResponseWriter, r *http.Request, cookie *http.Cookie) {
	proof, ok := workspacewire.Upgrade(r, "https://"+r.Host)
	if !ok {
		fail(w, 403)
		return
	}
	select {
	case streamSlots <- struct{}{}:
		defer func() { <-streamSlots }()
	default:
		fail(w, 503)
		return
	}
	target, _ := url.Parse(upstream)
	proxy := httputil.ReverseProxy{
		Transport: p.client.Transport,
		ErrorLog:  log.New(io.Discard, "", 0),
		Rewrite: func(q *httputil.ProxyRequest) {
			q.SetURL(target)
			q.Out.Header = make(http.Header)
			q.Out.Header.Set("Origin", upstream)
			q.Out.Header.Set("Connection", "Upgrade")
			q.Out.Header.Set("Upgrade", "websocket")
			q.Out.Header.Set("Sec-WebSocket-Version", "13")
			q.Out.Header.Set("Sec-WebSocket-Key", r.Header.Get("Sec-WebSocket-Key"))
			q.Out.Header.Set("Sec-WebSocket-Protocol", workspacewire.Protocol+", ticket."+proof)
			q.Out.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie.Value})
		},
		ModifyResponse: func(res *http.Response) error {
			if res.StatusCode != 101 || len(res.Header.Values("Sec-WebSocket-Protocol")) != 1 ||
				res.Header.Get("Sec-WebSocket-Protocol") != workspacewire.Protocol ||
				len(res.Header.Values("Sec-WebSocket-Accept")) != 1 {
				return http.ErrNotSupported
			}
			accept := res.Header.Get("Sec-WebSocket-Accept")
			res.Header = make(http.Header)
			res.Header.Set("Connection", "Upgrade")
			res.Header.Set("Upgrade", "websocket")
			res.Header.Set("Sec-WebSocket-Protocol", workspacewire.Protocol)
			res.Header.Set("Sec-WebSocket-Accept", accept)
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { fail(w, 502) },
	}
	proxy.ServeHTTP(streamWriter{w}, r)
}
