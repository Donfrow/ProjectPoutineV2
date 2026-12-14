package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

func TestPhysicalParkReceiverDefaultsOff(t *testing.T) {
	for _, name := range []string{parkProfileEnv, parkDBEnv, parkCAEnv, parkLeafEnv, parkTenantEnv, parkRuntimeEnv} {
		t.Setenv(name, "")
	}
	if service, err := configuredCallbackPhysicalParkTransport(t.Context(), true); service != nil || err != nil {
		t.Fatalf("absent profile changed default startup: %v", err)
	}
	t.Setenv(parkProfileEnv, "installed-local")
	if service, err := configuredCallbackPhysicalParkTransport(t.Context(), true); service != nil || err == nil {
		t.Fatal("partial Park profile was accepted")
	}
}

func TestPhysicalParkReceiverTLSHandshake(t *testing.T) {
	serverIdentity := newStationServiceFixtureTLS(t)
	root, approved, unpinned := newCallbackFixtureClients(t, voicewire.CallbackPhysicalParkProofName)
	roots := x509.NewCertPool()
	roots.AddCert(serverIdentity.ca)
	park := &callbackPhysicalParkTransport{clientCA: root, leaf: sha256.Sum256(approved.Certificate[0])}
	if err := park.addClientCA(roots, nil); err != nil {
		t.Fatal(err)
	}
	app := application{callbackPhysicalParkTransport: park}
	server := httptest.NewUnstartedServer(app.privateVoiceHandler(http.NotFoundHandler()))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{serverIdentity.server},
		ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, VerifyConnection: app.verifyPrivateVoiceTLS}
	server.StartTLS()
	t.Cleanup(server.Close)
	for _, tc := range []struct {
		name   string
		cert   tls.Certificate
		path   string
		status int
	}{
		{"pinned reporter", approved, voicewire.CallbackPhysicalParkProofPath, http.StatusMethodNotAllowed},
		{"unpinned reporter", unpinned, voicewire.CallbackPhysicalParkProofPath, 0},
		{"legacy caller", serverIdentity.switcher, voicewire.CallbackPhysicalParkProofPath, http.StatusForbidden},
		{"other purpose", approved, voicewire.Path, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := serverIdentity.client(t, tc.cert).Get(server.URL + tc.path)
			if err != nil && tc.status == 0 {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.status {
				t.Fatalf("got HTTP %d, want %d (0 means handshake rejection)", resp.StatusCode, tc.status)
			}
		})
	}
}

func TestPhysicalParkReceiverChecksScopeBeforeDatabase(t *testing.T) {
	tenant := "b2a54ce3-ed0c-4936-87e0-f212a19dc179"
	runtime := "a36cd2bf-a7ba-4cb1-b5ac-0aa67109846a"
	other := "7b8535cf-5fe5-42e5-8b12-4eb85c3e976a"
	station := "6f5561e1-6fa7-4a03-87b4-9a5d7fe0290a"
	recipient := "55821427-a80e-4a33-9660-660ec4ce5612"
	now := time.Now().UTC().Truncate(time.Microsecond)
	digest := strings.Repeat("ab", sha256.Size)
	fact := func(leg string, sequence int64) voicewire.CallbackPhysicalParkProofFact {
		return voicewire.CallbackPhysicalParkProofFact{Leg: leg, Sequence: sequence, RawAt: now}
	}
	proof := voicewire.CallbackPhysicalParkProof{
		StationPark: voicewire.CallbackPhysicalParkProofAnchor{Tenant: tenant, Runtime: runtime, Attempt: other,
			Core: other, Generation: other, Park: fact(station, 10), CommitAt: now},
		AdmissionScope: voicewire.CallbackPhysicalParkAdmissionScope{Runtime: runtime, Attempt: other,
			SwitchCore: other, AdapterBoot: other, Nonce: other, Station: station, Recipient: recipient,
			CapabilityDigest: digest, ReceiptPublicKey: digest, OriginalDeadline: now.Add(time.Second),
			EffectiveDeadline: now.Add(500 * time.Millisecond)},
		Admission: voicewire.CallbackPhysicalParkNativeAdmission{Branch: "z9hG4bK-proof", CSeq: 1,
			NativeSentUs: now.UnixMicro(), KernelRxNs: now.UnixNano(), NativeCommitUs: now.UnixMicro(),
			WireDigest: digest, Signature: strings.Repeat("ab", 64)},
		Answer: fact(recipient, 11), RecipientPark: fact(recipient, 12), ObservedAt: now,
	}
	proofBody, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	proofDigest := sha256.Sum256(proofBody)
	envelope := voicewire.CallbackPhysicalParkProofEnvelope{Version: voicewire.CallbackPhysicalParkProofVersion,
		Proof: proof, ProofDigest: hex.EncodeToString(proofDigest[:]), AnchorDigest: digest, V4GrantDigest: digest}
	body, err := json.Marshal(envelope)
	if err != nil || !envelope.Valid() {
		t.Fatal("invalid Park wire fixture", err)
	}
	for _, tc := range []struct {
		scope callbackPhysicalEndScope
		want  int
	}{
		{callbackPhysicalEndScope{tenant: other, runtime: runtime}, http.StatusForbidden},
		{callbackPhysicalEndScope{tenant: tenant, runtime: other}, http.StatusForbidden},
		{callbackPhysicalEndScope{tenant: tenant, runtime: runtime}, http.StatusServiceUnavailable},
	} {
		r := httptest.NewRequest(http.MethodPost, "https://"+voicewire.ServerName+voicewire.CallbackPhysicalParkProofPath, bytes.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		recordCallbackPhysicalParkProof(w, r, nil, parkLocalRole, tc.scope, [sha256.Size]byte{})
		if w.Code != tc.want {
			t.Errorf("scope %+v returned HTTP %d, want %d", tc.scope, w.Code, tc.want)
		}
	}
}

func TestPhysicalParkReceiverPinsPathAndClient(t *testing.T) {
	root := &x509.Certificate{Raw: []byte("park root"), RawSubjectPublicKeyInfo: []byte("park key")}
	other := &x509.Certificate{Raw: []byte("other root"), RawSubjectPublicKeyInfo: []byte("other key")}
	leaf := &x509.Certificate{Raw: []byte("exact Park reporter"), DNSNames: []string{voicewire.CallbackPhysicalParkProofName},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	prefix := &callbackPhysicalParkTransport{clientCA: root, leaf: sha256.Sum256(leaf.Raw)}
	if err := prefix.addClientCA(x509.NewCertPool(), nil, &x509.Certificate{RawSubjectPublicKeyInfo: root.RawSubjectPublicKeyInfo}); err == nil {
		t.Fatal("accepted a separate root with the same key")
	}
	wrong := *leaf
	wrong.Raw = []byte("wrong Park reporter")
	legacy := &x509.Certificate{Raw: []byte("legacy leaf"), DNSNames: []string{voicewire.SwitchName}}
	state := func(leaf *x509.Certificate, roots ...*x509.Certificate) *tls.ConnectionState {
		conn := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
		for _, ca := range roots {
			conn.VerifiedChains = append(conn.VerifiedChains, []*x509.Certificate{leaf, ca})
		}
		return conn
	}
	handler := prefix.privateHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, tc := range []struct {
		desc, path string
		conn       *tls.ConnectionState
		status     int
	}{
		{"exact Park reporter", voicewire.CallbackPhysicalParkProofPath, state(leaf, root), http.StatusMethodNotAllowed},
		{"other certificate", voicewire.CallbackPhysicalParkProofPath, state(&wrong, root), http.StatusForbidden},
		{"other root", voicewire.CallbackPhysicalParkProofPath, state(leaf, other), http.StatusForbidden},
		{"mixed root chains", voicewire.CallbackPhysicalParkProofPath, state(leaf, root, other), http.StatusForbidden},
		{"cross-purpose Park reporter", voicewire.Path, state(leaf, root), http.StatusForbidden},
		{"legacy traffic", voicewire.Path, state(legacy, other), http.StatusNoContent},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "https://"+voicewire.ServerName+tc.path, nil)
			r.TLS = tc.conn
			reply := httptest.NewRecorder()
			handler.ServeHTTP(reply, r)
			if reply.Code != tc.status {
				t.Fatalf("got status %d, want %d", reply.Code, tc.status)
			}
		})
	}
}
