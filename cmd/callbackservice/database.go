package main

import (
	"context"
	"crypto/x509"
	"database/sql"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

const role = "v2_callback_service_worker"
const dbHost = "postgres.projectpoutine-v2.svc.cluster.local"
const callLimit = 1500 * time.Millisecond

var dsnPattern = regexp.MustCompile("^postgres://" + role + ":[a-f0-9]{64}@" + regexp.QuoteMeta(dbHost) + ":5432/poutine_v2[?]sslmode=verify-full$")

// Keep the old entry point usable during a drained upgrade. An explicit V2
// worker must refuse to run without the connected-aware reconciliation grant.
func reconciliation() (string, error) {
	switch os.Getenv("V2_CALLBACK_CONNECTED_V2") {
	case "", "false":
		return "v2_voice.callback_service_reconcile", nil
	case "true":
		return "v2_voice.connected_reconcile_v2", nil
	default:
		return "", unavailable
	}
}

func openDB(dsn, dbca string) (*sql.DB, error) {
	reconcile, err := reconciliation()
	if err != nil {
		return nil, err
	}
	if !dsnPattern.MatchString(dsn) {
		return nil, unavailable
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Host != dbHost || cfg.Port != 5432 || cfg.User != role || cfg.Database != "poutine_v2" || cfg.Password == strings.Repeat("0", 64) || len(cfg.Fallbacks) > 0 || cfg.TLSConfig == nil || cfg.TLSConfig.InsecureSkipVerify || cfg.TLSConfig.ServerName != dbHost || len(cfg.RuntimeParams) > 0 {
		return nil, unavailable
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(dbca)) {
		return nil, unavailable
	}
	cfg.TLSConfig.RootCAs = roots
	cfg.ConnectTimeout = time.Second
	cfg.RuntimeParams = map[string]string{"statement_timeout": "1200", "lock_timeout": "300", "synchronous_commit": "on", "application_name": "callbackservice"}
	db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		var ok bool
		err := c.QueryRow(ctx, `SELECT current_user='v2_callback_service_worker' AND session_user=current_user
 AND current_database()='poutine_v2' AND current_setting('synchronous_commit')='on'
 AND r.rolcanlogin AND NOT (r.rolsuper OR r.rolinherit OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_auth_members WHERE r.oid IN (member,roleid))
 AND has_function_privilege(current_user,'v2_voice.callback_service_poll(uuid,uuid,uuid)','EXECUTE')
 AND has_function_privilege(current_user,'v2_voice.callback_service_intent(uuid,uuid,uuid,uuid,bigint)','EXECUTE')
 AND has_function_privilege(current_user,'v2_voice.callback_service_unknown(uuid,uuid,uuid,uuid,bigint)','EXECUTE')
 AND has_function_privilege(current_user,$1::text,'EXECUTE')
 AND NOT has_function_privilege(current_user,'v2_voice.callback_service_consume(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,text,timestamptz)','EXECUTE')
 FROM pg_catalog.pg_roles r WHERE rolname=current_user`, reconcile+"(uuid,uuid)").Scan(&ok)
		if err != nil || !ok {
			return unavailable
		}
		return nil
	}))
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(5 * time.Minute)
	return db, nil
}

type database struct{ *sql.DB }

func (db database) reconcile(ctx context.Context, s scope) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	var state string
	fn, err := reconciliation()
	if err != nil {
		return "", err
	}
	err = db.QueryRowContext(ctx, "SELECT "+fn+"($1,$2)", s.tenant, s.station).Scan(&state)
	return state, err
}
func (db database) poll(ctx context.Context, s scope) (dispatch, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	d := dispatch{Tenant: s.tenant, Station: s.station, Worker: s.worker}
	rows, err := db.QueryContext(ctx, "SELECT attempt_id,epoch,station_leg,recipient_leg,switch_core,deadline,target FROM v2_voice.callback_service_poll($1,$2,$3)", s.tenant, s.station, s.worker)
	if err != nil {
		return dispatch{}, false, err
	}
	defer rows.Close()
	if !rows.Next() {
		return dispatch{}, false, rows.Err()
	}
	if err = rows.Scan(&d.Attempt, &d.Epoch, &d.StationLeg, &d.RecipientLeg, &d.SwitchCore, &d.Deadline, &d.Target); err != nil {
		return dispatch{}, false, err
	}
	if rows.Next() || rows.Err() != nil {
		return dispatch{}, false, unavailable
	}
	d.Deadline = d.Deadline.UTC()
	return d, true, nil
}
func (db database) decision(ctx context.Context, q string, d dispatch) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	var ok bool
	// Use an explicit COMMIT fence. No receiver call may start on RETURNING alone.
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, q, d.Tenant, d.Station, d.Worker, d.Attempt, d.Epoch).Scan(&ok)
	if err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return ok, nil
}
func (db database) intent(ctx context.Context, d dispatch) (bool, error) {
	return db.decision(ctx, "SELECT v2_voice.callback_service_intent($1,$2,$3,$4,$5)", d)
}
func (db database) unknown(ctx context.Context, d dispatch) (bool, error) {
	return db.decision(ctx, "SELECT v2_voice.callback_service_unknown($1,$2,$3,$4,$5)", d)
}
