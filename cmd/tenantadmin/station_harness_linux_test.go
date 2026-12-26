//go:build callbackstationqa

package main

import (
	"database/sql"
	"io"
	"net"
	"net/http"
	"os"
	"testing"
	"time"
)

// The isolated Platform test passes a pre-bound Unix socket as fd 3. The
// child serves the actual setup handler with only the tenant admin role.
func TestStationSetupServer(t *testing.T) {
	const db = "host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable"
	if os.Getenv("V2_VOICE_TEST_DSN") != db || os.Getenv("V2_SETUP_FD") != "3" {
		t.Skip("requires the isolated station fixture")
	}
	socket := os.NewFile(3, "setup")
	ln, err := net.FileListener(socket)
	socket.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	conn, err := sql.Open("pgx", db+" role=v2_tenant_admin")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	server := &http.Server{Handler: service{conn}, ReadHeaderTimeout: time.Second}
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		server.Close()
	}()
	if err := server.Serve(ln); err != http.ErrServerClosed {
		t.Fatal(err)
	}
}
