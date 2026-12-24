package main

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

const privateMount = "/callback-private-station/"

var privateUnavailable = errors.New("private station configuration unavailable")

func privateField(name string) string {
	f, err := os.Open(privateMount + name)
	if err != nil {
		return ""
	}
	defer f.Close()
	stat, e := f.Stat()
	if e != nil || !stat.Mode().IsRegular() || stat.Mode().Perm()&0137 != 0 || stat.Size() > 128 {
		return ""
	}
	data, e := io.ReadAll(io.LimitReader(f, 129))
	if e != nil || int64(len(data)) != stat.Size() {
		return ""
	}
	return strings.TrimSuffix(string(data), "\n")
}

func privatePool(ctx context.Context, role, password, proc string) (*sql.DB, error) {
	raw, err := hex.DecodeString(password)
	if err != nil || len(raw) != 32 || [32]byte(raw) == ([32]byte{}) || hex.EncodeToString(raw) != password {
		return nil, privateUnavailable
	}
	cfg, e := pgx.ParseConfig("postgres://" + role + ":" + password + "@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=verify-full&sslrootcert=" + privateMount + "db-ca.crt&connect_timeout=2")
	if e != nil || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || len(cfg.Fallbacks) != 0 {
		return nil, privateUnavailable
	}
	cfg.RuntimeParams = map[string]string{"statement_timeout": "1400", "synchronous_commit": "on", "lock_timeout": "250"}
	db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		var good bool
		if c.QueryRow(ctx, `SELECT current_user=$1 AND session_user=current_user AND current_database()='poutine_v2'
  AND rolcanlogin AND NOT (rolsuper OR rolcreatedb OR rolcreaterole OR rolinherit OR rolreplication OR rolbypassrls)
  AND NOT EXISTS(SELECT FROM pg_auth_members m WHERE r.oid IN (m.member,m.roleid))
  AND NOT has_schema_privilege(r.oid,'v2_voice','CREATE')
  AND NOT EXISTS(SELECT FROM pg_class c WHERE c.relnamespace='v2_voice'::regnamespace AND c.relkind IN ('r','p','v','m','f')
    AND (has_table_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE,REFERENCES,TRIGGER') OR
    has_any_column_privilege(r.oid,c.oid,'SELECT,INSERT,UPDATE,REFERENCES')))
  FROM pg_roles r WHERE rolname=current_user`, role).Scan(&good) != nil || !good {
			return privateUnavailable
		}
		return nil
	}))
	db.SetMaxOpenConns(2)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(5 * time.Minute)
	if requireCallbackStationDatabaseAuthority(ctx, db, role, proc) != nil {
		db.Close()
		return nil, privateUnavailable
	}
	return db, nil
}

func privateStationBinding(ctx context.Context, app *application) (*callbackBrowserBinding, error) {
	if os.Getenv(privateStationEnv) != "installed-local" || !app.callbackBrowserPendingAvailable() || !callbackBrowserBindingExclusive() ||
		app.callbackStationEnrollment != nil || callbackBrowserActivationConfigured() || callbackStationActivationConfigured() || callbackRecipientActivationConfigured() ||
		os.Getenv(callbackBrowserBindingProfileEnv) != "" || os.Getenv(callbackBrowserBindingDBEnv) != "" {
		return nil, privateUnavailable
	}
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "PG") {
			return nil, privateUnavailable
		}
	}
	t, r := privateField("tenant"), privateField("runtime")
	adapter, aok := callbackTerminalPin(privateField("adapter.sha256"))
	executor, eok := callbackTerminalPin(privateField("executor.sha256"))
	ac, ea := loadCallbackStationClientCA(privateMount + "adapter-ca.crt")
	ec, ee := loadCallbackStationClientCA(privateMount + "executor-ca.crt")
	if !voicewire.IsUUID(t) || !voicewire.IsUUID(r) || t == r || !aok || !eok || adapter == executor || ea != nil || ee != nil || ac.Equal(ec) {
		return nil, privateUnavailable
	}
	pc, pa, pe := privateField("control.password"), privateField("adapter.password"), privateField("executor.password")
	if pc == pa || pc == pe || pa == pe {
		return nil, privateUnavailable
	}
	control, err := privatePool(ctx, callbackBrowserLinkControlRole, pc, "v2_voice.prepare_private_station(uuid,uuid,uuid,uuid,bytea,uuid,bytea,bytea,bytea)")
	if err != nil {
		return nil, err
	}
	runtime, err := privatePool(ctx, callbackBrowserLinkRuntimeRole, pa, "v2_voice.private_station_media(bytea,uuid,uuid,uuid,uuid,bigint,uuid,uuid,bigint,text,bytea,bytea,uuid,bytea,uuid)")
	if err != nil {
		control.Close()
		return nil, err
	}
	claim, err := privatePool(ctx, callbackStationServiceExecutor, pe, "v2_voice.claim_private_station_v2(bytea,uuid,uuid,uuid,uuid,bigint,bytea)")
	if err != nil {
		control.Close()
		runtime.Close()
		return nil, err
	}
	link := &callbackBrowserLinkService{tenant: t, control: control, runtime: runtime, activation: &callbackBrowserActivation{runtime: r, leaf: adapter, clientCA: ac}, active: true, privateClaim: executor, physicalPickup: true, connectedMedia: true}
	station := &callbackStationService{claimDB: claim, browserLink: link, activation: &callbackStationActivation{tenant: t, runtime: r, claimLeaf: executor, clientCA: ec}}
	return &callbackBrowserBinding{link: link, station: station, generation: r, store: app.router.WithPrivateCallbackBrowserIntents()}, nil
}
