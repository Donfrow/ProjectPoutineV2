package protecteddigits

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"time"
)

// ServeLoopback is the dedicated private listener used by collect.lua. Both
// endpoints must share a network namespace. Never expose via a Service.
func (r *Receiver) ServeLoopback(ctx context.Context, cert tls.Certificate, clients *x509.CertPool) error {
	return r.serveLoopback(ctx, cert, clients, nil)
}
func (r *Receiver) serveLoopback(ctx context.Context, cert tls.Certificate, clients *x509.CertPool, ready chan struct{}) error {
	if ctx.Err() != nil || clients == nil || len(cert.Certificate) == 0 || cert.PrivateKey == nil || r.lookup == nil || r.now == nil {
		return unavailable
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:19456")
	if err != nil {
		return err
	}
	defer listener.Close()
	if ready != nil {
		close(ready)
	}
	service := &http.Server{
		Handler: r, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second,
		IdleTimeout: time.Second, MaxHeaderBytes: 2048,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	service.SetKeepAlivesEnabled(false)
	stop := context.AfterFunc(ctx, func() { _ = service.Close() })
	defer stop()
	err = service.Serve(tls.NewListener(listener, ServerConfig(cert, clients)))
	if errors.Is(err, http.ErrServerClosed) && ctx.Err() != nil {
		return nil
	}
	return err
}
