package main

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	native "projectpoutinev2/internal/callbacknative"
	"projectpoutinev2/internal/voicewire"
)

// callback-native is a separate container in the switch pod. Only its own
// credentials, never the worker login, are mounted in this container.
func runCallbackNative(ctx context.Context) error {
	const dir = "/callback-native/"
	invalid := errors.New("private callback receiver configuration is invalid")
	switch os.Getenv("V2_CALLBACK_CONNECTED_V2") {
	case "", "true", "false":
	default:
		return invalid
	}
	for _, v := range os.Environ() {
		if strings.HasPrefix(v, "PG") {
			return invalid
		}
	}
	read := func(name string) string {
		info, err := os.Stat(dir + name)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0137 != 0 || info.Size() > 16384 {
			return ""
		}
		b, e := os.ReadFile(dir + name)
		if e != nil || len(b) > 16384 {
			return ""
		}
		return strings.TrimSuffix(string(b), "\n")
	}
	scope := native.Scope{Tenant: read("tenant"), Station: read("station"), Target: read("target")}
	pin, e := hex.DecodeString(read("client.sha256"))
	if e != nil || len(pin) != 32 {
		return invalid
	}
	copy(scope.ClientPin[:], pin)
	password, dbpass, boot := read("esl.password"), read("db.password"), read("adapter-boot")
	if !scope.Valid() || !eslValidPassword(password) || !eslValidPassword(dbpass) || !voicewire.IsUUID(boot) ||
		password == dbpass || dbpass == strings.Repeat("0", 64) || password == strings.Repeat("0", 64) || read("tls.key") == "" {
		return invalid
	}
	cert, e := tls.LoadX509KeyPair(dir+"tls.crt", dir+"tls.key")
	roots := x509.NewCertPool()
	if e != nil || !roots.AppendCertsFromPEM([]byte(read("client-ca.crt"))) {
		return invalid
	}
	leaf, e := x509.ParseCertificate(cert.Certificate[0])
	if e != nil || leaf.IsCA || len(leaf.DNSNames) != 1 || leaf.DNSNames[0] != native.ServerName ||
		len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth || time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) {
		return invalid
	}
	config, e := pgx.ParseConfig("postgres://v2_callback_service_receiver:" + dbpass + "@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=verify-full&sslrootcert=" + dir + "db-ca.crt&connect_timeout=2")
	if e != nil || config.TLSConfig == nil || config.TLSConfig.InsecureSkipVerify || len(config.Fallbacks) > 0 || config.TLSConfig.ServerName != "postgres.projectpoutine-v2.svc.cluster.local" {
		return invalid
	}
	config.RuntimeParams = map[string]string{"synchronous_commit": "on", "statement_timeout": "700", "lock_timeout": "300", "application_name": "callback-native"}
	db := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		var ok bool
		err := c.QueryRow(ctx, `SELECT current_user='v2_callback_service_receiver' AND current_user=session_user
		AND current_database()='poutine_v2' AND current_setting('synchronous_commit')='on'
		AND r.rolcanlogin AND NOT (r.rolsuper OR r.rolinherit OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
		AND NOT EXISTS(SELECT FROM pg_catalog.pg_auth_members WHERE r.oid IN (member,roleid))
		AND has_function_privilege(current_user,'v2_voice.callback_service_consume(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,text,timestamptz)','EXECUTE')
		AND has_function_privilege(current_user,'v2_voice.callback_service_authorized(uuid,uuid,uuid,uuid,bigint)','EXECUTE')
		AND has_function_privilege(current_user,'v2_voice.report_sip_result(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,text)','EXECUTE')
 AND NOT has_function_privilege(current_user,'v2_voice.callback_service_poll(uuid,uuid,uuid)','EXECUTE')
		FROM pg_catalog.pg_roles r WHERE rolname=current_user`).Scan(&ok)
		if err != nil || !ok {
			return invalid
		}
		return nil
	}))
	defer db.Close()
	db.SetMaxOpenConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)
	startup, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	if db.PingContext(startup) != nil {
		return errors.New("private callback receiver database unavailable")
	}
	if privateConnectedV2() {
		var ready bool
		if db.QueryRowContext(startup, `SELECT has_function_privilege(current_user,'v2_voice.connected_custody_v2(uuid,uuid,uuid,uuid,bigint,uuid,uuid,uuid,uuid)','EXECUTE')`).Scan(&ready) != nil || !ready {
			return invalid
		}
	}
	signer := read("guard.key")
	key, err := hex.DecodeString(signer)
	if err != nil || len(key) != 32 || signer == password || signer == dbpass || signer == strings.Repeat("0", 64) {
		return invalid
	}
	handle := native.Handler(scope, func(request context.Context, d native.Dispatch) bool {
		return serveNativeAttempt(ctx, request, db, password, boot, d, key)
	})
	server := http.Server{Addr: ":9443", Handler: handle, ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 32 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096, ErrorLog: log.New(io.Discard, "", 0),
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, SessionTicketsDisabled: true,
			VerifyConnection: func(cs tls.ConnectionState) error {
				if !scope.Verify(cs) || !time.Now().Before(leaf.NotAfter) {
					return invalid
				}
				return nil
			}}}
	server.SetKeepAlivesEnabled(false)
	stop := context.AfterFunc(ctx, func() { _ = server.Close() })
	defer stop()
	control, cancelControl := context.WithCancel(ctx)
	defer cancelControl()
	go servePrivateEnd(control, db, password, scope, boot)
	if e = server.ListenAndServeTLS("", ""); e != nil && !errors.Is(e, http.ErrServerClosed) {
		return errors.New("private callback receiver stopped")
	}
	return nil
}

func privateConnectedV2() bool { return os.Getenv("V2_CALLBACK_CONNECTED_V2") == "true" }

// The switch's absolute hangup is a last resort. The signed join, originate,
// bridge and browser-ready deadlines are unchanged. The relay stops earlier
// unless this exact bridge has a current independent database witness.
func privateDialogCutoff(d native.Dispatch) time.Time {
	if privateConnectedV2() {
		return d.Deadline.Add(15 * time.Minute)
	}
	return d.Deadline
}
func serveNativeAttempt(lifetime, ctx context.Context, db *sql.DB, password, boot string, d native.Dispatch, key []byte) bool {
	confirmed := false
	_ = withSwitchControlUntil(ctx, password, d.Deadline, func(ctx context.Context, c net.Conn, b *bufio.Reader) error {
		authorize := func(consume bool) bool {
			sub, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
			defer cancel()
			args := []any{d.Tenant, d.Station, d.Worker, d.Attempt, d.Epoch}
			query := "SELECT v2_voice.callback_service_authorized($1,$2,$3,$4,$5)"
			if consume {
				query = "SELECT v2_voice.callback_service_consume($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)"
				args = append(args, d.StationLeg, d.RecipientLeg, d.SwitchCore, d.Target, d.Deadline)
			}
			var ok bool
			return db.QueryRowContext(sub, query, args...).Scan(&ok) == nil && ok
		}
		api := func(cmd string) (string, error) { return boundedESLAPI(c, b, cmd) }
		var shutdown context.CancelFunc
		var committed chan struct{}
		var proof func(context.Context) (time.Time, error)
		if privateConnectedV2() {
			committed = make(chan struct{})
			proof = func(check context.Context) (time.Time, error) {
				var until time.Time
				err := db.QueryRowContext(check, `SELECT connected_until FROM v2_voice.connected_custody_v2($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
					d.Tenant, d.Station, d.Worker, d.Attempt, d.Epoch, d.SwitchCore, boot, d.StationLeg, d.RecipientLeg).Scan(&until)
				if errors.Is(err, sql.ErrNoRows) {
					return time.Time{}, nil
				}
				return until, err
			}
		}
		join := func() bool {
			var runtime, digest string
			var until time.Time
			if db.QueryRowContext(ctx, "SELECT runtime,digest,ready_until FROM v2_voice.private_station_guard($1,$2,$3,$4,$5)", d.Tenant, d.Station, d.Attempt, boot, d.SwitchCore).Scan(&runtime, &digest, &until) != nil || time.Until(until) < time.Second || !voicewire.IsUUID(runtime) || !eslValidPassword(digest) {
				return false
			}
			args := fmt.Sprintf("join-bridge %s %s %s %s %s %d %s", d.SwitchCore, runtime, boot, d.Attempt, digest, d.Deadline.UnixMicro(), d.RecipientLeg)
			mac := hmac.New(sha256.New, key)
			mac.Write([]byte("station-v2 " + args))
			if out, e := api("poutine_station_guard " + args + " " + hex.EncodeToString(mac.Sum(nil))); e != nil || out != "+OK station-ok" {
				return false
			}
			admit := func(cmd string) bool {
				admitted := false
				_ = withSwitchControlUntil(ctx, password, d.Deadline, func(_ context.Context, other net.Conn, reader *bufio.Reader) error {
					reply, e := boundedESLAPI(other, reader, cmd)
					admitted = e == nil && reply == "+OK recipient-admitted" && authorize(false)
					return nil
				})
				return admitted
			}
			end := func() {
				limit := privateDialogCutoff(d)
				if short := time.Now().Add(2 * time.Second); short.Before(limit) {
					limit = short
				}
				_ = withSwitchControlUntil(lifetime, password, limit, func(_ context.Context, other net.Conn, reader *bufio.Reader) error {
					control := func(cmd string) string {
						v, e := boundedESLAPI(other, reader, cmd)
						if e != nil {
							return ""
						}
						return v
					}
					if control("global_getvar core_uuid") == d.SwitchCore && control("uuid_getvar "+d.RecipientLeg+" poutine_callback_attempt") == d.Attempt && control("uuid_getvar "+d.RecipientLeg+" poutine_voice_observer") == "v2-callback-recipient" {
						control("uuid_kill " + d.RecipientLeg + " NORMAL_CLEARING")
					}
					return nil
				})
			}
			var e error
			setup, expire := context.WithDeadline(ctx, until.Add(-350*time.Millisecond))
			report := func(outcome string) bool {
				proof, cancel := context.WithTimeout(setup, 500*time.Millisecond)
				defer cancel()
				var ok bool
				return db.QueryRowContext(proof, "SELECT v2_voice.report_sip_result($1,$2,$3,$4,$5,$6,$7,$8,$9)", d.Tenant, d.Station, d.Worker, d.Attempt, d.Epoch, d.SwitchCore, d.StationLeg, d.RecipientLeg, outcome).Scan(&ok) == nil && ok
			}
			shutdown, e = startPrivateRecipient(lifetime, setup, d, admit, report, end, committed, proof)
			if e != nil {
				expire()
			} else {
				stop := shutdown
				shutdown = func() { expire(); stop() }
				context.AfterFunc(ctx, expire)
			}
			return e == nil
		}
		confirmed = dispatchPrivate(ctx, d, boot, authorize, api, join)
		if confirmed && committed != nil {
			close(committed)
		}
		if !confirmed && shutdown != nil {
			shutdown()
		}
		return nil
	})
	return confirmed
}

// No retry after consume. An interrupted command remains fenced in PostgreSQL.
// Only independent terminal witnesses can release the station and capacity.
func dispatchPrivate(ctx context.Context, d native.Dispatch, boot string, authorize func(bool) bool, api func(string) (string, error), join func() bool) bool {
	live := func() bool { return ctx.Err() == nil && time.Now().Before(d.Deadline) }
	matches := func(command, want string) bool {
		if !live() {
			return false
		}
		result, err := api(command)
		return err == nil && result == want
	}
	get := func(leg, name, value string) bool { return matches("uuid_getvar "+leg+" "+name, value) }
	parked := func() bool {
		return matches("global_getvar core_uuid", d.SwitchCore) &&
			get(d.StationLeg, "poutine_station_attempt", d.Attempt) && get(d.StationLeg, "poutine_station_generation", boot) &&
			get(d.StationLeg, "current_application", "park") && get(d.StationLeg, "bridge_uuid", "_undef_")
	}
	if !native.ValidTarget(d.Target) || !voicewire.IsUUID(boot) || !parked() || !matches("uuid_exists "+d.RecipientLeg, "false") || !authorize(true) || !live() {
		return false
	}
	seconds := min(15, int(time.Until(d.Deadline)/time.Second)-2)
	if seconds < 1 || !join() {
		return false
	}
	// The switch can only send this leg to the kernel-timestamped loopback
	// recipient. No SIP target or caller field is interpolated into ESL.
	cmd := fmt.Sprintf("originate {origination_uuid=%s,sip_invite_call_id=%s,sip_h_X-Poutine-Callback-Attempt=%s,poutine_callback_attempt=%s,poutine_voice_observer=v2-callback-recipient,ignore_early_media=true,originate_timeout=%d,leg_timeout=%d,hangup_after_bridge=true,absolute_codec_string=PCMU,poutine_callback_cutoff=%d}sofia/voice-callback-guard/sip:recipient@127.0.0.1:5078 7006 XML voice-callback-qualification", d.RecipientLeg, d.RecipientLeg, d.Attempt, d.Attempt, seconds, seconds, privateDialogCutoff(d).Unix())
	if !matches(cmd, "+OK "+d.RecipientLeg) {
		return false
	}
	for live() && !get(d.RecipientLeg, "current_application", "park") {
		time.Sleep(20 * time.Millisecond)
	}
	if !parked() || !get(d.RecipientLeg, "poutine_callback_attempt", d.Attempt) || !get(d.RecipientLeg, "poutine_voice_observer", "v2-callback-recipient") || !get(d.RecipientLeg, "bridge_uuid", "_undef_") || !authorize(false) || !matches("poutine_callback_guard bridge "+d.Attempt+" ready", "+OK bridge-queued") {
		return false
	}
	for live() {
		if matches("poutine_callback_guard status "+d.Attempt, "+OK bridge-committed") && get(d.StationLeg, "bridge_uuid", d.RecipientLeg) && get(d.RecipientLeg, "bridge_uuid", d.StationLeg) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(50 * time.Millisecond):
		}
	}
	return false
}
