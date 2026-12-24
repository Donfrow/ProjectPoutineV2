package main

import (
	"bufio"
	"context"
	"database/sql"
	"net"
	"time"

	"projectpoutinev2/internal/callbacknative"
	"projectpoutinev2/internal/voicewire"
)

type privateEnd struct {
	attempt, station, recipient, core string
	deadline                          time.Time
}

// Claim once. A failed control connection never licenses a retry against a
// different leg. Only the independent witness can project terminal state.
func servePrivateEnd(ctx context.Context, db *sql.DB, password string, scope callbacknative.Scope, boot string) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		sub, cancel := context.WithTimeout(ctx, time.Second)
		var d privateEnd
		tx, e := db.BeginTx(sub, nil)
		if e == nil {
			e = tx.QueryRowContext(sub, "SELECT attempt,station,recipient,core,deadline FROM v2_voice.claim_private_end($1,$2,$3)", scope.Tenant, scope.Station, boot).Scan(&d.attempt, &d.station, &d.recipient, &d.core, &d.deadline)
			if e == nil {
				e = tx.Commit()
			} else {
				_ = tx.Rollback()
			}
		}
		cancel()
		if e != nil || time.Until(d.deadline) <= 0 || time.Until(d.deadline) > 15*time.Second {
			continue
		}
		_ = withSwitchControlUntil(ctx, password, d.deadline, func(ctx context.Context, c net.Conn, b *bufio.Reader) error {
			d.execute(ctx, boot, func(cmd string) (string, error) { return boundedESLAPI(c, b, cmd) })
			return nil
		})
	}
}
func (d privateEnd) execute(ctx context.Context, boot string, api func(string) (string, error)) {
	seen := map[string]bool{}
	for _, v := range []string{d.attempt, d.station, d.recipient, d.core, boot} {
		if !voicewire.IsUUID(v) || seen[v] {
			return
		}
		seen[v] = true
	}
	matches := func(cmd, want string) bool {
		if ctx.Err() != nil || !time.Now().Before(d.deadline) {
			return false
		}
		result, e := api(cmd)
		return e == nil && result == want
	}
	if matches("global_getvar core_uuid", d.core) && matches("uuid_getvar "+d.station+" poutine_station_generation", boot) &&
		matches("uuid_getvar "+d.station+" poutine_station_attempt", d.attempt) && matches("uuid_getvar "+d.recipient+" poutine_callback_attempt", d.attempt) &&
		matches("uuid_getvar "+d.recipient+" poutine_voice_observer", "v2-callback-recipient") && matches("uuid_getvar "+d.recipient+" bridge_uuid", d.station) &&
		matches("uuid_getvar "+d.station+" bridge_uuid", d.recipient) && ctx.Err() == nil && time.Now().Before(d.deadline) {
		_, _ = api("uuid_kill " + d.station + " NORMAL_CLEARING")
	}
}
