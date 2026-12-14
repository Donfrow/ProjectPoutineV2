package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

type physicalTerminalPairTestTransport func(*http.Request) (*http.Response, error)

func (transport physicalTerminalPairTestTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	return transport(request)
}

func TestPhysicalTerminalPairReporterRequiresExactDurableAck(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	raw := []byte("{\"version\":6}")
	record := physicalTerminalPairSpoolRecord{Digest: physicalTerminalPairBodyDigest(raw), Body: raw}
	for _, name := range []string{"stored", "replayed", "wrong digest", "old clock", "future clock", "noncanonical", "unverified TLS"} {
		t.Run(name, func(t *testing.T) {
			count := 0
			client := &http.Client{Transport: physicalTerminalPairTestTransport(func(request *http.Request) (*http.Response, error) {
				count++
				body, err := io.ReadAll(request.Body)
				if err != nil || !bytes.Equal(body, raw) || request.GetBody != nil || request.Method != http.MethodPost ||
					request.URL.Host != voicewire.ServerName || request.URL.Path != physicalTerminalPairBusinessPath {
					t.Fatal("physical terminal pair client changed the one original canonical POST")
				}
				ack := physicalTerminalPairAck{Outcome: "stored", RecordedAt: now, Digest: record.Digest}
				if name == "replayed" {
					ack.Outcome = "replayed"
				}
				switch name {
				case "wrong digest":
					ack.Digest = strings.Repeat("a", 64)
				case "old clock":
					ack.RecordedAt = now.Add(-time.Second)
				case "future clock":
					ack.RecordedAt = now.Add(time.Minute)
				}
				encoded, err := json.Marshal(ack)
				if err != nil {
					t.Fatal(err)
				}
				if name != "noncanonical" {
					encoded = append(encoded, '\n')
				}
				secure := &tls.ConnectionState{Version: tls.VersionTLS13, ServerName: voicewire.ServerName, VerifiedChains: [][]*x509.Certificate{{{}}}}
				if name == "unverified TLS" {
					secure.VerifiedChains = nil
				}
				header := http.Header{}
				header.Set("Content-Type", "application/json")
				return &http.Response{StatusCode: http.StatusOK, Header: header, TLS: secure, Body: io.NopCloser(bytes.NewReader(encoded))}, nil
			})}
			ack, err := postPhysicalTerminalPair(context.Background(), client, record, now)
			success := name == "stored" || name == "replayed"
			if (err == nil) != success || (success && ack.Outcome != name) || count != 1 {
				t.Fatalf("unexpected terminal pair acknowledgement or request count: %v, requests=%d", err, count)
			}
		})
	}
}

func TestPhysicalTerminalPairReporterSpoolRejectsChangedBytes(t *testing.T) {
	body := []byte("{\"version\":6}")
	record := physicalTerminalPairSpoolRecord{Digest: physicalTerminalPairBodyDigest(body), Body: body}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	replayed, err := decodePhysicalTerminalPairSpoolRecord(raw)
	if err != nil || !bytes.Equal(replayed.Body, body) || replayed.Digest != record.Digest {
		t.Fatalf("cold replay changed the exact compact body: %v", err)
	}
	changed := bytes.Replace(raw, body, []byte("{\"version\":5}"), 1)
	if _, err := decodePhysicalTerminalPairSpoolRecord(changed); err == nil {
		t.Fatal("changed bytes passed replay digest verification")
	}
	if _, err := decodePhysicalTerminalPairSpoolRecord(append(raw, '\n')); err == nil {
		t.Fatal("noncanonical replay spool accepted")
	}
}
