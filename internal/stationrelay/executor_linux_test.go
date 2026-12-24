package stationrelay

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"projectpoutinev2/internal/voicewire"
)

const otherExecutorUUID = "90000000-0000-4000-8000-000000000099"

type executorTestInputs struct {
	scope ExecutorScope
	creds ExecutorCredentials
	grant voicewire.CallbackStationClaimV2Response
	now   time.Time
}

func newExecutorTestInputs() executorTestInputs {
	now := time.Now().UTC().Truncate(time.Microsecond)
	issued, deadline := now.Add(-time.Second), now.Add(20*time.Second)
	scope := ExecutorScope{
		Tenant: "10000000-0000-4000-8000-000000000001", Attempt: "10000000-0000-4000-8000-000000000002",
		Runtime: "10000000-0000-4000-8000-000000000003", Request: "10000000-0000-4000-8000-000000000004",
		Binding: "10000000-0000-4000-8000-000000000005", Queue: "10000000-0000-4000-8000-000000000006",
		SwitchCore: "10000000-0000-4000-8000-000000000007", AdapterBoot: "10000000-0000-4000-8000-000000000008",
		ObservationID: "10000000-0000-4000-8000-000000000009", Deadline: deadline,
	}
	creds := ExecutorCredentials{
		Capability: strings.Repeat("ab", sha256.Size), ESLPassword: strings.Repeat("cd", sha256.Size),
		SigningKey: sha256.Sum256([]byte("disposable executor signer key")),
	}
	digest := sha256.Sum256([]byte(creds.Capability))
	scope.TokenDigest = hex.EncodeToString(digest[:])
	grant := voicewire.CallbackStationClaimV2Response{
		Outcome: "stored", Tenant: scope.Tenant, Attempt: scope.Attempt, Runtime: scope.Runtime, Request: scope.Request,
		Binding: scope.Binding, Queue: scope.Queue, SwitchCore: scope.SwitchCore, AdapterBoot: scope.AdapterBoot,
		ObservationID: scope.ObservationID, TokenDigest: scope.TokenDigest, IssuedAt: &issued, Deadline: &deadline,
	}
	return executorTestInputs{scope: scope, creds: creds, grant: grant, now: now}
}

type executorClaimTestReply struct {
	value voicewire.CallbackStationClaimV2Response
	drop  bool
}

type executorClaimTestServer struct {
	t      *testing.T
	root   *x509.CertPool
	leaf   tls.Certificate
	called atomic.Int64
}

func startExecutorClaimTestServer(t *testing.T, in executorTestInputs, replies ...executorClaimTestReply) *executorClaimTestServer {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: in.now.Add(-time.Minute), NotAfter: in.now.Add(3 * time.Minute),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign,
	}
	raw, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err = x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	issue := func(serial int64, name string, usage x509.ExtKeyUsage) tls.Certificate {
		t.Helper()
		pub, private, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		cert := &x509.Certificate{SerialNumber: big.NewInt(serial), DNSNames: []string{name},
			NotBefore: ca.NotBefore, NotAfter: ca.NotAfter, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{usage}}
		der, err := x509.CreateCertificate(rand.Reader, cert, ca, pub, key)
		if err != nil {
			t.Fatal(err)
		}
		return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: private}
	}
	clientLeaf := issue(2, voicewire.CallbackStationExecutorDNS, x509.ExtKeyUsageClientAuth)
	serverLeaf := issue(3, voicewire.ServerName, x509.ExtKeyUsageServerAuth)
	f := &executorClaimTestServer{t: t, root: roots, leaf: clientLeaf}
	want, err := json.Marshal(voicewire.CallbackStationClaimV2Request{
		Tenant: in.scope.Tenant, Attempt: in.scope.Attempt, Runtime: in.scope.Runtime, Request: in.scope.Request,
	})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:9443")
	if err != nil {
		t.Fatal("bind disposable private claim TLS fixture:", err)
	}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	server := &http.Server{
		Protocols: protocols, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second,
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{serverLeaf},
			ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots},
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			index := int(f.called.Add(1)) - 1
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
			if err != nil || r.Method != http.MethodPost || r.Host != voicewire.ServerName ||
				r.URL.RequestURI() != voicewire.CallbackStationClaimV2Path || r.Header.Get("Content-Type") != "application/json" ||
				!bytes.Equal(raw, want) || r.TLS == nil || r.TLS.Version != tls.VersionTLS13 ||
				len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) != 1 ||
				!bytes.Equal(r.TLS.PeerCertificates[0].Raw, clientLeaf.Certificate[0]) {
				t.Error("executor private claim differed from its exact canonical mTLS request")
				w.WriteHeader(http.StatusForbidden)
				return
			}
			if index >= len(replies) {
				t.Error("executor retried the fixed private claim")
				w.WriteHeader(http.StatusConflict)
				return
			}
			reply := replies[index]
			if reply.drop {
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Error("drop private claim response:", err)
					return
				}
				_ = conn.Close()
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if err := json.NewEncoder(w).Encode(reply.value); err != nil {
				t.Error("write fake private claim response:", err)
			}
		}),
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Error("serve fake private claim TLS:", err)
		}
	}()
	t.Cleanup(func() {
		_ = server.Close()
		<-done
	})
	return f
}

func (s *executorClaimTestServer) claim() func(context.Context, voicewire.CallbackStationClaimV2Request) (voicewire.CallbackStationClaimV2Response, error) {
	s.t.Helper()
	client, err := voicewire.NewCallbackStationPrivateClient(s.leaf, s.root)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(client.CloseIdleConnections)
	return func(ctx context.Context, request voicewire.CallbackStationClaimV2Request) (voicewire.CallbackStationClaimV2Response, error) {
		return voicewire.ClaimCallbackStationV2(ctx, client, request)
	}
}

type executorNativeTestStep struct {
	command   string
	reply     string
	authBad   bool
	afterAuth func()
	after     func()
}

type executorNativeTest struct {
	t     *testing.T
	pass  string
	steps []executorNativeTestStep
	dials atomic.Int64
	wg    sync.WaitGroup
}

func newExecutorNativeTest(t *testing.T, password string, steps ...executorNativeTestStep) *executorNativeTest {
	f := &executorNativeTest{t: t, pass: password, steps: steps}
	t.Cleanup(f.wg.Wait)
	return f
}

func (f *executorNativeTest) dial(context.Context) (net.Conn, error) {
	index := int(f.dials.Add(1)) - 1
	if index >= len(f.steps) {
		f.t.Error("executor opened an unexpected ESL connection")
		return nil, errors.New("unexpected executor connection")
	}
	step := f.steps[index]
	client, peer := net.Pipe()
	f.wg.Go(func() {
		defer peer.Close()
		_ = peer.SetDeadline(time.Now().Add(3 * time.Second))
		reader := bufio.NewReader(peer)
		expect := func(command string) bool {
			line, lineErr := reader.ReadString('\n')
			blank, blankErr := reader.ReadString('\n')
			if lineErr != nil || blankErr != nil || line != command+"\n" || blank != "\n" {
				f.t.Errorf("executor ESL connection %d sent an unexpected command or command framing", index+1)
				return false
			}
			return true
		}
		if _, err := io.WriteString(peer, "Content-Type: auth/request\n\n"); err != nil || !expect("auth "+f.pass) {
			return
		}
		if step.authBad {
			_, _ = io.WriteString(peer, "Content-Type: command/reply\nReply-Text: +OK accepted extra\n\n")
			return
		}
		if step.afterAuth != nil {
			step.afterAuth()
		}
		if _, err := io.WriteString(peer, testAuthOK); err != nil {
			return
		}
		if step.command == "" {
			if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
				f.t.Errorf("executor wrote an API command after its in-flight auth window expired: %v", err)
			}
			return
		}
		if !expect(step.command) {
			return
		}
		if step.after != nil {
			step.after()
		}
		if step.reply == "" {
			return
		}
		if _, err := io.WriteString(peer, testFrame("api/response", step.reply+"\n")); err != nil {
			f.t.Error("write fake executor ESL reply:", err)
			return
		}
		if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
			f.t.Errorf("executor attempted another action or retained ESL connection %d: %v", index+1, err)
		}
	})
	return client, nil
}

func (in executorTestInputs) nativeSteps() []executorNativeTestStep {
	return in.nativeArmSteps("ready")
}

func (in executorTestInputs) nativeArmSteps(mode string) []executorNativeTestStep {
	fields := func(verb, attempt, digest, cutoff, mode string) string {
		s := in.scope
		payload := strings.Join([]string{verb, s.SwitchCore, s.Runtime, s.AdapterBoot, attempt, digest, cutoff, mode}, " ")
		sum := hmac.New(sha256.New, in.creds.SigningKey[:])
		_, _ = io.WriteString(sum, "station-v2 "+payload)
		return "api poutine_station_guard " + payload + " " + hex.EncodeToString(sum.Sum(nil))
	}
	return []executorNativeTestStep{
		{command: "api global_getvar core_uuid", reply: in.scope.SwitchCore},
		{command: fields("open", "-", "-", "0", "-"), reply: "+OK station-ok"},
		{command: fields("arm", in.scope.Attempt, in.scope.TokenDigest, strconv.FormatInt(in.scope.Deadline.UnixMicro(), 10), mode), reply: "+OK station-ok"},
	}
}

func TestStationExecutorSignsPhysicalRingingOnOriginalReadyWindow(t *testing.T) {
	in := newExecutorTestInputs()
	in.scope.BrowserLinked = true
	in.scope.WindowedRecipient = true
	in.scope.RecipientParkReceipt = true
	in.scope.PhysicalBridgeMode = "live"
	in.scope.ProvePhysicalNoAnswer = true
	readyUntil := in.now.Add(3 * time.Second)
	in.grant.BrowserReadyUntil = &readyUntil
	https := startExecutorClaimTestServer(t, in, executorClaimTestReply{value: in.grant})
	mode := "ready-windowed-receipt-park-bridge-ringing-" + strconv.FormatInt(readyUntil.UnixMicro(), 10)
	native := newExecutorNativeTest(t, in.creds.ESLPassword, in.nativeArmSteps(mode)...)
	ready := func(_ context.Context, grant voicewire.CallbackStationClaimV2Response) error {
		// Mutating the observer's copy must not affect the native signature.
		*grant.BrowserReadyUntil = grant.BrowserReadyUntil.Add(time.Minute)
		return nil
	}
	if err := execute(t.Context(), in.scope, in.creds, ready, https.claim(), native.dial,
		func() (time.Time, time.Duration) { return in.now, 0 }); err != nil {
		t.Fatal(err)
	}
	checkExecutorTestCounts(t, https, native, 1, 3)
	in.scope.PhysicalBridgeMode = "hold"
	if in.scope.valid() {
		t.Fatal("test-only bridge hold unexpectedly permits native physical ringing")
	}
}

func checkExecutorTestCounts(t *testing.T, https *executorClaimTestServer, native *executorNativeTest, posts, dials int64) {
	t.Helper()
	if got := https.called.Load(); got != posts {
		t.Errorf("executor sent %d private claims, want %d", got, posts)
	}
	if got := native.dials.Load(); got != dials {
		t.Errorf("executor opened %d native connections, want %d", got, dials)
	}
}

func TestStationExecutorProtocol(t *testing.T) {
	in := newExecutorTestInputs()
	https := startExecutorClaimTestServer(t, in, executorClaimTestReply{value: in.grant})
	native := newExecutorNativeTest(t, in.creds.ESLPassword, in.nativeSteps()...)
	readyCount := 0
	ready := func(_ context.Context, grant voicewire.CallbackStationClaimV2Response) error {
		readyCount++
		if native.dials.Load() != 1 {
			t.Fatal("executor did not check the actual native boot before readiness and wait before OPEN")
		}
		got, err := json.Marshal(grant)
		want, wantErr := json.Marshal(in.grant)
		if err != nil || wantErr != nil || !bytes.Equal(got, want) {
			t.Fatal("readiness did not receive exactly the verified public P5 authority")
		}
		for _, secret := range []string{in.creds.ESLPassword, in.creds.Capability, hex.EncodeToString(in.creds.SigningKey[:])} {
			if bytes.Contains(got, []byte(secret)) {
				t.Fatal("readiness exposed private executor material")
			}
		}
		// Altering callback-local public times must leave the signed original
		// cutoff in the subsequent native command.
		if grant.Deadline != nil && grant.IssuedAt != nil {
			*grant.Deadline = grant.Deadline.Add(time.Minute)
			*grant.IssuedAt = grant.IssuedAt.Add(-time.Minute)
		}
		return nil
	}
	if err := execute(t.Context(), in.scope, in.creds, ready, https.claim(), native.dial, func() (time.Time, time.Duration) {
		return in.now, 0
	}); err != nil {
		t.Fatal("exact first claim and native executor transcript failed:", err)
	}
	if readyCount != 1 {
		t.Fatalf("readiness was published %d times", readyCount)
	}
	checkExecutorTestCounts(t, https, native, 1, 3)
	t.Log("exact private TLS claim, stock ESL boot read and signed single-use OPEN and ARM matched")
}

func TestStationExecutorBrowserReadinessCutoff(t *testing.T) {
	for _, test := range []struct {
		name                  string
		linked, ready, expire bool
		dials                 int64
	}{
		{"linked requires ready authority", true, false, false, 0},
		{"standalone declines browser ready authority", false, true, false, 0},
		{"linked ARM retains original deadline", true, true, false, 3},
		{"linked readiness cannot outlive monotonic cutoff", true, true, true, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			in := newExecutorTestInputs()
			in.scope.BrowserLinked = test.linked
			limit := in.now.Add(2 * time.Second)
			if test.ready {
				in.grant.BrowserReadyUntil = &limit
			}
			https := startExecutorClaimTestServer(t, in, executorClaimTestReply{value: in.grant})
			native := newExecutorNativeTest(t, in.creds.ESLPassword, in.nativeSteps()[:test.dials]...)
			elapsed := time.Duration(0)
			callback := func(ctx context.Context, grant voicewire.CallbackStationClaimV2Response) error {
				deadline, ok := ctx.Deadline()
				if test.dials == 0 || !ok || !deadline.Equal(limit) || grant.BrowserReadyUntil == nil || !grant.BrowserReadyUntil.Equal(limit) {
					t.Fatal("callback did not receive its bounded browser readiness context")
				}
				*grant.BrowserReadyUntil = grant.BrowserReadyUntil.Add(time.Minute)
				if test.expire {
					elapsed = 2 * time.Second
				}
				return nil
			}
			err := execute(t.Context(), in.scope, in.creds, callback, https.claim(), native.dial,
				func() (time.Time, time.Duration) { return in.now, elapsed })
			if (err == nil) != (test.dials == 3) || (test.expire && err.Error() != "station executor readiness was not qualified before native setup") {
				t.Fatalf("unexpected browser-linked execution outcome: %v", err)
			}
			checkExecutorTestCounts(t, https, native, 1, test.dials)
		})
	}
}

func TestStationExecutorRejectsInvalidAuthority(t *testing.T) {
	cases := []struct {
		name   string
		change func(*executorTestInputs)
		posts  int64
	}{
		{"invalid request identifier", func(f *executorTestInputs) { f.scope.Request = "not-a-uuid" }, 0},
		{"raw capability hash mismatch", func(f *executorTestInputs) { f.creds.Capability = strings.Repeat("bd", sha256.Size) }, 0},
		{"multiline ESL credential", func(f *executorTestInputs) { f.creds.ESLPassword += "\nauth invalid" }, 0},
		{"unusable signer key", func(f *executorTestInputs) { f.creds.SigningKey = [32]byte{} }, 0},
		{"wrong tenant", func(f *executorTestInputs) { f.grant.Tenant = otherExecutorUUID }, 1},
		{"wrong attempt", func(f *executorTestInputs) { f.grant.Attempt = otherExecutorUUID }, 1},
		{"wrong runtime", func(f *executorTestInputs) { f.grant.Runtime = otherExecutorUUID }, 1},
		{"wrong request", func(f *executorTestInputs) { f.grant.Request = otherExecutorUUID }, 1},
		{"wrong binding", func(f *executorTestInputs) { f.grant.Binding = otherExecutorUUID }, 1},
		{"wrong queue", func(f *executorTestInputs) { f.grant.Queue = otherExecutorUUID }, 1},
		{"wrong switch core", func(f *executorTestInputs) { f.grant.SwitchCore = otherExecutorUUID }, 1},
		{"wrong adapter boot", func(f *executorTestInputs) { f.grant.AdapterBoot = otherExecutorUUID }, 1},
		{"wrong observation", func(f *executorTestInputs) { f.grant.ObservationID = otherExecutorUUID }, 1},
		{"wrong capability digest", func(f *executorTestInputs) { f.grant.TokenDigest = strings.Repeat("ed", sha256.Size) }, 1},
		{"changed cutoff", func(f *executorTestInputs) {
			changed := f.scope.Deadline.Add(time.Microsecond)
			f.grant.Deadline = &changed
		}, 1},
		{"future issue", func(f *executorTestInputs) {
			future := f.now.Add(10 * time.Second)
			f.grant.IssuedAt = &future
		}, 1},
		{"original cutoff already elapsed", func(f *executorTestInputs) { f.now = f.scope.Deadline }, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := newExecutorTestInputs()
			tc.change(&in)
			https := startExecutorClaimTestServer(t, in, executorClaimTestReply{value: in.grant})
			native := newExecutorNativeTest(t, in.creds.ESLPassword)
			ready := func(context.Context, voicewire.CallbackStationClaimV2Response) error {
				t.Error("invalid claim inputs reached readiness")
				return nil
			}
			if err := execute(t.Context(), in.scope, in.creds, ready, https.claim(), native.dial, func() (time.Time, time.Duration) {
				return in.now, 0
			}); err == nil {
				t.Fatal("invalid claim inputs succeeded")
			}
			checkExecutorTestCounts(t, https, native, tc.posts, 0)
		})
	}
	t.Run("untrusted TLS root", func(t *testing.T) {
		in := newExecutorTestInputs()
		https := startExecutorClaimTestServer(t, in, executorClaimTestReply{value: in.grant})
		https.root = x509.NewCertPool()
		native := newExecutorNativeTest(t, in.creds.ESLPassword)
		ready := func(context.Context, voicewire.CallbackStationClaimV2Response) error {
			t.Error("untrusted TLS reached readiness")
			return nil
		}
		if err := execute(t.Context(), in.scope, in.creds, ready, https.claim(), native.dial, func() (time.Time, time.Duration) {
			return in.now, 0
		}); err == nil {
			t.Fatal("executor accepted the untrusted private server")
		}
		checkExecutorTestCounts(t, https, native, 0, 0)
	})
}

func TestStationExecutorStopsBeforeFurtherMutation(t *testing.T) {
	cases := []struct {
		name  string
		dials int64
		ready int
		alter func([]executorNativeTestStep, *atomic.Int64, *atomic.Int64)
		check func(*atomic.Int64, *atomic.Int64) error
	}{
		{"invalid ESL auth acknowledgement", 1, 0, func(steps []executorNativeTestStep, _, _ *atomic.Int64) {
			steps[0].authBad = true
		}, nil},
		{"different measured switch boot", 1, 0, func(steps []executorNativeTestStep, _, _ *atomic.Int64) {
			steps[0].reply = otherExecutorUUID
		}, nil},
		{"readiness error", 1, 1, nil, func(_, _ *atomic.Int64) error { return errors.New("fixture readiness refused") }},
		{"readiness crossed wall cutoff", 1, 1, nil, func(wall, _ *atomic.Int64) error {
			wall.Store(int64(25 * time.Second))
			return nil
		}},
		{"readiness crossed elapsed cutoff", 1, 1, nil, func(_, mono *atomic.Int64) error {
			mono.Store(int64(25 * time.Second))
			return nil
		}},
		{"OPEN auth crossed original cutoff before API write", 2, 1, func(steps []executorNativeTestStep, _, mono *atomic.Int64) {
			steps[1].command = ""
			steps[1].afterAuth = func() { mono.Store(int64(25 * time.Second)) }
		}, nil},
		{"OPEN reply lost", 2, 1, func(steps []executorNativeTestStep, _, _ *atomic.Int64) {
			steps[1].reply = ""
		}, nil},
		{"OPEN reply was only similar", 2, 1, func(steps []executorNativeTestStep, _, _ *atomic.Int64) {
			steps[1].reply = "+OK station-ok unexpected"
		}, nil},
		{"OPEN consumed remaining cutoff", 2, 1, func(steps []executorNativeTestStep, wall, mono *atomic.Int64) {
			steps[1].after = func() {
				wall.Store(int64(25 * time.Second))
				mono.Store(int64(25 * time.Second))
			}
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := newExecutorTestInputs()
			var wall, mono atomic.Int64
			steps := in.nativeSteps()
			if tc.alter != nil {
				tc.alter(steps, &wall, &mono)
			}
			https := startExecutorClaimTestServer(t, in, executorClaimTestReply{value: in.grant})
			native := newExecutorNativeTest(t, in.creds.ESLPassword, steps[:tc.dials]...)
			checked := 0
			ready := func(context.Context, voicewire.CallbackStationClaimV2Response) error {
				checked++
				if tc.check != nil {
					return tc.check(&wall, &mono)
				}
				return nil
			}
			if err := execute(t.Context(), in.scope, in.creds, ready, https.claim(), native.dial, func() (time.Time, time.Duration) {
				return in.now.Add(time.Duration(wall.Load())), time.Duration(mono.Load())
			}); err == nil {
				t.Fatal("ambiguous or elapsed native control reported success")
			}
			if checked != tc.ready {
				t.Fatalf("readiness happened %d times, want %d", checked, tc.ready)
			}
			checkExecutorTestCounts(t, https, native, 1, tc.dials)
		})
	}
}

func TestStationExecutorAmbiguousAttemptsCannotRepeat(t *testing.T) {
	for _, lostAt := range []string{"private claim", "ARM"} {
		t.Run(lostAt, func(t *testing.T) {
			in := newExecutorTestInputs()
			steps := in.nativeSteps()
			want, wantReady := int64(3), 1
			first := executorClaimTestReply{value: in.grant}
			if lostAt == "private claim" {
				first.drop, want, wantReady = true, 0, 0
			} else {
				steps[2].reply = ""
			}
			https := startExecutorClaimTestServer(t, in, first,
				executorClaimTestReply{value: voicewire.CallbackStationClaimV2Response{Outcome: "replayed"}})
			native := newExecutorNativeTest(t, in.creds.ESLPassword, steps[:want]...)
			readyCount := 0
			ready := func(context.Context, voicewire.CallbackStationClaimV2Response) error {
				readyCount++
				return nil
			}
			now := func() (time.Time, time.Duration) { return in.now, 0 }
			if err := execute(t.Context(), in.scope, in.creds, ready, https.claim(), native.dial, now); err == nil {
				t.Fatal("executor accepted a lost first response")
			}
			checkExecutorTestCounts(t, https, native, 1, want)
			// Build a fresh private client for the same request and let the
			// fake durable server replay only the historical outcome.
			if err := execute(t.Context(), in.scope, in.creds, ready, https.claim(), native.dial, now); err == nil {
				t.Fatal("replacement executor acquired reusable authority from outcome-only replay")
			}
			checkExecutorTestCounts(t, https, native, 2, want)
			if readyCount != wantReady {
				t.Fatalf("ambiguous attempt published readiness %d times, want %d", readyCount, wantReady)
			}
		})
	}
}
