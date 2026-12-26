package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/directory"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/servicehealth"
)

const (
	coreSessionRole  = "v2_core_session"
	coreSessionPool  = 2
	coreDomainPool   = 3
	coreInFlight     = 16
	coreProbeTimeout = 1500 * time.Millisecond
)

var errCoreDB = errors.New("core database unavailable or permissions invalid")

// These services have no embedded store on the tenant process. Their migrations
// define the only writes that each non-owner login may perform.
type privateService struct {
	role, check string
	routes      func(*application, coreBinder)
	run         func(context.Context, *sql.DB)
}

var privateServices = map[string]privateService{
	"interaction-log": {"v2_interaction_log", interactionLogCheck, (*application).interactionLogRoutes, runInteractionLog},
	"schedule":        {"v2_schedule", scheduleCheck, (*application).scheduleRoutes, nil},
	"worker-pool":     {"v2_worker_pool", workerPoolCheck, (*application).workerPoolRoutes, runWorkerPool},
	"media-library":   {"v2_media_library", mediaLibraryCheck, (*application).mediaLibraryRoutes, nil},
	"queue-insights":  {"v2_queue_insights", insightCheck("queue-insights"), insightRoutesFor("queue-insights"), nil},
	"delivery-health": {"v2_delivery_health", insightCheck("delivery-health"), insightRoutesFor("delivery-health"), nil},
	"worker-health":   {"v2_worker_health", insightCheck("worker-health"), insightRoutesFor("worker-health"), nil},
}

func init() {
	for mode, service := range privateServices {
		coreRoles[mode] = service.role
	}
}

// TOP-2. A core process has no tenant platform, connector or operator setup.
func coreRuntimeEnv(mode string, env []string) bool {
	if coreRoles[mode] == "" {
		return false
	}
	for _, item := range env {
		name, value, _ := strings.Cut(item, "=")
		if value == "" {
			continue
		}
		switch name {
		case "V2_SERVICE_HEALTH_DB", "V2_POD_UID", "V2_POD_NAME":
			continue
		case "V2_HEALTH_SUPERVISED":
			if !servicehealth.Controllable(mode) || value != "true" {
				return false
			}
			continue
		case "CORE_DB":
			if mode == "workflow-preview" {
				return false
			}
			continue
		case "CORE_ADDR", "CORE_SESSION_DB", "CORE_TLS_DIR", "PLATFORM_MODE":
			continue
		}
		if strings.HasSuffix(name, "_DB") || strings.HasSuffix(name, "_DSN") || strings.HasPrefix(name, "PG") {
			return false
		}
		for _, prefix := range []string{"CORE_", "OPERATOR_", "V2_", "VOICE_", "VOICEMAIL_", "MATCH_", "SMS_", "WORKFLOW_"} {
			if strings.HasPrefix(name, prefix) {
				return false
			}
		}
	}
	return true
}

func coreDBConfig(dsn, role string) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || dsn == "" || cfg.User != role || cfg.Database == "" || len(cfg.Fallbacks) != 0 || len(cfg.RuntimeParams) != 0 {
		return nil, errCoreDB
	}
	// Match the local deployment. Socket access is used by the isolated fixture.
	if cfg.Host != "/var/run/postgresql" && (cfg.Host != coreHost("postgres") || cfg.Port != 5432 || cfg.Database != "poutine_v2" || cfg.Password == "") {
		return nil, errCoreDB
	}
	cfg.ConnectTimeout = 2 * time.Second
	cfg.RuntimeParams = map[string]string{"synchronous_commit": "on", "statement_timeout": "7000", "lock_timeout": "2000", "application_name": "core-" + role}
	if role == coreSessionRole || role == "v2_core_history" || role == "v2_ops_supervisor" || role == "v2_ops_reporting" {
		cfg.RuntimeParams["default_transaction_read_only"] = "on"
	}
	return cfg, nil
}

// INV-3. Check the actual login and grants on every new connection and
// readiness probe. Missing scope policies must not look like an empty board.
// Only these compiled values are interpolated into the catalog query.
var coreReads = map[string]string{
	"queue-position": `
 ('v2_routing.queues','tenant_scope','tenant_id id policy_revision required_skill overflow_seconds'),
 ('v2_identity.users','users_read','tenant_id id role active'),
 ('v2_routing.interactions','tenant_scope','tenant_id id queue_id assigned_agent_id revision state callback_source_id work_kind enqueued_at external_id voice_call_id voice_deadline offer_expires_at'),
 ('v2_routing.agent_state','tenant_scope','tenant_id agent_id available digital_max channel_limits'),
 ('v2_routing.queue_members','tenant_scope','tenant_id queue_id agent_id routing_skills reserve_agent slot_enabled dispatch_priority'),
 ('v2_routing.outbox','tenant_scope','tenant_id interaction_id agent_id revision event_kind occurred_at'),
 ('v2_voice.calls','tenant_scope','tenant_id id queue_id routed_queue_id deadline state interaction_id'),
 ('v2_voice.voicemail_assets','tenant_scope','tenant_id interaction_id sealed expires_at'),
 ('v2_voice.callback_requests','tenant_scope','tenant_id id queue_id call_id callback_task source_task binding booked_for booking_admitted_at booking_cancelled_at recipient_kind inbound_ended_at')`,
	"session": `
 ('v2_identity.sessions','tenant_scope','tenant_id token_hash user_id expires_at'),
 ('v2_identity.users','core_session_user','tenant_id id role active')`,
	"admin-history": `
 ('v2_history.events','core_history_reader','tenant_id event_id interaction_id revision kind occurred_at')`,
	"task-initiator": `
 ('v2_identity.users','users_read','tenant_id id active role'),
 ('v2_routing.agent_state','tenant_scope','tenant_id agent_id available digital_max capacity_revision channel_limits'),
 ('v2_routing.queues','tenant_scope','tenant_id id name policy_revision required_skill overflow_seconds'),
 ('v2_routing.queue_members','tenant_scope','tenant_id queue_id agent_id routing_skills reserve_agent slot_enabled dispatch_priority'),
 ('v2_routing.intake_outbox','tenant_scope','tenant_id id queue_id subject external_id event_id dispatch_after delivered_at received_at history_required'),
 ('v2_routing.interactions','tenant_scope','tenant_id id queue_id assigned_agent_id external_id subject state revision offer_expires_at voice_deadline voice_can_answer voice_end_pending voice_browser_media work_kind enqueued_at'),
 ('v2_routing.outbox','tenant_scope','tenant_id interaction_id event_kind')`,
	"agent-presence": `
 ('v2_identity.users','users_read','tenant_id id active role'),
 ('v2_routing.agent_state','tenant_scope','tenant_id agent_id available idle_since digital_max channel_limits'),
 ('v2_routing.interactions','tenant_scope','tenant_id id queue_id assigned_agent_id subject state revision offer_expires_at voice_deadline voice_can_answer voice_end_pending voice_browser_media work_kind callback_source_id external_id slot_number'),
 ('v2_routing.queue_members','tenant_scope','tenant_id queue_id agent_id'),
 ('v2_routing.queue_disposition_groups','tenant_scope','tenant_id queue_id group_id'),
 ('v2_routing.dispositions','tenant_scope','tenant_id id label'),
 ('v2_routing.disposition_group_members','tenant_scope','tenant_id group_id disposition_id'),
 ('v2_voice.voicemail_assets','tenant_scope','tenant_id interaction_id sealed expires_at'),
 ('v2_voice.callback_requests','tenant_scope','tenant_id id queue_id call_id callback_task source_task binding booked_for booking_admitted_at booking_cancelled_at recipient_kind inbound_ended_at'),
 ('v2_voice.callback_reservations','tenant_scope','tenant_id attempt_id interaction_id agent_id session_hash binding queue_id deadline state offer_revision'),
 ('v2_voice.callback_station_claims','tenant_scope','tenant_id attempt_id settled_at stop_reason'),
 ('v2_routing.outbox','tenant_scope','tenant_id interaction_id event_kind')`,
	"live-supervision": `
 ('v2_operations.supervisor_queues','supervisor_own_scope','tenant_id supervisor_id queue_id'),
 ('v2_identity.users','operations_member_read','tenant_id id display_name role active'),
 ('v2_routing.queues','operations_visible_queues','tenant_id id name'),
 ('v2_routing.queue_members','operations_visible_members','tenant_id queue_id agent_id'),
 ('v2_routing.agent_state','operations_visible_agents','tenant_id agent_id available digital_max'),
 ('v2_routing.interactions','operations_visible_interactions','tenant_id id queue_id assigned_agent_id state enqueued_at offer_expires_at voice_deadline work_kind'),
 ('v2_routing.outbox','operations_visible_transfer_events','tenant_id interaction_id event_kind occurred_at')`,
	"reporting": `
 ('v2_history.events','operations_history_read','tenant_id interaction_id revision kind occurred_at received_at'),
 ('v2_history.review_facts','scoped_reviews','tenant_id task_id leg_id segment_id evaluator_id card_id revision recorded_at submitted_at score'),
 ('v2_routing.interactions','tenant_scope','tenant_id id queue_id work_kind'),
 ('v2_routing.queues','tenant_scope','tenant_id id name')`,
	"report-exports": `
 ('v2_history.events','export_history_read','tenant_id interaction_id revision kind occurred_at received_at'),
 ('v2_history.review_facts','export_reviews','tenant_id task_id leg_id segment_id evaluator_id card_id revision recorded_at submitted_at score'),
 ('v2_routing.interactions','tenant_scope','tenant_id id queue_id work_kind'),
 ('v2_routing.queues','tenant_scope','tenant_id id name')`,
}

func corePermissionCheck(mode string) string {
	const login = ` SELECT current_user=$1::name AND current_user=session_user
 AND current_setting('synchronous_commit')='on' AND current_setting('row_security')='on'
 AND r.rolcanlogin AND NOT (r.rolsuper OR r.rolinherit OR r.rolreplication OR r.rolcreatedb OR r.rolcreaterole OR r.rolbypassrls)
 AND NOT EXISTS (SELECT FROM pg_auth_members WHERE r.oid IN (member,roleid))`
	const source = ` FROM pg_roles r WHERE r.rolname=current_user`
	if mode == "directory" {
		return login + " AND (" + directoryCheck + ")" + source
	}
	if svc, ok := privateServices[mode]; ok {
		return login + " AND (" + svc.check + ")" + source
	}
	query := `WITH required(rel,policy,fields) AS (VALUES ` + coreReads[mode] + `)` + login + `
 AND NOT EXISTS (
  SELECT FROM required q JOIN pg_class c ON c.oid=q.rel::regclass
  WHERE NOT has_schema_privilege(c.relnamespace,'USAGE')
  OR EXISTS (SELECT FROM unnest(string_to_array(q.fields,' ')) AS field
             WHERE NOT has_column_privilege(c.oid,field,'SELECT'))
  OR NOT (c.relforcerowsecurity AND row_security_active(c.oid)
      AND EXISTS (SELECT FROM pg_policy p WHERE p.polrelid=c.oid AND p.polname=q.policy
       AND p.polcmd IN ('*','r') AND (0=ANY(p.polroles) OR r.oid=ANY(p.polroles))
       AND p.polpermissive=(q.policy NOT LIKE 'operations_visible_%')))
  -- PostgreSQL requires a permissive policy in addition to the restrictive
  -- supervisor policies. Its absence would otherwise produce an empty board.
  OR (q.policy LIKE 'operations_visible_%' AND NOT EXISTS (
      SELECT FROM pg_policy p WHERE p.polrelid=c.oid AND p.polname='tenant_scope'
       AND p.polcmd IN ('*','r') AND (0=ANY(p.polroles) OR r.oid=ANY(p.polroles)) AND p.polpermissive))
 )`
	if mode == "queue-position" || mode == "agent-presence" || mode == "task-initiator" {
		query += " AND (" + routing.ChannelCapacityCheck + ")"
	}
	if mode == "queue-position" {
		query += ` AND current_setting('transaction_read_only')='on'
		AND has_function_privilege('v2_identity.position_online(uuid,uuid,bytea)','EXECUTE')
		AND has_function_privilege('v2_voice.position_due(uuid,uuid,bigint)','EXECUTE')
		AND has_function_privilege('v2_identity.routing_session(uuid,boolean)','EXECUTE')
		AND has_function_privilege('v2_routing.private_recipient(uuid,uuid,uuid)','EXECUTE')
		AND has_table_privilege('v2_voice.bindings','SELECT')`
	} else if mode == "agent-presence" || mode == "task-initiator" {
		query += ` AND NOT EXISTS (
    SELECT FROM unnest(ARRAY['tenant_id','interaction_id','revision','event_kind','agent_id']) AS field
    WHERE NOT has_column_privilege('v2_routing.outbox',field,'INSERT'))
   AND NOT has_column_privilege('v2_routing.outbox','id','INSERT')`
	} else {
		// No mutations or extra readable columns in application schemas.
		query += ` AND NOT EXISTS (
   SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
   LEFT JOIN required q ON c.oid=q.rel::regclass
   WHERE left(n.nspname,3)='v2_' AND c.relkind IN ('r','p','v','m','f')
   AND (has_table_privilege(c.oid,'DELETE,TRUNCATE,TRIGGER')
    OR has_any_column_privilege(c.oid,'INSERT,UPDATE,REFERENCES')
    OR (has_any_column_privilege(c.oid,'SELECT') AND (q.rel IS NULL OR EXISTS (
      SELECT FROM pg_attribute a WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
       AND a.attname<>ALL(string_to_array(q.fields,' ')) AND has_column_privilege(c.oid,a.attnum,'SELECT')))))
  )`
	}
	switch mode {
	case "session":
		query += ` AND has_function_privilege('v2_identity.routing_active()','EXECUTE')`
	case "task-initiator":
		query += " AND (" + campaignCheck + ")"
		query += ` AND has_table_privilege('v2_routing.agent_state','INSERT')
		 AND has_column_privilege('v2_routing.agent_state','digital_max','UPDATE')
		 AND has_column_privilege('v2_routing.agent_state','capacity_revision','UPDATE')
		 AND has_column_privilege('v2_routing.agent_state','channel_limits','UPDATE')`
		query += ` AND has_function_privilege('v2_routing.intake_due(uuid)','EXECUTE')
   AND NOT EXISTS (SELECT FROM unnest(ARRAY['policy_revision','required_skill','overflow_seconds']) AS field
       WHERE NOT has_column_privilege('v2_routing.queues',field,'UPDATE'))
   AND NOT EXISTS (SELECT FROM unnest(ARRAY['routing_skills','reserve_agent','dispatch_priority','slot_enabled']) AS field
       WHERE NOT has_column_privilege('v2_routing.queue_members',field,'UPDATE'))
   AND has_function_privilege('v2_identity.routing_active()','EXECUTE')
   AND has_table_privilege('v2_routing.interactions','INSERT')
   AND NOT EXISTS (
    SELECT FROM unnest(ARRAY['tenant_id','id','queue_id','external_id','subject','received_at','dispatch_after','delivered_at','history_required']) AS field
    WHERE NOT has_column_privilege('v2_routing.intake_outbox',field,'INSERT'))
   AND has_column_privilege('v2_routing.intake_outbox','delivered_at','UPDATE')
   AND has_column_privilege('v2_routing.intake_outbox','dispatch_after','UPDATE')
   AND NOT has_column_privilege('v2_routing.intake_outbox','history_sequence','UPDATE')
   AND NOT has_column_privilege('v2_routing.intake_outbox','event_id','INSERT')`
	case "agent-presence":
		query += ` AND has_function_privilege('v2_identity.routing_presence(uuid,bytea,text,uuid)','EXECUTE')
   AND has_function_privilege('v2_identity.routing_session(uuid,boolean)','EXECUTE')
   AND has_function_privilege('v2_identity.lock_agent_session(uuid,uuid,bytea)','EXECUTE')
   AND has_function_privilege('v2_routing.private_recipient(uuid,uuid,uuid)','EXECUTE')
   AND has_table_privilege('v2_voice.bindings','SELECT')
   AND has_column_privilege('v2_voice.callback_requests','booking_admitted_at','UPDATE')
   AND has_column_privilege('v2_voice.callback_reservations','state','UPDATE')
   AND has_column_privilege('v2_voice.callback_station_claims','stop_reason','UPDATE')
   AND has_table_privilege('v2_routing.interactions','UPDATE')
   AND has_table_privilege('v2_routing.agent_state','UPDATE')
   AND has_table_privilege('v2_routing.agent_state','INSERT')`
	case "live-supervision":
		query += ` AND has_function_privilege('v2_operations.agent_online(uuid)','EXECUTE')`
	case "reporting":
		query += ` AND 2=(
		 SELECT count(*) FROM pg_proc p JOIN pg_roles owner_role ON owner_role.oid=p.proowner
		 WHERE p.oid IN (to_regprocedure('v2_routing.report_task_v1(uuid,bigint,text)'),
		                 to_regprocedure('v2_routing.report_people_v1(text,uuid)'))
		   AND owner_role.rolname='v2_schema_owner' AND NOT (owner_role.rolsuper OR owner_role.rolbypassrls)
		   AND p.prosecdef AND 'search_path=pg_catalog'=ANY(p.proconfig)
		   AND has_function_privilege(p.oid,'EXECUTE')
		   AND NOT EXISTS (SELECT FROM aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) acl
		      WHERE acl.grantee<>p.proowner AND (acl.grantee<>r.oid OR acl.is_grantable))
		   AND NOT EXISTS (
		    SELECT FROM (VALUES ('v2_history','events','report_stage_owner'),
		      ('v2_routing','outbox','tenant_scope'),('v2_routing','completion_receipts','tenant_scope'),
		      ('v2_identity','login_aliases','alias_scope'),
		      ('v2_identity','users','users_agent_session_owner')) AS needed(ns,rel,policy)
		    WHERE NOT EXISTS (
		     SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
		     JOIN pg_policy pol ON pol.polrelid=c.oid
		     WHERE n.nspname=needed.ns AND c.relname=needed.rel AND c.relforcerowsecurity AND c.relrowsecurity
		       AND pol.polname=needed.policy AND pol.polpermissive AND pol.polcmd IN ('*','r')
		       AND (0=ANY(pol.polroles) OR p.proowner=ANY(pol.polroles)))))`
	case "report-exports":
		// The report is read in a read-only transaction. Only the snapshot
		// routines may mutate state, with no direct access to those tables.
		query += " AND (" + exportCheck + ")"
	}
	return query + source
}

func tenantTx(ctx context.Context, db *sql.DB, tenant string, run func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", tenant); err != nil {
		return err
	}
	if err = run(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type corePool struct {
	*sql.DB
	check, role string
}

func newCorePool(cfg *pgx.ConnConfig, mode string, limit int) corePool {
	q := corePermissionCheck(mode)
	db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		var ok bool
		if err := c.QueryRow(ctx, q, cfg.User).Scan(&ok); err != nil || !ok {
			_ = c.Close(ctx)
			return errCoreDB
		}
		return nil
	}))
	db.SetMaxOpenConns(limit)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(10 * time.Minute)
	return corePool{db, q, cfg.User}
}

func (p corePool) ready(ctx context.Context) bool {
	var ok bool
	return p.QueryRowContext(ctx, p.check, p.role).Scan(&ok) == nil && ok
}

// The kubelet can probe over HTTPS without a client certificate. A verified
// chain alone is insufficient for API calls. Only the tenant gateway may call.
func coreGuard(mode string, api http.Handler, ready func(context.Context) bool) http.Handler {
	slots := make(chan struct{}, coreInFlight)
	host := coreHost(mode) + ":8443"
	client := coreHost("platform-tenant")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method == http.MethodGet {
			switch r.URL.Path {
			case "/healthz":
				w.WriteHeader(http.StatusOK)
				return
			case "/readyz":
				ctx, cancel := context.WithTimeout(r.Context(), coreProbeTimeout)
				defer cancel()
				if !ready(ctx) {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusOK)
				return
			}
		}
		if r.Host != host || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
			writeError(w, errAccess)
			return
		}
		cert := r.TLS.VerifiedChains[0][0]
		if !corePeer(cert, client, x509.ExtKeyUsageClientAuth) || !time.Now().Before(cert.NotAfter) ||
			(r.Method != http.MethodGet && (len(r.Header.Values("Origin")) != 1 || r.Header.Get("Origin") != "https://"+host)) {
			writeError(w, errAccess)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			writeError(w, errCoreDB)
			return
		}
		if mode == "report-exports" && exportRedirect(r) {
			writeError(w, routing.ErrNotFound)
			return
		}
		api.ServeHTTP(w, r)
	})
}

func runCoreService(mode string) error {
	if !coreRuntimeEnv(mode, os.Environ()) {
		return errors.New("invalid core service environment")
	}
	cert, roots, err := coreTLS(os.Getenv("CORE_TLS_DIR"), coreHost(mode), x509.ExtKeyUsageServerAuth)
	if err != nil {
		return errors.New("invalid core server TLS configuration")
	}
	sessions, err := coreDBConfig(os.Getenv("CORE_SESSION_DB"), coreSessionRole)
	if err != nil {
		return errCoreDB
	}
	auth := newCorePool(sessions, "session", coreSessionPool)
	defer auth.Close()
	// Preview has no domain storage. Never mount a workflow authoring login.
	db := auth
	if mode != "workflow-preview" {
		domain, err := coreDBConfig(os.Getenv("CORE_DB"), coreRoles[mode])
		if err != nil || sessions.Host != domain.Host || sessions.Port != domain.Port || sessions.Database != domain.Database {
			return errCoreDB
		}
		switch mode {
		case "queue-position", "queue-insights", "delivery-health", "worker-health":
			domain.RuntimeParams["default_transaction_read_only"] = "on"
		}
		db = newCorePool(domain, mode, coreDomainPool)
		defer db.Close()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ready := func(probe context.Context) bool {
		return ctx.Err() == nil && auth.ready(probe) && (db.DB == auth.DB || db.ready(probe))
	}
	startup, cancel := context.WithTimeout(ctx, 6*time.Second)
	ok := ready(startup)
	cancel()
	if !ok {
		return errCoreDB
	}

	app := &application{identity: identity.NewSessionReader(auth.DB), coreDB: db.DB}
	switch mode {
	case "directory":
		app.directory = directory.New(db.DB)
	case "task-initiator", "agent-presence", "queue-position":
		app.router = routing.NewSessionRouter(db.DB, nil)
	case "admin-history":
		app.routingDB = db.DB
	case "live-supervision":
		app.operations = operations.New(nil, db.DB, nil)
	case "reporting", "report-exports":
		app.operations = operations.New(nil, nil, db.DB)
	}
	mux := http.NewServeMux()
	app.coreRoutes(mux, mode)
	var draining, terminating atomic.Bool
	var active atomic.Int32
	guard := coreGuard(mode, mux, ready)
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Publish admission before reading the drain flag. Once withdrawn,
			// a zero count rules out any earlier request still using the store.
			if r.URL.Path != "/healthz" && r.URL.Path != "/readyz" {
				active.Add(1)
				defer active.Add(-1)
			}
			// Keep liveness green while the readiness probe withdraws this
			// endpoint. Existing downloads finish under normal server limits.
			if draining.Load() && r.URL.Path != "/healthz" {
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			guard.ServeHTTP(w, r)
		}),
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
			ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: roots},
		ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 8 * time.Second, WriteTimeout: 10 * time.Second,
		IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	addr := os.Getenv("CORE_ADDR")
	if addr == "" {
		addr = ":8443"
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return errors.New("core listener unavailable")
	}
	waitHealth, err := servicehealth.Start(ctx, mode, nil, ready, func(value bool) {
		draining.Store(value)
		srv.SetKeepAlivesEnabled(!value)
	}, func(terminate bool) {
		terminating.Store(terminate)
		stop()
	}, func() bool { return active.Load() != 0 })
	if err != nil {
		listener.Close()
		return err
	}
	defer func() { stop(); waitHealth() }()

	// Start recovery only after credentials, grants and socket have been checked.
	// Keep both pools open until the last recovery transaction has exited.
	run := privateServices[mode].run
	if mode == "task-initiator" {
		run = func(ctx context.Context, _ *sql.DB) { app.router.RelayIntake(ctx) }
	} else if mode == "report-exports" {
		run = runReportExports
	}
	if run != nil {
		joined := make(chan struct{})
		go func() { defer close(joined); run(ctx, db.DB) }()
		defer func() { stop(); <-joined }()
	}
	done := make(chan error, 1)
	go func() { done <- srv.ServeTLS(listener, "", "") }()
	select {
	case <-done:
		_ = srv.Close()
		return errors.New("core service listener failed")
	case <-ctx.Done():
		timeout := 10 * time.Second
		if terminating.Load() {
			timeout = 2 * time.Second
		}
		drain, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		if srv.Shutdown(drain) != nil {
			_ = srv.Close()
			return errors.New("core shutdown timed out")
		}
		if !errors.Is(<-done, http.ErrServerClosed) {
			return errors.New("core service listener failed")
		}
		return nil
	}
}
