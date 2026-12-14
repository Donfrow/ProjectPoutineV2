//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalBrowserReserve    = "/api/agent/voice/callback/reserve"
	physicalBrowserAdapterTLS = "/station-browser-adapter-tls"
	physicalBrowserPlan       = "/station-sip-plan"
)

type physicalBrowserHTTP struct {
	request, response []byte
	session           [32]byte
	ready             chan struct{}
}

type physicalBrowserAdapterConfig struct {
	Nonce          string    `json:"nonce"`
	Tenant         string    `json:"tenant"`
	Attempt        string    `json:"attempt"`
	Runtime        string    `json:"runtime"`
	Request        string    `json:"request"`
	Grant          string    `json:"grant"`
	AdapterBoot    string    `json:"adapterBoot"`
	Revision       int64     `json:"revision"`
	TokenDigest    string    `json:"tokenDigest"`
	Deadline       time.Time `json:"deadline"`
	ConnectedLease bool      `json:"connectedLease,omitempty"`
}

func startPhysicalBrowserOwner(t *testing.T, app *application, cert tls.Certificate, end *physicalEndFixture,
	completion *physicalCompletionFixture) (<-chan physicalBrowserHTTP, <-chan physicalBrowserHTTP) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:29343")
	if err != nil {
		t.Fatal("listen on isolated signed-in physical callback HTTPS:", err)
	}
	observedReserve, observedStart := make(chan physicalBrowserHTTP), make(chan physicalBrowserHTTP)
	base := completion.traceOwner(t, end.traceOwner(t, app.routes()))
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var target chan physicalBrowserHTTP
		switch r.URL.Path {
		case physicalBrowserReserve:
			target = observedReserve
		case browserIntentStartPath:
			target = observedStart
		}
		if r.Method != http.MethodPost || target == nil {
			base.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
		if err != nil {
			w.WriteHeader(http.StatusRequestEntityTooLarge)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		reply := httptest.NewRecorder()
		base.ServeHTTP(reply, r)
		if reply.Code == http.StatusOK {
			result := physicalBrowserHTTP{request: body, response: bytes.Clone(reply.Body.Bytes()),
				session: sha256.Sum256([]byte(tokenFrom(r))), ready: make(chan struct{})}
			select {
			case target <- result:
			case <-r.Context().Done():
				return
			}
			select {
			case <-result.ready:
			case <-r.Context().Done():
				return
			}
		}
		_ = relayStationPairResponse(w, reply)
	})
	server := &httptest.Server{Listener: listener, Config: &http.Server{Handler: handler,
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second},
		TLS: &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{cert}}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return observedReserve, observedStart
}

func awaitPhysicalBrowserHTTP(t *testing.T, ctx context.Context, source <-chan physicalBrowserHTTP, stage string) physicalBrowserHTTP {
	t.Helper()
	select {
	case reply := <-source:
		return reply
	case <-ctx.Done():
		t.Fatalf("did not observe exact signed-in physical browser %s", stage)
		return physicalBrowserHTTP{}
	}
}

func assertPhysicalWrapHeld(t *testing.T, ctx context.Context, db *sql.DB, fixture stationServiceAttemptFixture, nonce string) {
	t.Helper()
	var receipts, sequences, wraps int
	err := db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_receipts WHERE (tenant_id,attempt_id)=($1,$2)),
		(SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_sequences WHERE (tenant_id,attempt_id)=($1,$2)),
		(SELECT count(*) FROM v2_voice.callback_physical_terminal_pilot_wraps WHERE (tenant_id,attempt_id)=($1,$2))`,
		fixture.tenant, fixture.attempt).Scan(&receipts, &sequences, &wraps)
	if err != nil || receipts != 0 || sequences != 0 || wraps != 0 {
		t.Fatal("physical Wrap changed after the unacknowledged original writer was killed:", err)
	}
	fmt.Printf("STATION_BROWSER_PHYSICAL_WRAP_HELD %s %s\n", nonce, fixture.attempt)
}

func physicalBrowserReservation(t *testing.T, ctx context.Context, db *sql.DB, state browserIntentFixtureState,
	event physicalBrowserHTTP) (browserIntentFixturePending, string) {
	t.Helper()
	var input struct {
		InteractionID string `json:"interactionId"`
		Revision      int64  `json:"revision"`
		RequestID     string `json:"requestId"`
	}
	var reservation routing.CallbackReservation
	if !wirejson.Decode(event.request, &input) || !wirejson.Decode(event.response, &reservation) ||
		reservation.State != "reserved" || !voicewire.IsUUID(reservation.AttemptID) || reservation.InteractionID != input.InteractionID ||
		!reservation.Deadline.After(time.Now()) || !voicewire.IsUUID(input.RequestID) {
		t.Fatal("physical browser did not reserve an exact original owner attempt")
	}
	var exact bool
	var queue string
	err := db.QueryRowContext(ctx, `SELECT r.queue_id,r.session_hash=$4 AND r.interaction_id=$5
		AND r.offer_revision=$6 AND r.request_id=$7 AND r.state='reserved' AND r.deadline=$8
		AND i.state='callback_reserved' AND i.assigned_agent_id=r.agent_id AND i.revision=r.offer_revision+1
		FROM v2_voice.callback_reservations r JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id
		WHERE r.tenant_id=$1 AND r.attempt_id=$2 AND r.binding=$3`, state.Tenant, reservation.AttemptID, state.Binding,
		event.session[:], reservation.InteractionID, input.Revision, input.RequestID, reservation.Deadline).Scan(&queue, &exact)
	if err != nil || !exact || !voicewire.IsUUID(queue) {
		t.Fatal("normal browser Reserve did not preserve the exact durable owner, queue and cutoff:", err)
	}
	return browserIntentFixturePending{AttemptID: reservation.AttemptID, InteractionID: reservation.InteractionID,
		Revision: input.Revision + 1, Deadline: reservation.Deadline.UTC()}, queue
}

func physicalBrowserStart(t *testing.T, ctx context.Context, db *sql.DB, reservation browserIntentFixturePending,
	reserve, start physicalBrowserHTTP, scope voicewire.CallbackBrowserLinkScope, epoch int64) string {
	t.Helper()
	var input browserIntentFixtureStart
	var pending browserIntentFixturePending
	if reserve.session != start.session || !wirejson.Decode(start.request, &input) || !wirejson.Decode(start.response, &pending) ||
		input.AttemptID != reservation.AttemptID || input.InteractionID != reservation.InteractionID ||
		input.Revision != reservation.Revision || !voicewire.IsUUID(input.RequestID) || !voicewire.BrowserSDP(input.SDP, false) ||
		pending.AttemptID != input.AttemptID || pending.InteractionID != input.InteractionID || pending.Revision != input.Revision ||
		pending.RequestID != input.RequestID || !pending.Deadline.Equal(reservation.Deadline) || pending.State != "pending" {
		t.Fatal("normal browser Start did not preserve the exact signed-in reservation and pending receipt")
	}
	digest := sha256.Sum256([]byte(input.SDP))
	var exact bool
	err := db.QueryRowContext(ctx, `SELECT i.request_id=$3 AND i.offer_digest=$4 AND i.session_hash=$5 AND i.revision=$6 AND i.deadline=$7
		AND l.browser_request_id=i.request_id AND l.browser_revision=i.revision AND l.offer_digest=i.offer_digest
		AND l.runtime_id=$8 AND l.adapter_grant_id=$9 AND l.adapter_boot=$10 AND l.bound_epoch=$11
		AND l.checkout_at IS NULL AND l.answer_at IS NULL AND l.ready_at IS NULL
		AND NOT EXISTS(SELECT FROM v2_voice.callback_station_claims c WHERE c.tenant_id=i.tenant_id AND c.attempt_id=i.attempt_id)
		FROM v2_voice.callback_browser_intents i JOIN v2_voice.callback_browser_station_links l USING (tenant_id,attempt_id)
		WHERE i.tenant_id=$1 AND i.attempt_id=$2`, scope.Tenant, scope.Attempt, input.RequestID, digest[:], start.session[:],
		input.Revision, reservation.Deadline, scope.Runtime, scope.Grant, scope.AdapterBoot, epoch).Scan(&exact)
	if err != nil || !exact {
		t.Fatal("normal browser Start did not commit the exact offer hash and scoped unclaimed adapter link:", err)
	}
	return input.RequestID
}

func TestCallbackBrowserLinkChromePhysicalPostgres(t *testing.T) {
	if os.Getenv("V2_CALLBACK_BROWSER_LINK_PHYSICAL_TEST") != "1" {
		t.Skip("requires the isolated signed-in physical callback browser backend")
	}
	mode, stopFile := os.Getenv("V2_CALLBACK_BROWSER_LINK_PHYSICAL_MODE"), os.Getenv("V2_CALLBACK_BROWSER_STOP_FILE")
	recipientMode := os.Getenv("V2_CALLBACK_RECIPIENT_ELIGIBILITY_PHYSICAL")
	custodyMode := os.Getenv("V2_CALLBACK_PHYSICAL_CUSTODY_QA")
	admissionMode := os.Getenv("V2_CALLBACK_PHYSICAL_CUSTODY_TRANSFER_QA")
	physicalRecipientMode := os.Getenv("V2_CALLBACK_PHYSICAL_RECIPIENT_QA")
	physicalParkProofMode := os.Getenv(physicalParkProofFixtureMode)
	physicalBridgeMode := os.Getenv(physicalBridgeGrantFixtureMode)
	physicalPickupMode := os.Getenv(physicalPickupFixtureMode)
	physicalEndMode := os.Getenv(physicalEndFixtureMode)
	physicalWrapMode := os.Getenv("V2_CALLBACK_PHYSICAL_WRAP_QA")
	physicalCompletionMode := os.Getenv("V2_CALLBACK_PHYSICAL_COMPLETE_QA")
	connectedBrokerMode := os.Getenv(physicalConnectedBrokerFixtureMode)
	connectedEndSQL := os.Getenv(connectedEndAuthorityMode) == "1"
	joinedEndMode := os.Getenv(connectedAgentEndFixtureMode)
	endDispatch := os.Getenv(physicalEndDispatchFixtureMode) == "1"
	if (mode != "browser-delivery" && mode != "browser-stale-ready") || !filepath.IsAbs(stopFile) ||
		os.Geteuid() != stationPairActor || os.Getegid() != stationPairActor {
		t.Fatal("physical callback browser backend requires an isolated actor, explicit mode and absolute stop marker")
	}
	if recipientMode != "" && (mode != "browser-delivery" || (recipientMode != "live" && recipientMode != "stale")) {
		t.Fatal("physical recipient qualification requires browser delivery and explicit live or stale mode")
	}
	if custodyMode != "" && (recipientMode != "live" || (custodyMode != "live" && custodyMode != "kill")) {
		t.Fatal("physical custody qualification requires actual P8 eligibility and explicit live or kill mode")
	}
	if admissionMode != "" && (custodyMode != "live" || (admissionMode != "live" && admissionMode != "loss")) {
		t.Fatal("physical transfer qualification requires live physical custody and explicit live or loss mode")
	}
	if physicalRecipientMode != "" && physicalRecipientMode != admissionMode {
		t.Fatal("native recipient qualification requires the same live or lost physical transfer mode")
	}
	if physicalParkProofMode != "" && (physicalRecipientMode != "live" ||
		(physicalParkProofMode != "live" && physicalParkProofMode != "loss" && physicalParkProofMode != "preack")) {
		t.Fatal("physical Park proof intake requires live protected recipient custody and explicit proof mode")
	}
	if physicalBridgeMode != "" && (physicalParkProofMode != "live" ||
		(physicalBridgeMode != "live" && physicalBridgeMode != "grant-loss" && physicalBridgeMode != "expiry" && physicalBridgeMode != "revoke")) {
		t.Fatal("physical bridge authority requires live physical Park proof intake and an exact bridge mode")
	}
	if physicalPickupMode != "" && (physicalBridgeMode != "live" ||
		(physicalPickupMode != "live" && physicalPickupMode != "loss" && physicalPickupMode != "one-way")) {
		t.Fatal("physical pickup requires the live physical bridge and an exact pickup case")
	}
	if physicalEndMode != "" && (physicalPickupMode != "live" || (physicalEndMode != "live" && physicalEndMode != "loss")) {
		t.Fatal("physical End requires live physical pickup and an exact End case")
	}
	failedWrap := physicalWrapMode == "partial" || physicalWrapMode == "preack"
	recipientByeFault := os.Getenv("V2_CALLBACK_PHYSICAL_WRAP_RECIPIENT_BYE_QA") == "1"
	if recipientByeFault && !failedWrap && physicalWrapMode != "loss" {
		t.Fatal("recipient BYE fault requires an exact physical terminal fault case")
	}
	naturalWrap := physicalWrapMode == "natural" || recipientByeFault
	if physicalWrapMode != "" && !naturalWrap && ((physicalEndMode != "live" && joinedEndMode != "live") || (!failedWrap && physicalWrapMode != "live" && physicalWrapMode != "loss")) {
		t.Fatal("physical Wrap requires a live original End case")
	}
	if naturalWrap && (physicalEndMode != "" || physicalPickupMode != "live") {
		t.Fatal("natural physical Wrap requires live pickup and an original peer BYE")
	}
	if physicalCompletionMode != "" && (physicalWrapMode != "live" || (physicalCompletionMode != "live" && physicalCompletionMode != "loss")) {
		t.Fatal("physical completion requires the live original Wrap case")
	}
	if connectedBrokerMode != "" && ((connectedBrokerMode != "live" && connectedBrokerMode != "claim-loss" && connectedBrokerMode != "native-ack-loss") ||
		physicalPickupMode != "live" || os.Getenv(physicalConnectedLeaseFixtureMode) != "live" || physicalEndMode != "" || (physicalWrapMode != "" && joinedEndMode != "live")) {
		t.Fatal("connected media requires exact live pickup and mint, with an isolated broker case")
	}
	if connectedEndSQL && (connectedBrokerMode != "live" || mode != "browser-delivery" ||
		os.Getenv("V2_CALLBACK_PHYSICAL_GENERATION_RETIRE_QA") != "1" || os.Getenv(physicalConnectedEndFixtureMode) == "1") {
		t.Fatal("connected End SQL qualification requires ordinary connected pickup and passive generation retirement")
	}
	if joinedEndMode != "" && (connectedEndSQL || connectedBrokerMode != "live" || physicalEndMode != "" ||
		(joinedEndMode != "live" && joinedEndMode != "loss") ||
		(joinedEndMode == "live" && (physicalWrapMode != "live" || physicalCompletionMode != "live" || os.Getenv(physicalConnectedEndFixtureMode) != "1")) ||
		(joinedEndMode == "loss" && (physicalWrapMode != "" || physicalCompletionMode != "" || os.Getenv("V2_CALLBACK_PHYSICAL_GENERATION_RETIRE_QA") != "1"))) {
		t.Fatal("joined connected End requires the original live pickup and exact success or claim loss mode")
	}
	if endDispatch && joinedEndMode == "" {
		t.Fatal("physical End dispatch qualification requires the joined connected End case")
	}
	parkTransportMode := os.Getenv(physicalParkTransportFixture)
	if parkTransportMode != "" && (parkTransportMode != "1" || !deliveryProjectionFixtureRequested() ||
		mode != "browser-delivery" || physicalParkProofMode != "loss" || physicalBridgeMode != "" || physicalPickupMode != "" ||
		connectedBrokerMode != "" || joinedEndMode != "" || endDispatch || physicalEndMode != "" ||
		physicalWrapMode != "" || physicalCompletionMode != "" || connectedEndSQL) {
		t.Fatal("dedicated Park transport requires only the exact installed-shaped Park loss fixture")
	}
	if deliveryProjectionFixtureRequested() && parkTransportMode == "" &&
		(mode != "browser-delivery" || joinedEndMode != "live" || !endDispatch ||
			physicalWrapMode != "live" || physicalCompletionMode != "live" || connectedEndSQL) {
		t.Fatal("installed-shaped delivery requires the exact joined success fixture")
	}
	if _, err := os.Lstat(stopFile); !os.IsNotExist(err) {
		t.Fatal("physical callback browser stop marker must be initially absent")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 95*time.Second)
	defer cancel()
	owner, config := deliveryProjectionFixtureDB(t, ctx)
	state := seedBrowserIntentDatabase(t, ctx, owner)
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if _, err := owner.ExecContext(cleanup, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
			WHERE tenant_id=$1 AND generation=$2 AND enabled`, state.Tenant, state.Binding); err != nil {
			t.Error("disable physical callback browser fixture binding:", err)
		}
	})
	control := deliveryProjectionFixtureLogin(t, ctx, owner, config, callbackBrowserLinkControlRole)
	runtime := deliveryProjectionFixtureLogin(t, ctx, owner, config, callbackBrowserLinkRuntimeRole)
	claimsDB := deliveryProjectionFixtureLogin(t, ctx, owner, config, callbackStationServiceExecutor)
	evidenceDB := deliveryProjectionFixtureLogin(t, ctx, owner, config, callbackStationServiceWitness)
	for _, db := range []*sql.DB{owner, control, runtime, claimsDB, evidenceDB} {
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)
	}
	stationServiceFixtureExec(t, ctx, owner, `INSERT INTO v2_voice.callback_browser_link_epochs (tenant_id,epoch,control_role_oid)
		SELECT $1,0,oid FROM pg_catalog.pg_roles WHERE rolname='v2_callback_browser_link_control'`, state.Tenant)
	app, _ := browserLinkFixtureApplication(t, config)
	app.host = "localhost:29343"
	app.origin = "https://" + app.host
	var err error
	app.callbackBrowserLink, err = newCallbackBrowserLinkService(ctx, control, runtime, state.Tenant)
	if err != nil {
		t.Fatal("initialize physical browser adapter link:", err)
	}
	app.callbackBrowserLink.active = true
	app.callbackBrowserLink.physicalPickup = physicalPickupMode != ""
	app.callbackBrowserLink.connectedMedia = connectedBrokerMode != ""
	app.callbackPhysicalEndEnabled = physicalEndMode != ""
	app.callbackPhysicalConnectedEndEnabled = joinedEndMode != ""
	app.callbackPhysicalCompletionEnabled = physicalCompletionMode != ""
	if app.callbackPhysicalEndEnabled || app.callbackPhysicalConnectedEndEnabled {
		if !deliveryProjectionFixtureRequested() {
			stationServiceFixtureExec(t, ctx, owner, `ALTER ROLE v2_routing LOGIN`)
		}
		app.routingDB = deliveryProjectionFixtureLogin(t, ctx, owner, config, "v2_routing")
		app.routingDB.SetMaxOpenConns(1)
	}
	t.Cleanup(func() { _ = app.callbackBrowserLink.Close() })
	app.callbackStation, err = newCallbackStationService(ctx, claimsDB, evidenceDB)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.callbackStation.attachCallbackBrowserLink(ctx, app.callbackBrowserLink); err != nil {
		t.Fatal(err)
	}

	var native stationPairNative
	for {
		native, err = readStationPairNative(filepath.Join(stationPairControl, "native.json"))
		if err == nil {
			break
		}
		if !os.IsNotExist(err) {
			t.Fatal("read physical browser native boot candidate:", err)
		}
		waitStationPairTick(t, ctx, "the native switch boot candidate")
	}
	var digest [32]byte
	token, err := hex.DecodeString(native.TokenDigest)
	if err != nil || len(token) != len(digest) || hex.EncodeToString(token) != native.TokenDigest || bytes.Equal(token, digest[:]) {
		t.Fatal("native boot candidate lacked its exact nonzero station token digest")
	}
	copy(digest[:], token)
	var observation string
	if err := owner.QueryRowContext(ctx, `INSERT INTO v2_voice.callback_station_runtimes
		(tenant_id,runtime_id,binding,queue_id,adapter_boot,switch_core,observation_id)
		SELECT tenant_id,$3,binding,queue_id,$4,$5,id FROM v2_voice.observations
		WHERE tenant_id=$1 AND binding=$2 AND retired_at IS NULL RETURNING observation_id`,
		state.Tenant, state.Binding, native.Runtime, native.AdapterBoot, native.SwitchCore).Scan(&observation); err != nil {
		t.Fatal("prepare exact live switch runtime for ordinary browser reservation:", err)
	}

	trust := newBrowserLinkFixturePKI(t)
	pki := stationServiceFixtureTLS{root: trust.ca, ca: trust.issuer,
		server:   trust.issue(voicewire.ServerName, x509.ExtKeyUsageServerAuth),
		executor: trust.issue(callbackStationServiceExecutorName, x509.ExtKeyUsageClientAuth),
		witness:  trust.issue(callbackStationServiceWitnessName, x509.ExtKeyUsageClientAuth)}
	adapter := trust.issue(voicewire.CallbackBrowserLinkAdapterName, x509.ExtKeyUsageClientAuth)
	recipient := newPhysicalRecipientFixture(t, ctx, owner, config, app, trust, recipientMode)
	custody := newPhysicalCustodyFixture(t, ctx, owner, config, app, trust, custodyMode)
	admission := newPhysicalAdmissionFixture(t, ctx, owner, config, app, trust, admissionMode, native.Nonce, physicalRecipientMode != "")
	parkProof := newPhysicalParkProofFixture(t, ctx, owner, config, trust, physicalParkProofMode, native.Nonce)
	bridgeGrant := newPhysicalBridgeGrantFixture(t, ctx, owner, config, trust, physicalBridgeMode, native.Nonce)
	pickup := newPhysicalPickupFixture(t, ctx, owner, config, trust, physicalPickupMode, native.Nonce)
	configurePhysicalDeliveryFixture(t, ctx, trust, bridgeGrant, pickup, state.Tenant, native.Runtime)
	connectedBroker := newPhysicalConnectedBrokerFixture(t, ctx, owner, config, trust, pki, pickup, app.callbackBrowserLink,
		connectedBrokerMode, native.Nonce)
	var endAuthority *connectedEndSQLFixture
	if connectedEndSQL {
		endAuthority = newConnectedEndSQLFixture(t, ctx, owner, config, trust)
	}
	endMode := physicalEndMode
	if joinedEndMode != "" {
		endMode = joinedEndMode
	}
	end := newPhysicalEndFixture(t, ctx, owner, config, trust, pki, endMode, native.Nonce, joinedEndMode != "", endDispatch)
	terminalMode := physicalWrapMode
	if physicalWrapMode == "natural" || failedWrap {
		terminalMode = "live"
	}
	terminal := newPhysicalTerminalFixture(t, ctx, owner, config, trust, pki, terminalMode, native.Nonce)
	completion := newPhysicalCompletionFixture(t, ctx, config, physicalCompletionMode, native.Nonce)
	if terminal != nil {
		for _, dir := range []string{"/station-physical-terminal-pair-audit/input", "/station-physical-terminal-pair-plan/input"} {
			requireStationPairDir(t, dir, os.ModeSetgid|0o750)
		}
		pickup.afterCommit = func(ctx context.Context) error { return pickup.publishTerminalAudit(t, ctx, naturalWrap) }
	}
	if parkProof != nil {
		parkProof.bridge = bridgeGrant
	}
	if bridgeGrant != nil {
		bridgeGrant.pickup = pickup
	}
	private := admission.trace(t, ctx, owner, custody.trace(t, recipient.trace(t, app.privateVoiceHandler(http.NotFoundHandler()), custody)))
	private = pickup.trace(t, ctx, bridgeGrant.trace(t, ctx, parkProof.trace(t, ctx, owner, private)))
	private = end.tracePrivate(t, ctx, private)
	private = terminal.tracePrivate(t, ctx, private)
	private = connectedBroker.trace(t, ctx, private)
	responses, claims := startStationPairFixtureTLS(t, pki, true, private, func(state tls.ConnectionState) error {
		return connectedBroker.verifyTLS(state, func(state tls.ConnectionState) error {
			return terminal.verifyTLS(state, func(state tls.ConnectionState) error {
				return end.verifyTLS(state, func(state tls.ConnectionState) error {
					return pickup.verifyTLS(state, func(state tls.ConnectionState) error {
						return bridgeGrant.verifyTLS(state, func(state tls.ConnectionState) error {
							return parkProof.verifyTLS(state, app.verifyPrivateVoiceTLS)
						})
					})
				})
			})
		})
	})
	writeStationPairPKI(t, stationPairExecutor, pki, pki.executor)
	writeStationPairPKI(t, stationPairWitness, pki, pki.witness)
	writeStationPairPKI(t, physicalBrowserAdapterTLS, pki, adapter)
	requireStationPairDir(t, physicalBrowserPlan, os.ModeSetgid|0o750)
	reserves, starts := startPhysicalBrowserOwner(t, app, callbackBrowserLocalhostCertificate(t), end, completion)
	fmt.Printf("CALLBACK_BROWSER_READY url=%s tenant=hqa-%s email=agent@example.invalid\n", app.origin, state.Tenant)

	ordinaryReserve := awaitPhysicalBrowserHTTP(t, ctx, reserves, "Reserve")
	reservation, queue := physicalBrowserReservation(t, ctx, owner, state, ordinaryReserve)
	scope, fixture := seedBrowserLinkFixtureAttempt(t, ctx, owner, state,
		browserLinkFixtureRuntime{native.Runtime, native.AdapterBoot, native.SwitchCore}, reservation, pki.executor, adapter, digest)
	end.bind(t, ctx, owner, scope, fixture.deadline)
	if endAuthority != nil {
		endAuthority.bind(t, ctx, fixture, ordinaryReserve.session)
	}
	terminal.bind(t, ctx, owner, scope, fixture.deadline)
	completion.bind(t, ctx, owner, app.router, fixture, queue, ordinaryReserve.session)
	grantStationServiceFixture(t, ctx, owner, fixture, callbackStationServiceWitness, "witness", pki.witness)
	witnessScope := stationPairWitnessScope{Tenant: state.Tenant, Attempt: fixture.attempt, Runtime: fixture.runtime,
		SwitchCore: native.SwitchCore, AdapterBoot: native.AdapterBoot, ObservationID: observation}
	setup := stationPairSetup{Nonce: native.Nonce, stationPairWitnessScope: witnessScope, TokenDigest: native.TokenDigest, Request: fixture.request}
	writeStationPairJSON(t, stationPairWitness, "scope.json", witnessScope, 0o440)
	writeStationPairJSON(t, stationPairControl, "setup.json", stationPairExecutorSetup{
		stationPairSetup: setup, Binding: state.Binding, Queue: queue, Deadline: fixture.deadline.UTC(),
	}, 0o640)
	fmt.Printf("STATION_PAIR_BACKEND_READY %s\n", native.Nonce)
	close(ordinaryReserve.ready)

	ordinaryStart := awaitPhysicalBrowserHTTP(t, ctx, starts, "Start")
	request := physicalBrowserStart(t, ctx, owner, reservation, ordinaryReserve, ordinaryStart, scope, app.callbackBrowserLink.epoch)
	if pickup != nil {
		pickup.connected = newPhysicalConnectedLeaseFixture(t, pickup, scope, fixture, ordinaryStart, adapter, observation,
			native.SwitchCore, app.callbackBrowserLink.epoch)
		if pickup.connected != nil {
			pickup.connected.broker = connectedBroker
		}
	}
	recipient.prepare(t, ctx, owner, pki, witnessScope, request, scope.Revision, app.callbackBrowserLink.epoch)
	custody.prepare(t, ctx, owner, pki, recipient, fixture.deadline, admission)
	parkProof.prepare(t, pki, admission, native, app.callbackBrowserLink.epoch, connectedBroker != nil)
	writeStationPairJSON(t, physicalBrowserPlan, "browser.json", physicalBrowserAdapterConfig{Nonce: native.Nonce, Tenant: scope.Tenant,
		Attempt: scope.Attempt, Runtime: scope.Runtime, Request: request, Grant: scope.Grant, AdapterBoot: scope.AdapterBoot,
		Revision: scope.Revision, TokenDigest: native.TokenDigest, Deadline: fixture.deadline.UTC(), ConnectedLease: connectedBroker != nil}, 0o440)
	fmt.Printf("STATION_BROWSER_BACKEND_PREPARED %s %s\n", native.Nonce, fixture.attempt)
	close(ordinaryStart.ready)

	firstClaim := awaitStationPairExecutorClaim(t, ctx, claims, "browser-linked initial")
	assertStationPairExecutorRequest(t, fixture, firstClaim)
	committed := readStationPairClaim(t, ctx, owner, fixture, setup, digest)
	var usedReady bool
	var readyUntil time.Time
	err = owner.QueryRowContext(ctx, `SELECT ready_until,ready_at<=$3 AND $3<ready_until AND bound_epoch=$4 AND browser_request_id=$5
		FROM v2_voice.callback_browser_station_links WHERE tenant_id=$1 AND attempt_id=$2`, state.Tenant, fixture.attempt,
		committed.IssuedAt, app.callbackBrowserLink.epoch, request).Scan(&readyUntil, &usedReady)
	if err != nil || !usedReady {
		t.Fatal("the first native claim did not use live readiness scoped to the exact browser request:", err)
	}
	exactBrowserLinkedStationClaimFixture(t, ctx, owner, fixture, firstClaim.response, readyUntil)
	if connectedBroker != nil {
		ready := readyUntil.UTC()
		pickup.connected.setupUntil = ready
		parkProof.publishConnectedScope(t, ready)
	}
	assertStationServiceFixtureCapacity(t, ctx, owner, fixture, true)
	fmt.Printf("STATION_PAIR_DB_CLAIM_COMMITTED %s %d\n", native.Nonce, committed.Deadline.UnixMicro())
	fmt.Printf("STATION_BROWSER_DB_READY %s %s %d\n", native.Nonce, fixture.attempt, readyUntil.UnixMicro())

	if mode == "browser-stale-ready" {
		awaitStationPairNoDispatch(t, ctx, native.Nonce)
		var elapsed bool
		err := owner.QueryRowContext(ctx, `SELECT ready_until<=clock_timestamp() AND clock_timestamp()<$3
			FROM v2_voice.callback_browser_station_links WHERE tenant_id=$1 AND attempt_id=$2`,
			state.Tenant, fixture.attempt, committed.Deadline).Scan(&elapsed)
		if err != nil || !elapsed {
			t.Fatal("stale-ready proof lacked elapsed readiness inside the original reservation:", err)
		}
		select {
		case <-responses:
			t.Fatal("stale readiness produced station evidence")
		default:
		}
		requireStationServicePairCount(t, ctx, owner, fixture, 0)
		assertStationServiceFixtureCapacity(t, ctx, owner, fixture, true)
		assertStationPairNoJoin(t, ctx, owner, fixture)
		fmt.Printf("STATION_PAIR_EXECUTOR_HELD %s\n", native.Nonce)
	} else if admission != nil {
		var beforeTerminal func()
		if endAuthority != nil || joinedEndMode != "" {
			beforeTerminal = func() {
				connectedBroker.await(t, ctx)
				if endAuthority != nil {
					endAuthority.run(t, ctx, connectedBroker)
				}
			}
		}
		pair := admission.awaitCase(t, ctx, owner, pki, committed, beforeTerminal)
		recipient.confirm(t, ctx, owner, pair, readyUntil, committed.Deadline)
		custody.confirm(t, ctx, owner, pair)
		if !pickup.projects() {
			admission.assertFinal(t, ctx, owner, fixture)
		}
		parkProof.await(t, ctx)
		bridgeGrant.await(t, ctx)
		pickup.await(t, ctx)
		if connectedBrokerMode != "native-ack-loss" && beforeTerminal == nil {
			connectedBroker.await(t, ctx)
		}
		end.await(t, ctx)
		fmt.Printf("STATION_BROWSER_RECIPIENT_VERIFIED %s %s %s\n", native.Nonce, fixture.attempt, recipientMode)
		fmt.Printf("STATION_BROWSER_CUSTODY_VERIFIED %s %s %s\n", native.Nonce, fixture.attempt, custodyMode)
		fmt.Printf("STATION_BROWSER_CUSTODY_TRANSFER_VERIFIED %s %s %s\n", native.Nonce, fixture.attempt, admissionMode)
	} else {
		observeReplay := func(record stationPairClaimHTTPResult) {
			assertStationPairExecutorRequest(t, fixture, record)
			requireStationClaimV2Replay(t, http.StatusOK, record.response, nil)
			fmt.Printf("STATION_PAIR_EXECUTOR_REPLAY %s\n", native.Nonce)
		}
		first := awaitStationPairHTTP(t, ctx, responses, "stored", claims, observeReplay)
		assertPhysicalStationPair(t, ctx, owner, fixture, committed, first)
		recipient.confirm(t, ctx, owner, first.pair, readyUntil, committed.Deadline)
		if recipient != nil {
			fmt.Printf("STATION_BROWSER_RECIPIENT_VERIFIED %s %s %s\n", native.Nonce, fixture.attempt, recipientMode)
		}
		custody.confirm(t, ctx, owner, first.pair)
		if custody != nil {
			fmt.Printf("STATION_BROWSER_CUSTODY_VERIFIED %s %s %s\n", native.Nonce, fixture.attempt, custodyMode)
		}
		releaseStationPairHTTP(t, ctx, first, true)
		fmt.Printf("STATION_PAIR_TLS_ACK_DROPPED %s %s\n", native.Nonce, first.ack.Digest)
		pair := first.pair
		fmt.Printf("STATION_PAIR_DB_RAW %s %s %s %d %d %d %d %d %s\n", native.Nonce, pair.SwitchCore, pair.Leg,
			pair.Park.Sequence, pair.Park.RawAt.UnixMicro(), pair.CommitAt.UnixMicro(), pair.Terminal.Sequence, pair.Terminal.RawAt.UnixMicro(), first.ack.Digest)
		replay := awaitStationPairHTTP(t, ctx, responses, "replayed", claims, observeReplay)
		if !bytes.Equal(replay.body, first.body) || replay.ack.Digest != first.ack.Digest || !replay.ack.RecordedAt.Equal(*first.ack.RecordedAt) {
			t.Fatal("fresh physical witness did not recover the exact committed browser station evidence")
		}
		assertPhysicalStationPair(t, ctx, owner, fixture, committed, replay)
		releaseStationPairHTTP(t, ctx, replay, false)
		fmt.Printf("STATION_PAIR_TLS_REPLAY_VERIFIED %s %s\n", native.Nonce, replay.ack.Digest)
	}
	fmt.Printf("STATION_BROWSER_BACKEND_VERIFIED %s %s\n", native.Nonce, fixture.attempt)
	for {
		if _, err := os.Lstat(stopFile); err == nil {
			evidenceRows := 2
			if mode == "browser-stale-ready" || admission != nil {
				evidenceRows = 0
			}
			requireStationServicePairCount(t, ctx, owner, fixture, evidenceRows)
			if !pickup.projects() {
				assertStationServiceFixtureCapacity(t, ctx, owner, fixture, true)
			}
			if admission == nil {
				assertStationPairNoJoin(t, ctx, owner, fixture)
			} else if !pickup.projects() {
				admission.assertFinal(t, ctx, owner, fixture)
			}
			recipient.assertFinalCounts(t, ctx, owner)
			custody.assertFinal(t, ctx, owner)
			parkProof.assertFinal(t, ctx, fixture)
			bridgeGrant.assertFinal(t, ctx, fixture)
			pickup.assertFinal(t, ctx, owner, fixture)
			if os.Getenv("V2_CALLBACK_PHYSICAL_ADAPTER_LOSS_QA") == "1" {
				connectedBroker.verifyFinalAuthority(t, ctx, "STATION_BROWSER_PHYSICAL_ADAPTER_LOSS_AUTHORITY")
			}
			if os.Getenv("V2_CALLBACK_PHYSICAL_GENERATION_RETIRE_QA") == "1" {
				connectedBroker.verifyFinalAuthority(t, ctx, "STATION_BROWSER_PHYSICAL_GENERATION_RETIRE_AUTHORITY")
			}
			if os.Getenv(physicalConnectedEndFixtureMode) == "1" {
				connectedBroker.verifyFinalAuthority(t, ctx, "STATION_BROWSER_PHYSICAL_CONNECTED_END_AUTHORITY")
			}
			if connectedBrokerMode == "native-ack-loss" {
				connectedBroker.verifyNativeAckLoss(t, ctx, pickup)
			}
			qualifyPhysicalPickupHistory(t, ctx, owner, config, app, pickup, fixture, ordinaryReserve.session)
			if failedWrap {
				assertPhysicalWrapHeld(t, ctx, owner, fixture, native.Nonce)
			} else {
				terminal.await(t, ctx)
			}
			completion.await(t, ctx)
			if deliveryProjectionFixtureRequested() {
				fmt.Println("Installed-shaped local projector actors verified")
			}
			return
		} else if !os.IsNotExist(err) {
			t.Fatal("read physical callback browser backend stop marker:", err)
		}
		waitStationPairTick(t, ctx, "the physical browser backend stop marker")
	}
}
