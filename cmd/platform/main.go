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
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/chat"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/quality"
	"projectpoutinev2/internal/redismatch"
	"projectpoutinev2/internal/routing"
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
	system          bool
	host            string
	origin          string
	token           string
	identity        *identity.Store
	router          *routing.Store
	routingDB       *sql.DB
	workflows       *workflowauthor.Store
	runKey          []byte
	chats           *chat.Store
	operations      *operations.Store
	quality         *quality.Store
	sms             *sms.Store
	smsKey          []byte
	voice           *voice.Store
	callbackStation *callbackStationService
	browser         browserRendezvous
	databases       []*sql.DB
	hashSlots       chan struct{}
	attempts        loginLimiter

	callbackBrowserPendingEnabled       bool
	callbackPhysicalEndEnabled          bool
	callbackPhysicalConnectedEndEnabled bool
	callbackPhysicalEndTransport        *callbackPhysicalEndTransport
	callbackPhysicalTerminalTransport   *callbackPhysicalTerminalTransport
	callbackPhysicalParkTransport       *callbackPhysicalParkTransport
	callbackPhysicalDeliveryTransport   *callbackPhysicalDeliveryTransport
	callbackPhysicalConnectedTransport  *callbackPhysicalConnectedTransport
	callbackPhysicalOwner               *callbackPhysicalEndScope
	callbackStationEnrollment           *callbackStationEnrollmentTransport
	callbackPhysicalCompletionEnabled   bool
	callbackLifecycleDB                 *sql.DB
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

func main() {
	app := &application{hashSlots: make(chan struct{}, 4)}
	switch os.Getenv("PLATFORM_MODE") {
	case "system":
		app.system = true
		app.host = "127.0.0.1:28444"
		app.token = os.Getenv("OPERATOR_TOKEN")
		if len(app.token) != 64 || os.Getenv("ROUTING_DB") != "" || os.Getenv("WORKFLOW_DB") != "" || os.Getenv("CHAT_DB") != "" ||
			os.Getenv("OPS_SCOPE_DB") != "" || os.Getenv("OPS_SUPERVISOR_DB") != "" || os.Getenv("OPS_REPORTING_DB") != "" ||
			os.Getenv("QUALITY_DB") != "" || os.Getenv("MATCH_REDIS_ADDR") != "" || os.Getenv("MATCH_REDIS_PASSWORD") != "" ||
			os.Getenv("WORKFLOW_RUN_KEY") != "" || os.Getenv("SMS_DB") != "" || os.Getenv("SMS_FIXTURE_KEY") != "" ||
			os.Getenv("VOICE_INGRESS_ENABLED") != "" || callbackStationServiceConfigured() || os.Getenv(callbackBrowserPendingEnv) != "" ||
			os.Getenv(callbackBrowserLinkEnabledEnv) != "" || os.Getenv(callbackBrowserLinkControlDSNEnv) != "" ||
			os.Getenv(callbackBrowserLinkRuntimeDSNEnv) != "" || os.Getenv(callbackBrowserLinkTenantEnv) != "" ||
			os.Getenv(callbackBrowserActiveEnabledEnv) != "" || callbackRecipientEligibilityConfigured() || callbackCustodyTransferConfigured() ||
			callbackPhysicalCustodyWitnessConfigured() || callbackPhysicalCustodyTransferConfigured() ||
			callbackPhysicalEndTransportConfigured() || callbackPhysicalTerminalTransportConfigured() ||
			callbackStationEnrollmentConfigured() || callbackBrowserBindingConfigured() || callbackPhysicalParkTransportConfigured() ||
			callbackPhysicalDeliveryTransportConfigured() || callbackPhysicalConnectedTransportConfigured() || callbackPhysicalOwnerConfigured() {
			log.Fatal("invalid system credentials or mode")
		}
	case "tenant":
		app.host = "localhost:28443"
		if os.Getenv("OPERATOR_TOKEN") != "" {
			log.Fatal("tenant process received system credentials")
		}
	default:
		log.Fatal("invalid platform mode")
	}
	app.origin = "https://" + app.host
	auth := openDB("IDENTITY_DB")
	app.identity = identity.New(auth)
	app.databases = append(app.databases, auth)
	if !app.system {
		work := openDB("ROUTING_DB")
		matchAddress, matchPassword := os.Getenv("MATCH_REDIS_ADDR"), os.Getenv("MATCH_REDIS_PASSWORD")
		if matchAddress == "" || len(matchPassword) != 64 {
			log.Fatal("missing V2 matching configuration")
		}
		matcher := redismatch.New(matchAddress, matchPassword)
		defer matcher.Close()
		app.router = routing.NewWithMatcher(work, matcher)
		app.routingDB = work
		if os.Getenv("VOICE_INGRESS_ENABLED") == "true" {
			app.voice = voice.New(work)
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
			defer binding.station.evidenceDB.Close()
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
	err = app.configureCallbackPhysicalOwner(bindingStartup)
	cancelBindingStartup()
	if err != nil {
		log.Fatal(err)
	}
	for _, database := range app.databases {
		defer database.Close()
	}

	server := &http.Server{
		Addr: ":8443", Handler: app.routes(),
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second,
		WriteTimeout: 15 * time.Second, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13},
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if app.chats != nil {
		go app.chats.Relay(ctx, app.enqueueInteraction)
		go app.sms.RunRelay(ctx, app.enqueueInteraction)
		go app.sms.RunReplyRelay(ctx)
		if app.voice != nil {
			if err := serveVoice(ctx, app); err != nil {
				log.Fatal(err)
			}
		}
	}
	go func() {
		<-ctx.Done()
		timeout, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		defer cancel()
		_ = server.Shutdown(timeout)
	}()
	if err := server.ListenAndServeTLS("/tls/tls.crt", "/tls/tls.key"); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal("platform HTTPS listener could not run")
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
	mux.HandleFunc("GET /{$}", serveAsset("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /assets/app.css", serveAsset("app.css", "text/css; charset=utf-8"))
	mux.HandleFunc("GET /assets/app.js", serveAsset("app.js", "text/javascript; charset=utf-8"))
	if app.system {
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
		if r.URL.Path != "/healthz" && (r.Host != app.host || (r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != app.origin)) {
			writeError(w, errAccess)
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

func (app *application) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Second)
	defer cancel()
	for _, db := range app.databases {
		if db.PingContext(ctx) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (app *application) operatorAuthorized(w http.ResponseWriter, r *http.Request) bool {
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
	tenant, err := app.identity.CreateTenant(r.Context(), input, []byte(app.token))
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
	write(w, http.StatusOK, session)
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
		handle(w, r, session)
	}
}

func mutation[T any](app *application, role string, status int, run func(*http.Request, identity.Session, T) (any, error)) http.HandlerFunc {
	return app.authorized(role, func(w http.ResponseWriter, r *http.Request, session identity.Session) {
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
	})
}

func (app *application) tenantRoutes(mux *http.ServeMux) {
	app.workflowRoutes(mux)
	app.chatRoutes(mux)
	app.operationsRoutes(mux)
	app.callbackLifecycleRoutes(mux)
	app.qualityRoutes(mux)
	app.voicemailRoutes(mux)
	app.smsRoutes(mux)
	app.dispositionRoutes(mux)
	mux.HandleFunc("POST /api/login", app.login)
	mux.HandleFunc("POST /api/logout", app.logout)
	mux.HandleFunc("GET /api/session", app.authorized("", func(w http.ResponseWriter, _ *http.Request, s identity.Session) {
		write(w, http.StatusOK, s)
	}))
	mux.HandleFunc("GET /api/admin/history", app.authorized("admin", app.adminHistory))
	mux.HandleFunc("GET /api/admin", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		agents, err := app.identity.Agents(r.Context(), s.TenantID)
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
			Agents []identity.User `json:"agents"`
		}{snapshot, agents})
	}))
	mux.HandleFunc("POST /api/admin/agents", app.authorized("admin", func(w http.ResponseWriter, r *http.Request, s identity.Session) {
		var input identity.AccountInput
		if !decode(w, r, &input) || !app.acquireHash(w) {
			return
		}
		defer func() { <-app.hashSlots }()
		agent, err := app.identity.CreateAgent(r.Context(), s.TenantID, input)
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
	type intakeInput struct {
		QueueID    string `json:"queueId"`
		ExternalID string `json:"externalId"`
		Subject    string `json:"subject"`
	}
	mux.HandleFunc("POST /api/admin/interactions", mutation(app, "admin", http.StatusCreated, func(r *http.Request, s identity.Session, input intakeInput) (any, error) {
		externalID, subject := strings.TrimSpace(input.ExternalID), strings.TrimSpace(input.Subject)
		if !ids(input.QueueID) {
			return nil, routing.ErrNotFound
		}
		reservedID := strings.ToLower(externalID)
		if externalID == "" || strings.HasPrefix(reservedID, "chat:") || strings.HasPrefix(reservedID, "sms:") ||
			strings.HasPrefix(reservedID, "voice:") || len(externalID) > 120 || subject == "" || len(subject) > 200 {
			return nil, errInput
		}
		return app.router.Enqueue(r.Context(), s.TenantID, input.QueueID, externalID, subject)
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
	type availability struct {
		Available *bool `json:"available"`
	}
	mux.HandleFunc("POST /api/agent/availability", mutation(app, "agent", http.StatusOK, func(r *http.Request, s identity.Session, input availability) (any, error) {
		if input.Available == nil {
			return nil, errInput
		}
		return app.router.SetAvailable(r.Context(), s.TenantID, s.UserID, *input.Available)
	}))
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
		EventID       string    `json:"eventId"`
		InteractionID string    `json:"interactionId"`
		Revision      int64     `json:"revision"`
		Kind          string    `json:"kind"`
		OccurredAt    time.Time `json:"occurredAt"`
	}
	items := make([]historyItem, 0, len(events))
	for _, event := range events {
		items = append(items, historyItem{
			EventID: event.EventID, InteractionID: event.InteractionID, Revision: event.Revision,
			Kind: event.Kind, OccurredAt: event.OccurredAt,
		})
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
