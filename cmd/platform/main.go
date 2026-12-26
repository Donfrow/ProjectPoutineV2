package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/chat"
	"projectpoutinev2/internal/directory"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/interactiontools"
	"projectpoutinev2/internal/mailbox"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/quality"
	"projectpoutinev2/internal/redismatch"
	"projectpoutinev2/internal/reportwire"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/servicehealth"
	"projectpoutinev2/internal/sms"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/wirejson"
	"projectpoutinev2/internal/workflowauthor"
)

//go:embed web
var web embed.FS

const sessionCookie = "__Host-poutinev2"

var (
	errInput    = errors.New("check the information and try again")
	errAccess   = errors.New("this workspace does not allow that action")
	errBusy     = errors.New("too many attempts. Try again shortly")
	uuidPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
)

type application struct {
	workflowResources bool
	operatorServices  bool
	updatesEnabled    bool
	streams           *workspaceStreams
	core              *coreGateway
	coreDB            *sql.DB
	systemAccounts    systemAccounts
	system            bool
	host              string
	origin            string
	token             string
	identity          *identity.Store
	manualPhone       manualStation
	lifecycleEnabled  bool
	directory         *directory.Store
	tools             *interactiontools.Owner
	toolPolicy        *localToolPolicy
	router            *routing.Store
	routingDB         *sql.DB
	workflows         *workflowauthor.Store
	runKey            []byte
	chats             *chat.Store
	operations        *operations.Store
	quality           *quality.Store
	sms               *sms.Store
	mailbox           *mailbox.Store
	connectors        []*connector
	stateLease        *os.File
	smsKey            []byte
	voice             *voice.Store
	callbackStation   *callbackStationService
	browser           browserRendezvous
	databases         []*sql.DB
	hashSlots         chan struct{}
	attempts          loginLimiter

	callbackBrowserPendingEnabled       bool
	callbackPhysicalEndEnabled          bool
	callbackPhysicalConnectedEndEnabled bool
	callbackPhysicalEndTransport        *callbackPhysicalEndTransport
	callbackPhysicalTerminalTransport   *callbackPhysicalTerminalTransport
	callbackNoAnswerReceipts            *callbackNoAnswerReceiptTransport
	callbackPhysicalParkTransport       *callbackPhysicalParkTransport
	callbackPhysicalDeliveryTransport   *callbackPhysicalDeliveryTransport
	callbackPhysicalConnectedTransport  *callbackPhysicalConnectedTransport
	callbackPhysicalOwner               *callbackPhysicalEndScope
	callbackStationEnrollment           *callbackStationEnrollmentTransport
	callbackPhysicalCompletionEnabled   bool
	callbackCallLaterEnabled            bool
	callbackLifecycleDB                 *sql.DB
	callbackLifecycleLocal              bool
	callbackBrowserLink                 *callbackBrowserLinkService
	callbackBrowserBinding              *callbackBrowserBinding
	callbackRecipientActivation         *callbackRecipientActivation
	callbackRecipientEligibility        *callbackRecipientEligibilityService
	callbackCustodyTransfer             *callbackCustodyTransferService
}

type loginLimiter struct {
	lock       sync.Mutex
	until      time.Time
	total      int
	perAccount map[string]int
}

func (limiter *loginLimiter) allow(account string) bool {
	limiter.lock.Lock()
	defer limiter.lock.Unlock()
	now := time.Now()
	if now.After(limiter.until) {
		limiter.until = now.Add(time.Minute)
		limiter.total = 0
		limiter.perAccount = make(map[string]int)
	}
	if limiter.total >= 60 || limiter.perAccount[account] >= 8 {
		return false
	}
	limiter.total++
	limiter.perAccount[account]++
	return true
}

func platformMain() {
	mode := os.Getenv("PLATFORM_MODE")
	if _, ok := coreRoles[mode]; ok {
		if err := runCoreService(mode); err != nil {
			log.Fatal(err)
		}
		return
	}
	if os.Getenv("CORE_DB") != "" || os.Getenv("CORE_SESSION_DB") != "" || os.Getenv("CORE_ADDR") != "" ||
		(mode != "tenant" && (os.Getenv("CORE_SERVICES") != "" || os.Getenv("CORE_TLS_DIR") != "" || os.Getenv("V2_WORKSPACE_SIGNING_KEY_FILE") != "")) {
		log.Fatal("core service configuration is invalid for this platform mode")
	}
	app := &application{hashSlots: make(chan struct{}, 4)}
	if value := os.Getenv("V2_OPERATOR_SERVICES"); value != "" && value != "false" {
		if mode != "system" || value != "true" {
			log.Fatal("operator services require the system platform")
		}
		app.operatorServices = true
	}
	switch mode {
	case "system":
		app.system = true
		app.host = "127.0.0.1:28444"
		app.token = os.Getenv("OPERATOR_TOKEN")
		if len(app.token) != 64 || os.Getenv("DIRECTORY_DB") != "" || os.Getenv("ROUTING_DB") != "" || os.Getenv("WORKFLOW_DB") != "" || os.Getenv("CHAT_DB") != "" ||
			os.Getenv("OPS_SCOPE_DB") != "" || os.Getenv("OPS_SUPERVISOR_DB") != "" || os.Getenv("OPS_REPORTING_DB") != "" ||
			os.Getenv("QUALITY_DB") != "" || os.Getenv("MATCH_REDIS_ADDR") != "" || os.Getenv("MATCH_REDIS_PASSWORD") != "" ||
			os.Getenv("WORKFLOW_RUN_KEY") != "" || os.Getenv("SMS_DB") != "" || os.Getenv("SMS_FIXTURE_KEY") != "" ||
			os.Getenv(callbackLifecycleEnv) != "" || os.Getenv("VOICE_INGRESS_ENABLED") != "" || callbackStationServiceConfigured() || os.Getenv(callbackBrowserPendingEnv) != "" ||
			os.Getenv(callbackBrowserLinkEnabledEnv) != "" || os.Getenv(callbackBrowserLinkControlDSNEnv) != "" ||
			os.Getenv(callbackBrowserLinkRuntimeDSNEnv) != "" || os.Getenv(callbackBrowserLinkTenantEnv) != "" ||
			os.Getenv(callbackBrowserActiveEnabledEnv) != "" || callbackRecipientEligibilityConfigured() || callbackCustodyTransferConfigured() ||
			callbackPhysicalCustodyWitnessConfigured() || callbackPhysicalCustodyTransferConfigured() ||
			callbackPhysicalEndTransportConfigured() || callbackPhysicalTerminalTransportConfigured() ||
			callbackStationEnrollmentConfigured() || callbackBrowserBindingConfigured() || callbackPhysicalParkTransportConfigured() ||
			callbackPhysicalDeliveryTransportConfigured() || callbackPhysicalConnectedTransportConfigured() || callbackPhysicalOwnerConfigured() ||
			os.Getenv(callbackCallLaterEnv) != "" || os.Getenv(callbackPlatformPreflightEnv) != "" || callbackNoAnswerReceiptConfigured() {
			log.Fatal("invalid system credentials or mode")
		}
	case "tenant":
		app.host = "localhost:28443"
		if os.Getenv("OPERATOR_TOKEN") != "" {
			log.Fatal("tenant process received system credentials")
		}
		gateway, err := newCoreGateway(os.Getenv("CORE_SERVICES"), os.Getenv("CORE_TLS_DIR"),
			os.Getenv("V2_CALLBACK_ALERTS") == "true", os.Getenv(callbackLifecycleEnv) != "")
		if err != nil {
			log.Fatal(err)
		}
		app.core = gateway
		if value := os.Getenv("V2_WORKFLOW_RESOURCES"); value != "" && value != "false" {
			if value != "true" || !app.core.uses("schedule") || !app.core.uses("media-library") {
				log.Fatal("workflow resources require Schedule and Media Library")
			}
			app.workflowResources = true
		}
		switch os.Getenv("V2_WORKSPACE_UPDATES") {
		case "true":
			app.updatesEnabled = true
		case "", "false":
		default:
			log.Fatal("invalid V2_WORKSPACE_UPDATES setting")
		}
		if key := os.Getenv("V2_WORKSPACE_SIGNING_KEY_FILE"); key != "" {
			if !app.updatesEnabled || key != "/workspace-keys/current" {
				log.Fatal("workspace streams require ticket updates and the dedicated signing key mount")
			}
			app.streams = newWorkspaceStreams(key)
			if _, err := app.streams.key(); err != nil {
				log.Fatal("workspace stream signing key unavailable")
			}
		}
		if gateway != nil {
			defer gateway.transport.CloseIdleConnections()
		}
	default:
		log.Fatal("invalid platform mode")
	}
	app.origin = "https://" + app.host
	if app.system && (os.Getenv("V2_CONNECTOR_CONFIG") != "" || os.Getenv("V2_CONNECTOR_STATE") != "") {
		log.Fatal("connector configuration belongs to tenant platform only")
	}
	auth := openDB("IDENTITY_DB")
	if app.system {
		app.systemAccounts.db = auth
	}
	app.identity = identity.New(auth)
	app.databases = append(app.databases, auth)
	switch os.Getenv("V2_LIFECYCLE_ENABLED") {
	case "true":
		// A new pod can start before cluster DNS and database egress are
		// available. Retry connectivity only, then check privileges once.
		waitForPlatformDB(auth)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		proc := "v2_identity.remove_workspace(uuid,bytea,uuid,text)"
		if app.system {
			proc = "v2_identity.lifecycle_step(uuid,bigint,text)"
		}
		err := auth.QueryRowContext(ctx, "SELECT has_function_privilege(current_user,$1::text,'EXECUTE')", proc).Scan(&app.lifecycleEnabled)
		cancel()
		if err != nil || !app.lifecycleEnabled {
			log.Fatal("lifecycle database access unavailable")
		}
	case "", "false":
	default:
		log.Fatal("invalid lifecycle configuration")
	}
	if !app.system {
		if os.Getenv("DIRECTORY_DB") != "" {
			if app.core.uses("directory") {
				log.Fatal("remove the embedded directory login before selecting the private directory")
			}
			db := openDB("DIRECTORY_DB")
			db.SetMaxOpenConns(3)
			db.SetMaxIdleConns(1)
			waitForPlatformDB(db)
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			var valid bool
			err := db.QueryRowContext(ctx, `SELECT current_user='v2_directory' AND current_user=session_user
				AND NOT (rolsuper OR rolbypassrls OR rolcreaterole OR rolcreatedb)
				AND NOT EXISTS (SELECT FROM pg_auth_members WHERE member=r.oid)
				AND (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid
				WHERE n.nspname='v2_directory' AND c.relname IN ('access','books','contacts','data_rows')
				AND c.relrowsecurity AND c.relforcerowsecurity AND has_table_privilege(current_user,c.oid,'SELECT'))=4
				FROM pg_roles r WHERE rolname=current_user`).Scan(&valid)
			cancel()
			if err != nil || !valid {
				log.Fatal("invalid directory database role or schema")
			}
			app.databases = append(app.databases, db)
			app.directory = directory.New(db)
		}
		work := openDB("ROUTING_DB")
		matchAddress, matchPassword := os.Getenv("MATCH_REDIS_ADDR"), os.Getenv("MATCH_REDIS_PASSWORD")
		if matchAddress == "" || len(matchPassword) != 64 {
			log.Fatal("missing V2 matching configuration")
		}
		matcher := redismatch.New(matchAddress, matchPassword)
		defer matcher.Close()
		app.router = routing.NewSessionRouter(work, matcher)
		app.routingDB = work
		if os.Getenv("VOICE_INGRESS_ENABLED") == "true" {
			app.voice = voice.New(work)
			if err := app.voice.ConfigurePrivateCallbacks(os.Getenv("V2_PRIVATE_CALLBACK_BINDING")); err != nil {
				log.Fatal(err)
			}
			if err := app.voice.ConfigureVoicemail(os.Getenv("VOICEMAIL_MEDIA_KEY")); err != nil {
				log.Fatal("invalid V2 voicemail configuration")
			}
		}
		pendingBrowser, err := configuredCallbackBrowserPending(os.Getenv(callbackBrowserPendingEnv), app.voice != nil)
		if err != nil {
			log.Fatal(err)
		}
		app.callbackBrowserPendingEnabled = pendingBrowser
		startup, cancelStartup := context.WithTimeout(context.Background(), 5*time.Second)
		endTransport, err := configuredCallbackPhysicalEndTransport(startup, app.voice != nil)
		if err != nil {
			cancelStartup()
			log.Fatal(err)
		}
		if endTransport != nil {
			app.callbackPhysicalEndTransport = endTransport
			app.databases = append(app.databases, endTransport.db)
		}
		terminalTransport, err := configuredCallbackPhysicalTerminalTransport(startup, app.voice != nil)
		if err != nil {
			cancelStartup()
			log.Fatal(err)
		}
		if terminalTransport != nil {
			app.callbackPhysicalTerminalTransport = terminalTransport
			app.databases = append(app.databases, terminalTransport.report, terminalTransport.wrap)
		}
		parkTransport, err := configuredCallbackPhysicalParkTransport(startup, app.voice != nil)
		if err != nil {
			cancelStartup()
			log.Fatal(err)
		}
		if parkTransport != nil {
			app.callbackPhysicalParkTransport = parkTransport
			app.databases = append(app.databases, parkTransport.db)
		}
		deliveryTransport, err := configuredCallbackPhysicalDeliveryTransport(startup, app.voice != nil)
		if err != nil {
			cancelStartup()
			log.Fatal(err)
		}
		if deliveryTransport != nil {
			app.callbackPhysicalDeliveryTransport = deliveryTransport
			app.databases = append(app.databases, deliveryTransport.dbs[:]...)
		}
		enrollment, err := configuredCallbackStationEnrollment(startup, app.voice != nil)
		if err != nil {
			cancelStartup()
			log.Fatal(err)
		}
		if enrollment != nil {
			app.callbackStationEnrollment = enrollment
			app.databases = append(app.databases, enrollment.db)
		}
		if callbackRecipientActivationConfigured() && legacyCallbackRecipientConfigured() {
			cancelStartup()
			log.Fatal("callback recipient activation requires exclusive authority over its private routes")
		}
		recipientEligibility, err := configuredCallbackRecipientEligibilityService(startup, app.voice != nil && pendingBrowser &&
			os.Getenv(callbackStationServiceEnabledEnv) == "true" && os.Getenv(callbackBrowserLinkEnabledEnv) == "true" &&
			os.Getenv(callbackBrowserActiveEnabledEnv) == "true")
		if err != nil {
			cancelStartup()
			log.Fatal(err)
		}
		custodyTransfer, err := newConfiguredCallbackCustodyTransferService(startup, app.voice != nil, recipientEligibility)
		if err != nil {
			cancelStartup()
			if recipientEligibility != nil {
				_ = recipientEligibility.Close()
			}
			log.Fatal(err)
		}
		physicalCustody, err := configuredCallbackPhysicalCustodyWitnessService(startup, recipientEligibility)
		if err != nil {
			cancelStartup()
			if custodyTransfer != nil {
				_ = custodyTransfer.Close()
			}
			if recipientEligibility != nil {
				_ = recipientEligibility.Close()
			}
			log.Fatal(err)
		}
		if custodyTransfer == nil {
			custodyTransfer = physicalCustody
		} else if physicalCustody != nil {
			custodyTransfer.physicalWitness = physicalCustody.physicalWitness
		}
		physicalTransfer, err := configuredCallbackPhysicalCustodyTransferService(startup, custodyTransfer)
		if err != nil {
			cancelStartup()
			if custodyTransfer != nil {
				_ = custodyTransfer.Close()
			}
			if recipientEligibility != nil {
				_ = recipientEligibility.Close()
			}
			log.Fatal(err)
		}
		if physicalTransfer != nil {
			custodyTransfer.physicalTransfer = physicalTransfer.physicalTransfer
		}
		if callbackBrowserBindingConfigured() && !callbackBrowserBindingExclusive() {
			cancelStartup()
			log.Fatal("callback Browser binding cannot start alongside Station or active Browser authority")
		}
		station, browserLink, err := configuredCallbackStationServices(startup, app.voice != nil, pendingBrowser)
		if err != nil {
			cancelStartup()
			if custodyTransfer != nil {
				_ = custodyTransfer.Close()
			}
			if recipientEligibility != nil {
				_ = recipientEligibility.Close()
			}
			log.Fatal(err)
		}
		if station != nil {
			app.callbackStation = station
			app.databases = append(app.databases, station.claimDB, station.evidenceDB)
		}
		if browserLink != nil {
			app.callbackBrowserLink = browserLink
			defer browserLink.Close()
		}
		cancelStartup()
		if recipientEligibility != nil {
			app.callbackRecipientEligibility = recipientEligibility
			defer recipientEligibility.Close()
		}
		if custodyTransfer != nil {
			app.callbackCustodyTransfer = custodyTransfer
			defer custodyTransfer.Close()
		}
		authoring := openDB("WORKFLOW_DB")
		app.workflows = workflowauthor.New(authoring)
		app.runKey = []byte(os.Getenv("WORKFLOW_RUN_KEY"))
		if len(app.runKey) != 64 {
			log.Fatal("invalid workflow run configuration")
		}
		chatDB := openDB("CHAT_DB")
		app.chats = chat.New(chatDB)
		scopeDB := openDB("OPS_SCOPE_DB")
		supervisorDB := openDB("OPS_SUPERVISOR_DB")
		reportingDB := openDB("OPS_REPORTING_DB")
		for _, database := range []*sql.DB{scopeDB, supervisorDB, reportingDB} {
			database.SetMaxOpenConns(3)
			database.SetMaxIdleConns(2)
		}
		app.operations = operations.New(scopeDB, supervisorDB, reportingDB)
		if os.Getenv(callbackLifecycleEnv) != "" {
			reader := openDB(callbackLifecycleEnv)
			reader.SetMaxOpenConns(2)
			reader.SetMaxIdleConns(1)
			if !validCallbackLifecycleReader(reader) {
				log.Fatal("callback lifecycle reader unavailable or invalid")
			}
			app.callbackLifecycleDB = reader
			app.callbackLifecycleLocal = true
			app.databases = append(app.databases, reader)
		}
		qualityDB := openDB("QUALITY_DB")
		qualityDB.SetMaxOpenConns(3)
		qualityDB.SetMaxIdleConns(2)
		app.quality = quality.New(qualityDB)
		smsDB := openDB("SMS_DB")
		smsDB.SetMaxOpenConns(3)
		smsDB.SetMaxIdleConns(2)
		app.sms = sms.New(smsDB)
		rootKey, err := hex.DecodeString(os.Getenv("SMS_FIXTURE_KEY"))
		if err != nil || len(rootKey) != 32 {
			log.Fatal("invalid local SMS fixture key")
		}
		app.smsKey = rootKey
		app.databases = append(app.databases, work, authoring, chatDB, scopeDB, supervisorDB, reportingDB, qualityDB, smsDB)
	}
	bindingStartup, cancelBindingStartup := context.WithTimeout(context.Background(), 5*time.Second)
	binding, err := configuredCallbackBrowserBinding(bindingStartup, app)
	if err != nil {
		cancelBindingStartup()
		log.Fatal(err)
	}
	if binding != nil {
		app.callbackBrowserBinding = binding
		if binding.link.activation != nil {
			app.callbackBrowserLink = binding.link
		}
		if binding.station != nil {
			app.callbackStation = binding.station
			// The Station logins can stay sealed during promotion and arm.
			defer binding.station.claimDB.Close()
			if binding.station.evidenceDB != nil {
				defer binding.station.evidenceDB.Close()
			}
		}
		if binding.recipient != nil {
			app.callbackRecipientActivation = binding.recipient
			defer binding.recipient.close()
		}
		defer binding.link.Close()
	}
	connectedTransport, err := configuredCallbackPhysicalConnectedTransport(bindingStartup, app.callbackBrowserLink,
		app.callbackStation, app.callbackPhysicalDeliveryTransport)
	if err != nil {
		cancelBindingStartup()
		log.Fatal(err)
	}
	if connectedTransport != nil {
		app.callbackBrowserLink.physicalPickup = true
		app.callbackBrowserLink.connectedMedia = true
		app.callbackPhysicalConnectedTransport = connectedTransport
		app.databases = append(app.databases, connectedTransport.db)
	}
	if link := app.callbackBrowserLink; link != nil && link.privateClaim != ([32]byte{}) {
		if app.system || link.tenant == "" || callbackPhysicalOwnerConfigured() || connectedTransport != nil || app.callbackPhysicalDeliveryTransport != nil {
			cancelBindingStartup()
			log.Fatal("private callback station requires an exclusive tenant profile")
		}
		app.callbackPhysicalConnectedEndEnabled = true
		app.callbackPhysicalCompletionEnabled = true
	}
	err = app.configureCallbackPhysicalOwner(bindingStartup)
	if err == nil {
		err = app.configureCallbackCallLater(bindingStartup)
	}
	if err == nil {
		err = app.configureCallbackPlatformPreflight(bindingStartup)
	}
	if err == nil {
		err = app.configureCallbackNoAnswerReceipts(bindingStartup)
	}
	cancelBindingStartup()
	if err != nil {
		log.Fatal(err)
	}
	for _, database := range app.databases {
		defer database.Close()
	}
	if app.callbackNoAnswerReceipts != nil {
		defer app.callbackNoAnswerReceipts.close()
	}

	if err := app.loadConnectors(os.Getenv("V2_CONNECTOR_CONFIG"), os.Getenv("V2_CONNECTOR_STATE")); err != nil {
		log.Fatal("invalid or unavailable tenant connector configuration or storage")
	}
	defer app.closeConnectors()
	server := &http.Server{
		Addr: ":8443", Handler: app.routes(),
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13},
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var profiles []string
	if app.core != nil {
		for name := range app.core.enabled {
			profiles = append(profiles, name)
		}
		sort.Strings(profiles)
	}
	waitForHealth, err := servicehealth.Start(ctx, "platform-"+mode, profiles, app.databasesReady, nil, nil)
	if err != nil {
		log.Fatal("invalid platform health reporter configuration")
	}
	defer func() { stop(); waitForHealth() }()
	if app.streams != nil {
		go app.streams.listen(ctx, app.routingDB)
	}
	var voiceDrained <-chan struct{}
	if app.router != nil && !app.core.uses("task-initiator") {
		go app.router.RelayIntake(ctx)
	}
	for _, c := range app.connectors {
		go c.run(ctx, app)
	}
	if app.chats != nil {
		go runCallbackRetention(ctx, app.routingDB)
		if os.Getenv("V2_CALLBACK_ALERTS") == "true" {
			go runCallbackAlerts(ctx, app.routingDB)
		}
		go app.chats.Relay(ctx, app.enqueueInteraction)
		go app.sms.RunRelay(ctx, app.enqueueInteraction)
		go app.sms.RunReplyRelay(ctx)
		if app.voice != nil {
			voiceDrained, err = serveVoice(ctx, app)
			if err != nil {
				log.Fatal(err)
			}
		}
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		defer cancel()
		if err := server.Shutdown(timeout); err != nil {
			_ = server.Close()
		}
	}()
	if err := server.ListenAndServeTLS("/tls/tls.crt", "/tls/tls.key"); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal("platform HTTPS listener could not run")
	}
	<-drained
	for _, c := range app.connectors {
		<-c.done
	}
	if voiceDrained != nil {
		<-voiceDrained
	}
}

func waitForPlatformDB(db *sql.DB) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for {
		attempt, stop := context.WithTimeout(ctx, 1500*time.Millisecond)
		err := db.PingContext(attempt)
		stop()
		if err == nil {
			return
		}
		select {
		case <-ctx.Done():
			log.Fatal("platform database startup timed out")
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func openDB(key string) *sql.DB {
	dsn := os.Getenv(key)
	if dsn == "" {
		log.Fatal("missing database configuration")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		log.Fatal("invalid database configuration")
	}
	db.SetMaxOpenConns(10)
	db.SetMaxIdleConns(4)
	db.SetConnMaxLifetime(15 * time.Minute)
	return db
}

func (app *application) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", app.health)
	if app.system {
		app.consoleRoutes(mux)
	} else {
		mux.HandleFunc("GET /{$}", serveAsset("index.html", "text/html; charset=utf-8"))
	}
	mux.HandleFunc("GET /assets/app.css", serveAsset("app.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /assets/locale.js", localeAsset())
	mux.HandleFunc("GET /assets/app.js", serveAsset("app.js", "text/javascript; charset=utf-8"))
	if !app.system {
		mux.HandleFunc("GET /assets/core-tools.js", serveAsset("core-tools.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/campaigns.js", serveAsset("campaigns.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/priority.js", serveAsset("priority.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/rehearsals.js", serveAsset("rehearsals.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/schedules.js", serveAsset("schedules.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/media-library.js", serveAsset("media-library.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/workspace-stream.js", serveAsset("workspace-stream.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/whatsapp.js", serveAsset("whatsapp.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/quality-feedback.js", serveAsset("quality-feedback.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/dial.js", serveAsset("dial.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/phone.js", serveAsset("phone.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/reports.js", serveAsset("reports.js", "text/javascript; charset=utf-8"))
		mux.HandleFunc("GET /assets/work-history.js", serveAsset("work-history.js", "text/javascript; charset=utf-8"))
	}
	mux.HandleFunc("GET /assets/recording.js", serveAsset("recording.js", "text/javascript; charset=utf-8"))
	if app.lifecycleEnabled {
		app.lifecycleRoutes(mux)
	}
	if app.system {
		app.systemRoutes(mux)
		if app.operatorServices {
			app.operatorServiceRoutes(mux)
		}
		mux.HandleFunc("GET /api/tenants", app.tenants)
		mux.HandleFunc("POST /api/tenants", app.createTenant)
	} else {
		app.tenantRoutes(mux)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; media-src 'self' blob:; img-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		w.Header().Set("Permissions-Policy", "microphone=(self), camera=()")
		if !app.system && r.Host == app.host && strings.HasPrefix(r.URL.Path, "/webhooks/") {
			app.connectorWebhook(w, r)
			return
		}
		if r.URL.Path != "/healthz" && (r.Host != app.host || (r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != app.origin)) {
			writeError(w, errAccess)
			return
		}
		if exportRedirect(r) {
			writeError(w, routing.ErrNotFound)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func serveAsset(name, media string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		data, err := web.ReadFile("web/" + name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", media)
		_, _ = w.Write(data)
	}
}

func (app *application) databasesReady(ctx context.Context) bool {
	for _, db := range app.databases {
		if db.PingContext(ctx) != nil {
			return false
		}
	}
	return ctx.Err() == nil
}

func (app *application) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	if !app.databasesReady(ctx) {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (app *application) operatorAuthorized(w http.ResponseWriter, r *http.Request) bool {
	if r.Header.Get("Authorization") == "" {
		permission := "read"
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			permission = "tenants"
		}
		_, ok := app.consoleAccess(w, r, permission)
		return ok
	}
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(app.token)) != 1 {
		write(w, http.StatusUnauthorized, map[string]string{"error": "system operator credentials required"})
		return false
	}
	return true
}

func (app *application) tenants(w http.ResponseWriter, r *http.Request) {
	if !app.operatorAuthorized(w, r) {
		return
	}
	tenants, err := app.identity.Tenants(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, http.StatusOK, map[string]any{"tenants": tenants})
}

func (app *application) createTenant(w http.ResponseWriter, r *http.Request) {
	if !app.operatorAuthorized(w, r) {
		return
	}
	var input identity.TenantInput
	if !decode(w, r, &input) {
		return
	}
	if !app.acquireHash(w) {
		return
	}
	defer func() { <-app.hashSlots }()
	var audit func(*sql.Tx, identity.Tenant) error
	if r.Header.Get("Authorization") == "" {
		actor, ok := app.consoleAccess(w, r, "tenants")
		if !ok {
			return
		}
		audit = func(tx *sql.Tx, t identity.Tenant) error {
			return consoleAudit(r.Context(), tx, actor, "tenant.create", t.ID, t.Slug)
		}
	}
	tenant, err := app.identity.CreateTenantWithAudit(r.Context(), input, []byte(app.token), audit)
	if err != nil {
		writeError(w, err)
		return
	}
	write(w, http.StatusCreated, tenant)
}

func (app *application) acquireHash(w http.ResponseWriter) bool {
	select {
	case app.hashSlots <- struct{}{}:
		return true
	default:
		writeError(w, errBusy)
		return false
	}
}

func tokenFrom(r *http.Request) string {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		return cookie.Value
	}
	return ""
}

func setSessionCookie(w http.ResponseWriter, token string, age int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", MaxAge: age, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
}

func (app *application) login(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Tenant   string `json:"tenant"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(w, r, &input) {
		return
	}
	if len(input.Tenant) > 64 || len(input.Email) > 254 || len(input.Password) > 256 {
		writeError(w, identity.ErrLogin)
		return
	}
	if !app.attempts.allow(identity.Normalize(input.Tenant) + "\n" + identity.Normalize(input.Email)) {
		writeError(w, errBusy)
		return
	}
	if !app.acquireHash(w) {
		return
	}
	defer func() { <-app.hashSlots }()
	session, token, err := app.identity.Login(r.Context(), input.Tenant, input.Email, input.Password)
	if err != nil {
		writeError(w, err)
		return
	}
	if old := tokenFrom(r); old != "" {
		if err := app.identity.Logout(r.Context(), old); err != nil {
			_ = app.identity.Logout(r.Context(), token)
			writeError(w, err)
			return
		}
	}
	setSessionCookie(w, token, 8*60*60)
	write(w, http.StatusOK, app.workspaceSession(session))
}

func (app *application) logout(w http.ResponseWriter, r *http.Request) {
	var input struct{}
	if !decode(w, r, &input) {
		return
	}
	token := tokenFrom(r)
	if err := app.identity.Logout(r.Context(), token); err != nil {
		writeError(w, err)
		return
	}
	if app.callbackBrowserLink != nil && token != "" {
		app.stopCallbackBrowserLink(sha256.Sum256([]byte(token)), "")
	}
	setSessionCookie(w, "", -1)
	write(w, http.StatusOK, map[string]string{"status": "signed_out"})
}

type signedHandler func(http.ResponseWriter, *http.Request, identity.Session)

func (app *application) authorized(role string, handle signedHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		session, err := app.identity.Session(r.Context(), tokenFrom(r))
		if err != nil {
			writeError(w, err)
			return
		}
		if role != "" && role != session.Role {
			writeError(w, errAccess)
			return
		}
		if !reportwire.MatchesViewer(r.Header, session.TenantID, session.UserID) {
			writeError(w, identity.ErrSession)
			return
		}
		if session.Role == "agent" {
			r = r.WithContext(routing.WithAgentSession(r.Context(), sha256.Sum256([]byte(tokenFrom(r)))))
		}
		handle(w, r, session)
	}
}

func mutation[T any](app *application, role string, status int, run func(*http.Request, identity.Session, T) (any, error)) http.HandlerFunc {
	return app.authorized(role, jsonMutation(status, run))
}

func jsonMutation[T any](status int, run func(*http.Request, identity.Session, T) (any, error)) signedHandler {
	return func(w http.ResponseWriter, r *http.Request, session identity.Session) {
		var input T
		if !decode(w, r, &input) {
			return
		}
		value, err := run(r, session, input)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, status, value)
	}
}

func (app *application) tenantRoutes(mux *http.ServeMux) {
	app.dialRoutes(mux)
	mux.HandleFunc("POST /api/agent/phone/lease", app.authorized("agent", app.phoneLease))
	app.coreRoutes(mux, "")
	if app.updatesEnabled {
		app.updateRoutes(mux)
	}
	if app.tools != nil {
		mux.HandleFunc("POST /api/agent/tools", app.authorized("agent", app.agentTools))
	}
	app.workflowRoutes(mux)
	if app.workflowResources {
		app.flowRoutes(mux)
	}
	app.chatRoutes(mux)
	app.operationsRoutes(mux)
	app.callbackLifecycleRoutes(mux)
	app.callbackHistoryRoutes(mux)
	app.callbackPolicyRoutes(mux)
	app.callbackAlertRoutes(mux)
	app.callbackBookingRoutes(mux)
	app.qualityRoutes(mux)
	app.recordingRoutes(mux)
	app.voicemailRoutes(mux)
	app.smsRoutes(mux)
	app.connectorRoutes(mux)
	if app.mailbox != nil || len(app.connectors) > 0 {
		app.mailboxRoutes(mux)
	}
	app.dispositionRoutes(mux)
	mux.HandleFunc("POST /api/login", app.login)
	mux.HandleFunc("POST /api/logout", app.logout)
	mux.HandleFunc("GET /api/session", app.authorized("", func(w http.ResponseWriter, _ *http.Request, s identity.Session) {
		write(w, http.StatusOK, app.workspaceSession(s))
	}))
	mux.HandleFunc("GET /api/admin", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		if r.URL.RawQuery != "" {
			query, err := url.ParseQuery(r.URL.RawQuery)
			if err != nil || len(query) != 1 || len(query["agentIds"]) != 1 {
				write(w, http.StatusBadRequest, map[string]string{"error": "send one list of agent IDs"})
				return
			}
			requested := strings.SplitN(query.Get("agentIds"), ",", identity.AgentPageSize+1)
			page, err := app.identity.AgentDirectory(r.Context(), s, app.lifecycleEnabled, requested)
			if errors.Is(err, identity.ErrInvalid) {
				write(w, http.StatusBadRequest, map[string]string{"error": "send 1 to 100 valid agent IDs"})
			} else if err != nil {
				writeError(w, err)
			} else {
				write(w, http.StatusOK, map[string]any{"agents": page.Agents, "lifecycleEnabled": page.LifecycleEnabled})
			}
			return
		}
		directory, err := app.identity.AgentDirectory(r.Context(), s, app.lifecycleEnabled, nil)
		if err != nil {
			writeError(w, err)
			return
		}
		snapshot, err := app.router.Admin(r.Context(), s.TenantID)
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusOK, struct {
			routing.AdminSnapshot
			identity.AgentDirectory
		}{snapshot, directory})
	}))
	mux.HandleFunc("POST /api/admin/agents", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, _ identity.Session) {
		var input identity.AccountInput
		if !decode(w, r, &input) || !app.acquireHash(w) {
			return
		}
		defer func() { <-app.hashSlots }()
		agent, err := app.identity.CreateAgentForAdmin(r.Context(), tokenFrom(r), input)
		if identity.StationUnavailable(err) {
			write(w, http.StatusConflict, map[string]string{"error": "Agent station unavailable. Refresh the directory and ask System Admin to check tenant status and station capacity."})
			return
		}
		if err != nil {
			writeError(w, err)
			return
		}
		write(w, http.StatusCreated, agent)
	}))
	type queueInput struct {
		Name string `json:"name"`
	}
	mux.HandleFunc("POST /api/admin/queues", mutation(app, "admin", http.StatusCreated, func(r *http.Request, s identity.Session, input queueInput) (any, error) {
		name := strings.TrimSpace(input.Name)
		if name == "" || len(name) > 100 {
			return nil, errInput
		}
		return app.router.CreateQueue(r.Context(), s.TenantID, name)
	}))
	type memberInput struct {
		QueueID string `json:"queueId"`
		AgentID string `json:"agentId"`
	}
	mux.HandleFunc("POST /api/admin/members", mutation(app, "admin", http.StatusOK, func(r *http.Request, s identity.Session, input memberInput) (any, error) {
		if !ids(input.QueueID, input.AgentID) {
			return nil, routing.ErrNotFound
		}
		return map[string]string{"status": "assigned"}, app.router.AddMember(r.Context(), s.TenantID, input.QueueID, input.AgentID)
	}))
	mux.HandleFunc("GET /api/agent", app.authorized("agent", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var voiceID string
		if values, ok := r.URL.Query()["voiceId"]; ok {
			if len(values) != 1 || !ids(values[0]) {
				writeError(w, errInput)
				return
			}
			voiceID = values[0]
		}
		result, err := app.router.AgentWithVoiceWithdrawal(r.Context(), s.TenantID, s.UserID, voiceID)
		if err != nil {
			writeError(w, err)
			return
		}
		app.writeAgentTransferSnapshot(w, r, s, result)
	}))
	for route, action := range map[string]string{
		"/transfer/targets": "targets", "/transfer/status": "status", "/transfer": "request",
	} {
		mux.HandleFunc("POST /api/agent/voice"+route, app.authorized("agent", app.transferAction(action)))
	}
	mux.HandleFunc("POST /api/agent/voice/hold", app.authorized("agent", app.holdAgent))
	mux.HandleFunc("POST /api/agent/next", mutation(app, "agent", http.StatusOK, func(r *http.Request, s identity.Session, _ struct{}) (any, error) {
		return app.router.Next(r.Context(), s.TenantID, s.UserID)
	}))
	mux.HandleFunc("POST /api/agent/voice/answer", app.authorized("agent", app.voiceAnswer))
	mux.HandleFunc("POST /api/agent/voice/callback/reserve", app.authorized("agent", app.reserveAgentCallback))
	mux.HandleFunc("GET /api/agent/voice/callback/reservation", app.authorized("agent", app.agentCallbackReservation))
	mux.HandleFunc("POST /api/agent/voice/callback/cancel", app.authorized("agent", app.cancelAgentCallback))
	app.callbackBrowserPendingRoutes(mux)
	if app.callbackPhysicalEndEnabled || app.callbackPhysicalConnectedEndEnabled {
		mux.HandleFunc("POST "+callbackPhysicalEndPath, app.authorized("agent", app.requestCallbackPhysicalEnd))
	}
	if app.callbackCallLaterEnabled {
		mux.HandleFunc("POST "+callbackManualDeferralPath, app.authorized("agent", app.requestCallbackCallLater))
	}
	mux.HandleFunc("POST /api/agent/voice/browser/start", app.authorized("agent", app.browserStart))
	mux.HandleFunc("POST /api/agent/voice/browser/poll", app.authorized("agent", app.browserPoll))
	mux.HandleFunc("POST /api/agent/voice/browser/recover/status", app.authorized("agent", app.browserRecoveryStatus))
	mux.HandleFunc("POST /api/agent/voice/browser/recover", app.authorized("agent", app.browserRecover))
	mux.HandleFunc("POST /api/agent/voice/end", app.authorized("agent", app.voiceEnd))
	type transition struct {
		ID       string `json:"id"`
		Revision int64  `json:"revision"`
	}
	for _, action := range []string{"accept", "decline", "wrap"} {
		mux.HandleFunc("POST /api/agent/"+action, mutation(app, "agent", http.StatusOK, func(r *http.Request, s identity.Session, input transition) (any, error) {
			if !ids(input.ID) {
				return nil, routing.ErrNotFound
			}
			if input.Revision < 1 {
				return nil, errInput
			}
			return app.router.Transition(r.Context(), s.TenantID, s.UserID, input.ID, action, input.Revision)
		}))
	}
}

func (app *application) adminHistory(w http.ResponseWriter, r *http.Request, session identity.Session) {
	events, err := history.Read(r.Context(), app.routingDB, session.TenantID)
	if err != nil {
		writeError(w, err)
		return
	}
	type historyItem struct {
		VariablesFailed bool      `json:"variablesFailed,omitempty"`
		Reason          string    `json:"callbackReason,omitempty"`
		HasNote         bool      `json:"hasNote,omitempty"`
		EventID         string    `json:"eventId"`
		InteractionID   string    `json:"interactionId"`
		Revision        int64     `json:"revision"`
		Kind            string    `json:"kind"`
		OccurredAt      time.Time `json:"occurredAt"`
	}
	items := make([]historyItem, 0, len(events))
	for _, event := range events {
		items = append(items, historyItem{
			EventID: event.EventID, InteractionID: event.InteractionID, Revision: event.Revision,
			Kind: event.Kind, OccurredAt: event.OccurredAt,
		})
	}
	if os.Getenv("V2_CALLBACK_ALERTS") == "true" && len(items) > 0 {
		_, err = routing.InTenant(r.Context(), app.routingDB, session.TenantID, func(tx *sql.Tx) (bool, error) {
			ids := make([]string, 0, len(items))
			for _, e := range items {
				ids = append(ids, e.InteractionID)
			}
			if len(ids) == 0 {
				return true, nil
			}
			failed, err := tx.QueryContext(r.Context(), `SELECT callback_task FROM v2_voice.callback_requests
 WHERE tenant_id=$1 AND callback_task=ANY($2::uuid[]) AND NOT variables_saved`, session.TenantID, ids)
			if err != nil {
				return false, err
			}
			for failed.Next() {
				var id string
				if err := failed.Scan(&id); err != nil {
					failed.Close()
					return false, err
				}
				for i := range items {
					if items[i].InteractionID == id {
						items[i].VariablesFailed = true
						break
					}
				}
			}
			if err := failed.Err(); err != nil {
				return false, err
			}
			rows, err := tx.QueryContext(r.Context(), `SELECT interaction_id,revision,CASE WHEN reason_kind='free_text' THEN 'Agent supplied reason' ELSE reason_label END,note<>'' FROM v2_routing.callback_pauses WHERE tenant_id=$1 AND interaction_id=ANY($2::uuid[])`, session.TenantID, ids)
			if err != nil {
				return false, err
			}
			defer rows.Close()
			for rows.Next() {
				var p historyItem
				if err := rows.Scan(&p.InteractionID, &p.Revision, &p.Reason, &p.HasNote); err != nil {
					return false, err
				}
				for i, e := range items {
					if e.InteractionID == p.InteractionID && e.Revision == p.Revision {
						items[i].Reason = p.Reason
						items[i].HasNote = p.HasNote
					}
				}
			}
			return true, rows.Err()
		})
		if err != nil {
			writeError(w, err)
			return
		}
	}
	write(w, http.StatusOK, struct {
		Events []historyItem `json:"events"`
	}{Events: items})
}

func ids(values ...string) bool {
	for _, value := range values {
		if !uuidPattern.MatchString(value) {
			return false
		}
	}
	return true
}

func decode(w http.ResponseWriter, r *http.Request, into any) bool {
	return decodeBounded(w, r, into, 16<<10)
}

func decodeBounded(w http.ResponseWriter, r *http.Request, into any, limitBytes int64) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		write(w, http.StatusUnsupportedMediaType, map[string]string{"error": "send an application/json request"})
		return false
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limitBytes))
	body = bytes.TrimSpace(body)
	if err == nil && len(body) > 0 && body[0] == '{' && wirejson.Decode(body, into) {
		return true
	}
	var limit *http.MaxBytesError
	if errors.As(err, &limit) {
		write(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request is too large"})
	} else {
		write(w, http.StatusBadRequest, map[string]string{"error": "request is not valid JSON for this action"})
	}
	return false
}

func writeError(w http.ResponseWriter, err error) {
	status, message := http.StatusServiceUnavailable, "request could not be completed. Try again"
	switch {
	case errors.Is(err, identity.ErrLogin), errors.Is(err, identity.ErrSession):
		status, message = http.StatusUnauthorized, err.Error()
	case errors.Is(err, errAccess):
		status, message = http.StatusForbidden, errAccess.Error()
	case errors.Is(err, routing.ErrNotFound):
		status, message = http.StatusNotFound, "this work item or resource is unavailable"
	case errors.Is(err, identity.ErrConflict):
		status, message = http.StatusConflict, identity.ErrConflict.Error()
	case errors.Is(err, routing.ErrConflict):
		status, message = http.StatusConflict, "the request conflicts with current work. Refresh and try again"
	case errors.Is(err, routing.ErrIntakeFull):
		status, message = http.StatusTooManyRequests, "intake backlog is full. Wait for queued receipts to clear and retry with the same external ID"
		w.Header().Set("Retry-After", "30")
	case errors.Is(err, routing.ErrDispositionInput):
		status, message = http.StatusUnprocessableEntity, "check the disposition settings"
	case errors.Is(err, routing.ErrDispositionLimit):
		status, message = http.StatusTooManyRequests, "this tenant has reached its local disposition limit"
	case errors.Is(err, routing.ErrMatcherUnavailable):
		status, message = http.StatusServiceUnavailable, "new offers are temporarily unavailable. Try again shortly"
		w.Header().Set("Retry-After", "1")
	case errors.Is(err, identity.ErrInvalid), errors.Is(err, errInput):
		status, message = http.StatusUnprocessableEntity, err.Error()
	case errors.Is(err, errBusy):
		status, message = http.StatusTooManyRequests, errBusy.Error()
		w.Header().Set("Retry-After", "10")
	}
	write(w, status, map[string]string{"error": message})
}

func write(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
