package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voicewire"
)

var errWitness = errors.New("private station evidence unavailable")

type witnessFact struct {
	attempt, kind, leg, peer string
	seq                      int64
	at, commit               time.Time
}
type callbackWitness struct {
	core, boot string
	pending    witnessFact
	answer     int64
	guard      func(witnessFact) bool
	record     func(witnessFact) bool
}

func witnessFields(raw []byte) (map[string]string, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, e := d.Token(); e != nil || token != json.Delim('{') {
		return nil, errWitness
	}
	m := make(map[string]string)
	repeated := false
	for d.More() {
		key, e := d.Token()
		if e != nil {
			return nil, errWitness
		}
		switch key {
		case "Event-Name", "Event-Subclass", "Core-UUID", "Unique-ID", "Event-Sequence", "Event-Date-Timestamp",
			"variable_poutine_station_attempt", "variable_poutine_station_generation", "Poutine-Station-Attempt", "Poutine-Station-Generation", "Poutine-Station-Commit-UTC",
			"Caller-Context", "Call-Direction", "Answer-State", "Bridge-A-Unique-ID", "Bridge-B-Unique-ID", "Hangup-Cause",
			"variable_poutine_callback_attempt", "variable_poutine_voice_observer", "variable_answer_epoch", "variable_bridge_epoch":
			var value *string
			if d.Decode(&value) != nil || value == nil || len(*value) > 128 {
				return nil, errWitness
			}
			name := key.(string)
			if prev, seen := m[name]; seen {
				if name != "Hangup-Cause" || prev != *value || repeated {
					return nil, errWitness
				}
				repeated = true
			}
			m[name] = *value
		default:
			var discard json.RawMessage
			if d.Decode(&discard) != nil {
				return nil, errWitness
			}
		}
	}
	if token, e := d.Token(); e != nil || token != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		return nil, errWitness
	}
	return m, nil
}
func witnessNumber(s string) int64 {
	x, e := strconv.ParseInt(s, 10, 64)
	if e != nil || x <= 0 || strconv.FormatInt(x, 10) != s {
		return 0
	}
	return x
}
func (w *callbackWitness) event(m map[string]string) error {
	if m["Core-UUID"] != w.core {
		return errWitness
	}
	name := m["Event-Name"]
	if name == "HEARTBEAT" {
		return nil
	}
	attempt := m["variable_poutine_station_attempt"]
	recipient := m["variable_poutine_callback_attempt"]
	if name == "CUSTOM" {
		if m["Event-Subclass"] != "poutine::station-answer-commit" {
			return nil
		}
		if m["Poutine-Station-Generation"] != w.boot {
			return errWitness
		}
		attempt = m["Poutine-Station-Attempt"]
	} else if attempt != "" {
		if recipient != "" || m["Caller-Context"] != "voice-callback-station" || m["Call-Direction"] != "inbound" || m["variable_poutine_station_generation"] != w.boot {
			return errWitness
		}
	} else if recipient != "" {
		if m["variable_poutine_voice_observer"] != "v2-callback-recipient" {
			return nil
		}
		if m["Call-Direction"] != "outbound" {
			return errWitness
		}
		attempt = recipient
	} else {
		return nil
	}
	f := witnessFact{attempt: attempt, leg: m["Unique-ID"], seq: witnessNumber(m["Event-Sequence"])}
	stamp := witnessNumber(m["Event-Date-Timestamp"])
	if !voicewire.IsUUID(attempt) || !voicewire.IsUUID(f.leg) || attempt == f.leg || f.seq == 0 || stamp == 0 {
		return errWitness
	}
	f.at = time.UnixMicro(stamp).UTC()
	if age := time.Since(f.at); age > 5*time.Second || age < -time.Second {
		return errWitness
	}
	matches := w.pending.attempt == attempt && w.pending.leg == f.leg
	switch name {
	case "CUSTOM":
		raw := witnessNumber(m["Poutine-Station-Commit-UTC"])
		if raw == 0 || w.pending.seq != 0 {
			return errWitness
		}
		f.commit = time.UnixMicro(raw).UTC()
		w.pending = f
		return nil
	case "CHANNEL_ANSWER":
		if recipient != "" {
			return nil
		}
		if !matches || w.answer != 0 || f.seq <= w.pending.seq || m["Answer-State"] != "answered" {
			return errWitness
		}
		w.answer = f.seq
		return nil
	case "CHANNEL_PARK":
		if recipient != "" {
			return nil
		}
		if !matches || w.answer == 0 || w.answer >= f.seq || m["Answer-State"] != "answered" {
			return errWitness
		}
		f.kind, f.commit = "park", w.pending.commit
		if !w.guard(f) {
			return errWitness
		}
		w.pending, w.answer = witnessFact{}, 0
	case "CHANNEL_BRIDGE":
		a, b := m["Bridge-A-Unique-ID"], m["Bridge-B-Unique-ID"]
		if matches || a == b || !voicewire.IsUUID(a) || !voicewire.IsUUID(b) || f.leg != a && f.leg != b {
			return errWitness
		}
		f.kind, f.peer = "bridge", b
		if f.leg == b {
			f.peer = a
		}
	case "CHANNEL_HANGUP_COMPLETE":
		if matches {
			return errWitness
		}
		f.kind = "station"
		if recipient != "" {
			f.kind = "recipient"
			if (m["variable_answer_epoch"] == "" || m["variable_answer_epoch"] == "0") && (m["variable_bridge_epoch"] == "" || m["variable_bridge_epoch"] == "0") {
				switch m["Hangup-Cause"] {
				case "USER_BUSY":
					f.kind = "busy"
				case "CALL_REJECTED":
					f.kind = "declined"
				case "NO_ANSWER", "NO_USER_RESPONSE", "SUBSCRIBER_ABSENT":
					f.kind = "unanswered"
				case "SWITCH_CONGESTION", "NORMAL_TEMPORARY_FAILURE", "NETWORK_OUT_OF_ORDER", "SERVICE_UNAVAILABLE", "DESTINATION_OUT_OF_ORDER":
					f.kind = "failed"
				}
			}
		}
	default:
		return nil
	}
	if !w.record(f) {
		return errWitness
	}
	return nil
}

func runCallbackWitness(ctx context.Context) error {
	const dir = "/callback-witness/"
	read := func(file string) string {
		b, e := os.ReadFile(dir + file)
		if e != nil || len(b) > 128 {
			return ""
		}
		return strings.TrimSuffix(string(b), "\n")
	}
	for _, e := range os.Environ() {
		if strings.HasPrefix(e, "PG") {
			return errWitness
		}
	}
	tenant, station, boot := read("tenant"), read("station"), read("adapter-boot")
	password, dbpass, signer := read("esl.password"), read("db.password"), read("guard.key")
	ids := map[string]bool{}
	for _, v := range []string{tenant, station, boot} {
		if !voicewire.IsUUID(v) || ids[v] {
			return errWitness
		}
		ids[v] = true
	}
	for _, v := range []string{password, dbpass, signer} {
		if !eslValidPassword(v) || v == strings.Repeat("0", 64) || ids[v] {
			return errWitness
		}
		ids[v] = true
	}
	key, _ := hex.DecodeString(signer)
	config, e := pgx.ParseConfig("postgres://v2_callback_native_witness:" + dbpass + "@postgres.projectpoutine-v2.svc.cluster.local:5432/poutine_v2?sslmode=verify-full&sslrootcert=" + dir + "db-ca.crt&connect_timeout=2")
	if e != nil || config.TLSConfig == nil || config.TLSConfig.InsecureSkipVerify || len(config.Fallbacks) != 0 {
		return errWitness
	}
	config.RuntimeParams = map[string]string{"statement_timeout": "900", "lock_timeout": "250", "synchronous_commit": "on"}
	db := stdlib.OpenDB(*config)
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(5 * time.Minute)
	startup, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var ok bool
	if db.QueryRowContext(startup, `SELECT current_user='v2_callback_native_witness' AND session_user=current_user AND current_database()='poutine_v2'
 AND rolcanlogin AND NOT (rolsuper OR rolinherit OR rolcreaterole OR rolcreatedb OR rolbypassrls OR rolreplication)
 AND NOT EXISTS(SELECT FROM pg_auth_members m WHERE r.oid IN (m.member,m.roleid))
 AND has_function_privilege(current_user,'v2_voice.observe_private_station(uuid,uuid,uuid,uuid,uuid,text,uuid,uuid,bigint,timestamptz,timestamptz)','EXECUTE')
 FROM pg_roles r WHERE rolname=current_user`).Scan(&ok) != nil || !ok {
		return errWitness
	}
	w := callbackWitness{boot: boot}
	w.guard = func(f witnessFact) bool {
		sub, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		var runtime, digest string
		if db.QueryRowContext(sub, "SELECT runtime,digest FROM v2_voice.private_station_guard($1,$2,$3,$4,$5)", tenant, station, f.attempt, boot, w.core).Scan(&runtime, &digest) != nil || !voicewire.IsUUID(runtime) || !eslValidPassword(digest) {
			return false
		}
		args := strings.Join([]string{"status", w.core, runtime, boot, f.attempt, digest, "0", "-"}, " ")
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte("station-v2 " + args))
		confirmed := false
		_ = withSwitchControlUntil(sub, password, time.Now().Add(time.Second), func(_ context.Context, c net.Conn, b *bufio.Reader) error {
			out, e := boundedESLAPI(c, b, "poutine_station_guard "+args+" "+hex.EncodeToString(mac.Sum(nil)))
			confirmed = e == nil && out == "+OK station-status committed "+f.leg+" "+strconv.FormatInt(f.commit.UnixMicro(), 10)
			return nil
		})
		return confirmed
	}
	w.record = func(f witnessFact) bool {
		sub, stop := context.WithTimeout(ctx, time.Second)
		defer stop()
		var stored bool
		return db.QueryRowContext(sub, "SELECT v2_voice.observe_private_station($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)", tenant, station, f.attempt, boot, w.core, f.kind, f.leg, sql.NullString{String: f.peer, Valid: f.peer != ""}, f.seq, f.at, sql.NullTime{Time: f.commit, Valid: !f.commit.IsZero()}).Scan(&stored) == nil && stored
	}
	return w.watch(ctx, password)
}

func (w *callbackWitness) watch(ctx context.Context, password string) error {
	c, e := (&net.Dialer{Timeout: eslSetupTimeout}).DialContext(ctx, "tcp4", eslAddress)
	if e != nil {
		return errWitness
	}
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	if c.SetDeadline(time.Now().Add(eslSetupTimeout)) != nil {
		return errWitness
	}
	b := bufio.NewReaderSize(c, eslMaxLine)
	first, e := readESLFrame(b)
	if e != nil || first.contentType != "auth/request" || len(first.body) != 0 || eslCommand(c, b, "auth "+password+"\n\n") != nil {
		return errWitness
	}
	// Resolve the boot identity on this authenticated socket before subscribing.
	// The SQL witness still requires this exact core on the commissioned claim.
	core, err := boundedESLAPI(c, b, "global_getvar core_uuid")
	if err != nil || !voicewire.IsUUID(core) || core == w.boot {
		return errWitness
	}
	w.core = core
	if eslCommand(c, b, "event json HEARTBEAT CHANNEL_ANSWER CHANNEL_PARK CHANNEL_BRIDGE CHANNEL_HANGUP_COMPLETE CUSTOM poutine::station-answer-commit\n\n") != nil {
		return errWitness
	}
	for ctx.Err() == nil {
		if c.SetReadDeadline(time.Now().Add(eslReadTimeout)) != nil {
			return errWitness
		}
		frame, e := readESLFrame(b)
		if e != nil || frame.contentType != "text/event-json" {
			return errWitness
		}
		m, e := witnessFields(frame.body)
		if e != nil || w.event(m) != nil {
			return errWitness
		}
	}
	return nil
}
