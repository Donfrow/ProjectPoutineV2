//go:build callbackstationqa

package callbackreceipt

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const (
	Path         = "/internal/callback-receipts/qa/v1/receipt"
	WitnessName  = "callback-witness.projectpoutine-v2.internal"
	ReceiverName = "callback-receipts.projectpoutine-v2.internal"
	maxAckBytes  = 512
)

const storeReceiptSQL = `SELECT boot::text,sequence,digest,outcome
	FROM v2_voice.pilot_store_callback_receipt($1::bytea,$2::bytea)`

var errReceiptNotAcknowledged = errors.New("callback receipt did not receive an exact durable acknowledgment")

func ServerTLS(identity tls.Certificate, clientRoots *x509.CertPool) *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{identity},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clientRoots,
		NextProtos: []string{"http/1.1"},
	}
}

func NewClient(address string, identity tls.Certificate, serverRoots *x509.CertPool) (*http.Client, error) {
	endpoint, err := netip.ParseAddrPort(address)
	if err != nil || !endpoint.Addr().Is4() || !endpoint.Addr().IsLoopback() || endpoint.Port() == 0 ||
		serverRoots == nil || len(identity.Certificate) == 0 || identity.PrivateKey == nil {
		return nil, errors.New("invalid callback receipt loopback client configuration")
	}
	dialer := net.Dialer{Timeout: time.Second}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, target string) (net.Conn, error) {
			if network != "tcp" || target != ReceiverName+":443" {
				return nil, errors.New("unexpected callback receipt dial target")
			}
			return dialer.DialContext(ctx, "tcp4", endpoint.String())
		},
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, ServerName: ReceiverName, RootCAs: serverRoots,
			Certificates: []tls.Certificate{identity}, NextProtos: []string{"http/1.1"},
		},
		TLSHandshakeTimeout: time.Second, ResponseHeaderTimeout: 4 * time.Second,
		IdleConnTimeout: 10 * time.Second, MaxIdleConnsPerHost: 1, MaxResponseHeaderBytes: 4 << 10,
		DisableCompression: true,
	}
	return &http.Client{
		Transport: transport, Timeout: 4500 * time.Millisecond,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

func Send(ctx context.Context, client *http.Client, receipt Receipt) (Ack, error) {
	receipt = receipt.Canonical()
	if client == nil || !receipt.Valid() {
		return Ack{}, errReceiptNotAcknowledged
	}
	body, err := receipt.CanonicalBody()
	if err != nil || len(body) > MaxBodyBytes {
		return Ack{}, errReceiptNotAcknowledged
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+ReceiverName+Path, bytes.NewReader(body))
	if err != nil {
		return Ack{}, errReceiptNotAcknowledged
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return Ack{}, errReceiptNotAcknowledged
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAckBytes+1))
	var ack Ack
	if err != nil || response.StatusCode != http.StatusOK || len(data) > maxAckBytes ||
		!wirejson.Decode(data, &ack) || !ack.Matches(receipt) {
		return Ack{}, errReceiptNotAcknowledged
	}
	return ack, nil
}

func NewHandler(db *sql.DB, host string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if host == "" || r.Host != host || r.URL.EscapedPath() != Path || r.URL.RawQuery != "" || r.URL.ForceQuery {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		fingerprint, trusted := receiptClientFingerprint(r.TLS)
		if !trusted {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || r.Header.Get("Content-Encoding") != "" {
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBodyBytes))
		var receipt Receipt
		if err != nil || !wirejson.Decode(body, &receipt) || !receipt.Valid() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		canonical, err := receipt.CanonicalBody()
		if err != nil || !bytes.Equal(body, canonical) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		ack, status := commitReceipt(ctx, db, fingerprint, body, receipt)
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ack)
	})
}

func receiptClientFingerprint(state *tls.ConnectionState) ([32]byte, bool) {
	if state == nil || state.Version != tls.VersionTLS13 || len(state.PeerCertificates) == 0 {
		return [32]byte{}, false
	}
	leaf := state.PeerCertificates[0]
	if leaf == nil || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != WitnessName ||
		len(leaf.URIs) != 0 || len(leaf.EmailAddresses) != 0 || len(leaf.IPAddresses) != 0 {
		return [32]byte{}, false
	}
	for _, chain := range state.VerifiedChains {
		if len(chain) > 0 && chain[0] != nil && bytes.Equal(chain[0].Raw, leaf.Raw) {
			return sha256.Sum256(leaf.Raw), true
		}
	}
	return [32]byte{}, false
}

func commitReceipt(ctx context.Context, db *sql.DB, fingerprint [32]byte, body []byte, receipt Receipt) (Ack, int) {
	if db == nil {
		return Ack{}, http.StatusServiceUnavailable
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return Ack{}, http.StatusServiceUnavailable
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SET LOCAL synchronous_commit = on"); err != nil {
		return Ack{}, http.StatusServiceUnavailable
	}
	var ack Ack
	var digest []byte
	var sequence int64
	err = tx.QueryRowContext(ctx, storeReceiptSQL, fingerprint[:], body).Scan(&ack.Boot, &sequence, &digest, &ack.Outcome)
	if errors.Is(err, sql.ErrNoRows) {
		return Ack{}, http.StatusForbidden
	}
	if err != nil || sequence <= 0 || ack.Boot != receipt.Scope.SwitchCore || uint64(sequence) != receipt.Sequence {
		return Ack{}, http.StatusServiceUnavailable
	}
	if ack.Outcome == "conflict" {
		return Ack{}, http.StatusConflict
	}
	ack.Sequence, ack.Digest = uint64(sequence), hex.EncodeToString(digest)
	if !ack.Matches(receipt) || tx.Commit() != nil {
		return Ack{}, http.StatusServiceUnavailable
	}
	return ack, http.StatusOK
}
