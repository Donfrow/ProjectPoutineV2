package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	stationPairControl  = "/station-pair-control"
	stationPairExecutor = "/station-pair-executor"
	stationPairWitness  = "/station-pair-witness"
	stationPairActor    = 65532
)

type stationPairNative struct {
	Nonce       string `json:"nonce"`
	Attempt     string `json:"attempt"`
	Runtime     string `json:"runtime"`
	SwitchCore  string `json:"switchCore"`
	AdapterBoot string `json:"adapterBoot"`
	TokenDigest string `json:"tokenDigest"`
}

type stationPairWitnessScope struct {
	Tenant        string `json:"tenant"`
	Attempt       string `json:"attempt"`
	Runtime       string `json:"runtime"`
	SwitchCore    string `json:"switchCore"`
	AdapterBoot   string `json:"adapterBoot"`
	ObservationID string `json:"observationId"`
}

type stationPairSetup struct {
	Nonce string `json:"nonce"`
	stationPairWitnessScope
	TokenDigest string `json:"tokenDigest"`
	Request     string `json:"request"`
}

type stationPairCommitted struct {
	stationPairSetup
	IssuedAt time.Time `json:"issuedAt"`
	Deadline time.Time `json:"deadline"`
}

type stationPairExecutorSetup struct {
	stationPairSetup
	Binding  string    `json:"binding"`
	Queue    string    `json:"queue"`
	Deadline time.Time `json:"deadline"`
}

func requireStationPairDir(t *testing.T, path string, permission os.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal("station pair mount unavailable:", err)
	}
	stat := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky|os.ModePerm) != permission ||
		stat.Uid != stationPairActor || stat.Gid != stationPairActor {
		t.Fatalf("station pair mount has unexpected owner or mode %s", path)
	}
}

func readStationPairNative(path string) (stationPairNative, error) {
	var native stationPairNative
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return native, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return native, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if info.Mode() != 0o640 || stat.Uid != stationPairActor || stat.Gid != stationPairActor || stat.Nlink != 1 ||
		info.Size() < 1 || info.Size() > 1024 {
		return native, errors.New("native station pair handoff has unexpected ownership, length or mode")
	}
	body, err := io.ReadAll(io.LimitReader(file, 1025))
	if err != nil || !wirejson.Decode(body, &native) {
		return native, errors.New("invalid native station pair handoff")
	}
	for _, id := range []string{native.Nonce, native.Attempt, native.Runtime, native.SwitchCore, native.AdapterBoot} {
		if !voicewire.IsUUID(id) {
			return native, errors.New("invalid native station pair scope")
		}
	}
	return native, nil
}

func writeStationPairFile(t *testing.T, directory, name string, body []byte, mode os.FileMode) {
	t.Helper()
	staged, err := os.CreateTemp(directory, ".pair-stage-")
	if err != nil {
		t.Fatal("stage station pair file:", err)
	}
	defer os.Remove(staged.Name())
	defer staged.Close()
	if _, err := staged.Write(body); err != nil {
		t.Fatal("write station pair file:", err)
	}
	if err := staged.Chmod(mode); err != nil {
		t.Fatal("set station pair file permissions:", err)
	}
	if err := staged.Close(); err != nil {
		t.Fatal("seal station pair file:", err)
	}
	if err := unix.Renameat2(unix.AT_FDCWD, staged.Name(), unix.AT_FDCWD, filepath.Join(directory, name), unix.RENAME_NOREPLACE); err != nil {
		t.Fatal("publish station pair file once:", err)
	}
}

func writeStationPairJSON(t *testing.T, directory, name string, value any, mode os.FileMode) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal("encode station pair handoff:", err)
	}
	writeStationPairFile(t, directory, name, body, mode)
}

func writeStationPairPKI(t *testing.T, directory string, pki stationServiceFixtureTLS, cert tls.Certificate) {
	t.Helper()
	requireStationPairDir(t, directory, os.ModeSetgid|0o750)
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal("encode station pair client credential")
	}
	for _, file := range []struct {
		name, kind string
		data       []byte
	}{
		{"ca.crt", "CERTIFICATE", pki.ca.Raw},
		{"tls.crt", "CERTIFICATE", cert.Certificate[0]},
		{"tls.key", "PRIVATE KEY", key},
	} {
		writeStationPairFile(t, directory, file.name, pem.EncodeToMemory(&pem.Block{Type: file.kind, Bytes: file.data}), 0o440)
	}
}

func waitStationPairTick(t *testing.T, ctx context.Context, stage string) {
	t.Helper()
	select {
	case <-ctx.Done():
		t.Fatalf("station pair timed out waiting for %s", stage)
	case <-time.After(25 * time.Millisecond):
	}
}

func readStationPairClaim(t *testing.T, ctx context.Context, owner *sql.DB, fixture stationServiceAttemptFixture,
	setup stationPairSetup, digest [32]byte) stationPairCommitted {
	t.Helper()
	for {
		var exact bool
		var issued, deadline time.Time
		err := owner.QueryRowContext(ctx, `SELECT c.issued_at,c.deadline,
			c.switch_core=$4 AND c.adapter_boot=$5 AND c.observation_id=$6 AND c.token_digest=$7
			AND c.issued_at=i.claimed_at AND c.token_digest=i.token_digest AND c.settled_at IS NULL AND c.stop_reason IS NULL
			AND i.evidence_version=2 AND i.enabled AND i.request_id=$8
			FROM v2_voice.callback_station_claims c
			JOIN v2_voice.callback_station_service_intents i USING (tenant_id,attempt_id,runtime_id)
			WHERE c.tenant_id=$1 AND c.attempt_id=$2 AND c.runtime_id=$3`,
			setup.Tenant, setup.Attempt, setup.Runtime, setup.SwitchCore, setup.AdapterBoot, setup.ObservationID, digest[:], setup.Request).
			Scan(&issued, &deadline, &exact)
		if err == nil {
			if !exact || !deadline.Equal(fixture.deadline) || !issued.Before(deadline) || !time.Now().Before(deadline) {
				t.Fatal("native executor did not commit the exact live original callback claim")
			}
			return stationPairCommitted{stationPairSetup: setup, IssuedAt: issued.UTC(), Deadline: deadline.UTC()}
		}
		if !errors.Is(err, sql.ErrNoRows) {
			t.Fatal("inspect original signed station pair claim:", err)
		}
		waitStationPairTick(t, ctx, "the coordinator's authenticated database claim")
	}
}

type stationPairHTTPResult struct {
	pair callbackStationServicePair
	body []byte
	ack  stationServiceFixtureReply
	drop chan bool
	done chan error
}

type stationPairClaimHTTPResult struct {
	request  []byte
	response []byte
	observed time.Time
}

func relayStationPairResponse(w http.ResponseWriter, response *httptest.ResponseRecorder) error {
	for name, values := range response.Header() {
		for _, value := range values {
			w.Header().Add(name, value)
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(response.Body.Len()))
	w.WriteHeader(response.Code)
	_, err := w.Write(response.Body.Bytes())
	return err
}

func startPhysicalStationPairListener(t *testing.T, service *callbackStationService, pki stationServiceFixtureTLS, executor bool) (<-chan stationPairHTTPResult, <-chan stationPairClaimHTTPResult) {
	t.Helper()
	return startStationPairFixtureTLS(t, pki, executor, service.privateHandler(voiceRoleHandler(http.NotFoundHandler())),
		func(state tls.ConnectionState) error { return voiceTLSVerify(state, true) })
}

func startStationPairFixtureTLS(t *testing.T, pki stationServiceFixtureTLS, executor bool, private http.Handler,
	verify func(tls.ConnectionState) error) (<-chan stationPairHTTPResult, <-chan stationPairClaimHTTPResult) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:9443")
	if err != nil {
		t.Fatal("bind exact private station pair listener:", err)
	}
	responses := make(chan stationPairHTTPResult)
	var claims chan stationPairClaimHTTPResult
	if executor {
		claims = make(chan stationPairClaimHTTPResult, 2)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		observeClaim := executor && r.URL.Path == callbackStationServiceClaimV2Path
		if r.URL.Path != callbackStationServicePairPath && !observeClaim {
			private.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2048))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		response := httptest.NewRecorder()
		private.ServeHTTP(response, r)
		if observeClaim {
			if err := relayStationPairResponse(w, response); err != nil || response.Code != http.StatusOK {
				return
			}
			if err := http.NewResponseController(w).Flush(); err != nil {
				return
			}
			record := stationPairClaimHTTPResult{request: body, response: response.Body.Bytes(), observed: time.Now().UTC()}
			select {
			case claims <- record:
			default:
				t.Error("unexpected additional station executor claim")
			}
			return
		}
		if response.Code != http.StatusOK {
			_ = relayStationPairResponse(w, response)
			return
		}
		record := stationPairHTTPResult{body: body, drop: make(chan bool), done: make(chan error, 1)}
		if !wirejson.Decode(body, &record.pair) || !wirejson.Decode(response.Body.Bytes(), &record.ack) {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		select {
		case responses <- record:
		case <-r.Context().Done():
			return
		}
		select {
		case drop := <-record.drop:
			controller := http.NewResponseController(w)
			if drop {
				connection, _, err := controller.Hijack()
				if err == nil {
					err = connection.Close()
				}
				record.done <- err
			} else {
				err := relayStationPairResponse(w, response)
				if err == nil {
					err = controller.Flush()
				}
				record.done <- err
			}
		case <-r.Context().Done():
			record.done <- r.Context().Err()
		}
	})
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 8 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 4 << 10, Protocols: protocols,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pki.server}, ClientAuth: tls.RequireAndVerifyClientCert,
			ClientCAs: pki.root, VerifyConnection: verify,
		},
	}
	t.Cleanup(func() { _ = server.Close() })
	go func() {
		if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Error("serve exact private station pair listener:", err)
		}
	}()
	return responses, claims
}

func awaitStationPairHTTP(t *testing.T, ctx context.Context, responses <-chan stationPairHTTPResult, outcome string,
	claims <-chan stationPairClaimHTTPResult, observe func(stationPairClaimHTTPResult)) stationPairHTTPResult {
	t.Helper()
	for {
		select {
		case claim := <-claims:
			observe(claim)
		case response := <-responses:
			if response.ack.Outcome != outcome || response.ack.RecordedAt == nil {
				t.Fatalf("expected %s committed physical station pair acknowledgement", outcome)
			}
			return response
		case <-ctx.Done():
			t.Fatalf("timed out waiting for %s physical station pair acknowledgement", outcome)
		}
	}
}

func awaitStationPairExecutorClaim(t *testing.T, ctx context.Context, claims <-chan stationPairClaimHTTPResult, expected string) stationPairClaimHTTPResult {
	t.Helper()
	select {
	case claim := <-claims:
		return claim
	case <-ctx.Done():
		t.Fatalf("timed out waiting for observed %s executor claim HTTP response", expected)
		return stationPairClaimHTTPResult{}
	}
}

func assertStationPairExecutorRequest(t *testing.T, fixture stationServiceAttemptFixture, record stationPairClaimHTTPResult) {
	t.Helper()
	body, err := json.Marshal(fixture.claim())
	if err != nil || !bytes.Equal(body, record.request) || !record.observed.Before(fixture.deadline) {
		t.Fatal("observed executor TLS request did not use the original scope and open cutoff")
	}
}

func awaitStationPairNoDispatch(t *testing.T, ctx context.Context, nonce string) {
	t.Helper()
	path := filepath.Join(stationPairControl, "no-dispatch")
	for {
		fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
		if err == nil {
			file := os.NewFile(uintptr(fd), path)
			defer file.Close()
			var stat unix.Stat_t
			if err := unix.Fstat(fd, &stat); err != nil || stat.Uid != stationPairActor || stat.Gid != stationPairActor ||
				stat.Nlink != 1 || stat.Mode&(unix.S_IFMT|0o7777) != unix.S_IFREG|0o640 || stat.Size != int64(len(nonce)+1) {
				t.Fatal("no-dispatch barrier has an unexpected identity or mode")
			}
			data, err := io.ReadAll(io.LimitReader(file, int64(len(nonce)+2)))
			if err != nil || string(data) != nonce+"\n" {
				t.Fatal("no-dispatch barrier did not bind the exact native run")
			}
			return
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("read no-dispatch barrier:", err)
		}
		waitStationPairTick(t, ctx, "the independent native no-dispatch proof")
	}
}

func releaseStationPairHTTP(t *testing.T, ctx context.Context, record stationPairHTTPResult, drop bool) {
	t.Helper()
	select {
	case record.drop <- drop:
	case <-ctx.Done():
		t.Fatal("physical station pair response lost before the intended transport decision")
	}
	select {
	case err := <-record.done:
		if err != nil {
			t.Fatal("could not apply exact physical station pair transport result:", err)
		}
	case <-ctx.Done():
		t.Fatal("physical station pair transport did not finish")
	}
}

func assertPhysicalStationPair(t *testing.T, ctx context.Context, owner *sql.DB, fixture stationServiceAttemptFixture,
	committed stationPairCommitted, event stationPairHTTPResult) {
	t.Helper()
	pair := event.pair
	if pair.Tenant != committed.Tenant || pair.Attempt != committed.Attempt || pair.Runtime != committed.Runtime ||
		pair.SwitchCore != committed.SwitchCore || pair.AdapterBoot != committed.AdapterBoot || pair.ObservationID != committed.ObservationID ||
		!voicewire.IsUUID(pair.Leg) || pair.Leg == committed.Attempt || pair.Park.Sequence <= 0 || pair.Terminal.Sequence <= pair.Park.Sequence ||
		pair.CommitAt.Before(committed.IssuedAt) || !pair.CommitAt.Before(committed.Deadline) ||
		pair.Park.RawAt.Before(committed.IssuedAt) || !pair.Park.RawAt.Before(committed.Deadline) || pair.Terminal.RawAt.Before(committed.IssuedAt) ||
		event.ack.RecordedAt.Before(pair.CommitAt) || event.ack.RecordedAt.Before(pair.Park.RawAt) || event.ack.RecordedAt.Before(pair.Terminal.RawAt) {
		t.Fatal("physical station pair did not preserve the exact native scope, deadline, sequence and raw clocks")
	}
	assertStationServicePairRows(t, ctx, owner, pair, event.ack)
	assertStationServiceFixtureCapacity(t, ctx, owner, fixture, true)
	assertStationPairNoJoin(t, ctx, owner, fixture)
}

func assertStationPairNoJoin(t *testing.T, ctx context.Context, owner *sql.DB, fixture stationServiceAttemptFixture) {
	t.Helper()
	var joined bool
	if err := owner.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.callback_joined_attempts
		WHERE tenant_id=$1 AND attempt_id=$2)`, fixture.tenant, fixture.attempt).Scan(&joined); err != nil || joined {
		t.Fatal("physical station pair crossed into recipient join authority")
	}
}

func TestCallbackStationPhysicalPairPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_STATION_PHYSICAL_PAIR_TEST") != "1" {
		t.Skip("requires the disposable physical station pair pod")
	}
	if os.Geteuid() != stationPairActor || os.Getegid() != stationPairActor {
		t.Fatal("physical station pair backend requires the isolated fixture UID and GID")
	}
	mode := os.Getenv("V2_CALLBACK_STATION_PHYSICAL_PAIR_MODE")
	if mode == "" {
		mode = "pair-delivery"
	}
	executor := mode == "executor-delivery" || mode == "executor-stale-ready"
	if !executor && mode != "pair-delivery" {
		t.Fatal("unexpected physical station pair fixture mode")
	}
	ctx, stop := context.WithTimeout(context.Background(), 90*time.Second)
	defer stop()
	owner, config := stationServiceFixtureDB(t, ctx)
	executorDB := stationServiceFixtureLogin(t, ctx, owner, config, callbackStationServiceExecutor)
	witnessDB := stationServiceFixtureLogin(t, ctx, owner, config, callbackStationServiceWitness)
	service, err := newCallbackStationService(ctx, executorDB, witnessDB)
	if err != nil {
		t.Fatal(err)
	}
	var native stationPairNative
	for {
		native, err = readStationPairNative(filepath.Join(stationPairControl, "native.json"))
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatal("read exact physical native handoff:", err)
		}
		waitStationPairTick(t, ctx, "native.json")
	}
	seed := stationServiceNativeSeed{attempt: native.Attempt, runtime: native.Runtime, core: native.SwitchCore, boot: native.AdapterBoot, ttl: 26 * time.Second}
	token, err := hex.DecodeString(native.TokenDigest)
	if err != nil || len(token) != len(seed.tokenDigest) || hex.EncodeToString(token) != native.TokenDigest || bytes.Equal(token, seed.tokenDigest[:]) {
		t.Fatal("native handoff did not carry the exact nonzero lowercase token digest")
	}
	copy(seed.tokenDigest[:], token)
	pki := newStationServiceFixtureTLS(t)
	responses, claims := startPhysicalStationPairListener(t, service, pki, executor)
	writeStationPairPKI(t, stationPairExecutor, pki, pki.executor)
	writeStationPairPKI(t, stationPairWitness, pki, pki.witness)
	fixture, _, _, observation := seedStationServiceFixtures(t, ctx, owner, 2, 0, &seed)
	grantStationServiceFixture(t, ctx, owner, fixture, callbackStationServiceExecutor, "claim", pki.executor)
	grantStationServiceFixture(t, ctx, owner, fixture, callbackStationServiceWitness, "witness", pki.witness)
	scope := stationPairWitnessScope{Tenant: fixture.tenant, Attempt: fixture.attempt, Runtime: fixture.runtime,
		SwitchCore: native.SwitchCore, AdapterBoot: native.AdapterBoot, ObservationID: observation}
	setup := stationPairSetup{Nonce: native.Nonce, stationPairWitnessScope: scope, TokenDigest: native.TokenDigest, Request: fixture.request}
	writeStationPairJSON(t, stationPairWitness, "scope.json", scope, 0o440)
	if executor {
		provision := stationPairExecutorSetup{stationPairSetup: setup, Deadline: fixture.deadline.UTC()}
		err := owner.QueryRowContext(ctx, `SELECT binding,queue_id FROM v2_voice.callback_reservations
			WHERE tenant_id=$1 AND attempt_id=$2 AND deadline=$3 AND state='reserved'`,
			fixture.tenant, fixture.attempt, fixture.deadline).Scan(&provision.Binding, &provision.Queue)
		if err != nil || !voicewire.IsUUID(provision.Binding) || !voicewire.IsUUID(provision.Queue) {
			t.Fatal("provision exact primary executor reservation scope:", err)
		}
		writeStationPairJSON(t, stationPairControl, "setup.json", provision, 0o640)
	} else {
		writeStationPairJSON(t, stationPairControl, "setup.json", setup, 0o640)
	}
	fmt.Printf("STATION_PAIR_BACKEND_READY %s\n", native.Nonce)
	if executor {
		firstClaim := awaitStationPairExecutorClaim(t, ctx, claims, "initial")
		assertStationPairExecutorRequest(t, fixture, firstClaim)
		exactStationClaimV2Fixture(t, ctx, owner, fixture, firstClaim.response)
	}
	committed := readStationPairClaim(t, ctx, owner, fixture, setup, seed.tokenDigest)
	assertStationServiceFixtureCapacity(t, ctx, owner, fixture, true)
	if !executor {
		writeStationPairJSON(t, stationPairControl, "committed.json", committed, 0o640)
	}
	fmt.Printf("STATION_PAIR_DB_CLAIM_COMMITTED %s %d\n", native.Nonce, committed.Deadline.UnixMicro())
	if mode == "executor-stale-ready" {
		awaitStationPairNoDispatch(t, ctx, native.Nonce)
		if !stationServiceFixtureClock(t, ctx, owner).Before(committed.Deadline) {
			t.Fatal("native no-dispatch check did not conclude inside the original cutoff")
		}
		select {
		case <-claims:
			t.Fatal("stale readiness caused another executor claim")
		case <-responses:
			t.Fatal("stale readiness produced physical station evidence")
		default:
		}
		requireStationServicePairCount(t, ctx, owner, fixture, 0)
		assertStationServiceFixtureCapacity(t, ctx, owner, fixture, true)
		assertStationPairNoJoin(t, ctx, owner, fixture)
		fmt.Printf("STATION_PAIR_EXECUTOR_HELD %s\n", native.Nonce)
		return
	}

	var observedExecutorReplay bool
	observeExecutorReplay := func(record stationPairClaimHTTPResult) {
		if observedExecutorReplay {
			t.Fatal("observed more than one replacement executor claim")
		}
		assertStationPairExecutorRequest(t, fixture, record)
		requireStationClaimV2Replay(t, http.StatusOK, record.response, nil)
		assertStationServiceFixtureCapacity(t, ctx, owner, fixture, true)
		observedExecutorReplay = true
		fmt.Printf("STATION_PAIR_EXECUTOR_REPLAY %s\n", native.Nonce)
	}

	first := awaitStationPairHTTP(t, ctx, responses, "stored", claims, observeExecutorReplay)
	assertPhysicalStationPair(t, ctx, owner, fixture, committed, first)
	releaseStationPairHTTP(t, ctx, first, true)
	fmt.Printf("STATION_PAIR_TLS_ACK_DROPPED %s %s\n", native.Nonce, first.ack.Digest)
	pair := first.pair
	fmt.Printf("STATION_PAIR_DB_RAW %s %s %s %d %d %d %d %d %s\n", native.Nonce, pair.SwitchCore, pair.Leg,
		pair.Park.Sequence, pair.Park.RawAt.UnixMicro(), pair.CommitAt.UnixMicro(), pair.Terminal.Sequence, pair.Terminal.RawAt.UnixMicro(), first.ack.Digest)

	replay := awaitStationPairHTTP(t, ctx, responses, "replayed", claims, observeExecutorReplay)
	if !bytes.Equal(replay.body, first.body) || replay.ack.Digest != first.ack.Digest || !replay.ack.RecordedAt.Equal(*first.ack.RecordedAt) {
		t.Fatal("fresh physical station witness did not replay the original canonical pair and committed receipt")
	}
	assertPhysicalStationPair(t, ctx, owner, fixture, committed, replay)
	releaseStationPairHTTP(t, ctx, replay, false)
	fmt.Printf("STATION_PAIR_TLS_REPLAY_VERIFIED %s %s\n", native.Nonce, replay.ack.Digest)
	if executor && !observedExecutorReplay {
		observeExecutorReplay(awaitStationPairExecutorClaim(t, ctx, claims, "replacement"))
	}
}
