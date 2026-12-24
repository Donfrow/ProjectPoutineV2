package voice

import (
	"context"
	"database/sql"
	"errors"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const monitorSource = ` FROM v2_voice.media_attempts m
 JOIN v2_voice.calls c ON c.tenant_id=m.tenant_id AND c.id=m.call_id AND c.visit=m.visit
 JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding AND b.enabled AND b.media_enabled
 JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=b.generation AND o.id=c.observation AND o.retired_at IS NULL
 JOIN v2_voice.monitor_grants g ON g.tenant_id=m.tenant_id AND g.queue_id=m.queue_id
 JOIN v2_identity.users u ON u.tenant_id=g.tenant_id AND u.id=g.supervisor_id AND u.active AND u.role='supervisor'
 JOIN v2_routing.queue_members q ON q.tenant_id=m.tenant_id AND q.queue_id=m.queue_id AND q.agent_id=m.agent_id
 LEFT JOIN v2_voice.transfers t ON t.tenant_id=c.tenant_id AND t.call_id=c.id AND t.target_id=c.interaction_id `
const monitorLive = ` c.state='bridged' AND c.media_deadline>clock_timestamp() AND m.finished_at IS NULL
 AND m.confirmed_at IS NOT NULL AND NOT m.held AND m.end_request_id IS NULL
 AND NOT EXISTS(SELECT FROM v2_voice.transfers x WHERE x.tenant_id=c.tenant_id AND x.call_id=c.id AND x.finished_at IS NULL) `

type MonitorChoice struct {
	Agent   string `json:"agent"`
	Attempt string `json:"attempt"`
	Mode    string `json:"mode"`
}

// The queue scope foreign key is authoritative. Removing a queue also
// invalidates its grants, and restoring it cannot resume a prior session.
func (s *Store) MediaGrant(ctx context.Context, tenant, admin, user, queue, mode string, allow bool) error {
	_, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (struct{}, error) {
		var result sql.Result
		var err error
		switch mode {
		case "survey":
			result, err = tx.ExecContext(ctx, `UPDATE v2_voice.bindings SET survey_reviewer=CASE WHEN $4 THEN $2::uuid END
 WHERE tenant_id=$1 AND queue_id=$3 AND enabled AND media_enabled
 AND ((NOT $4 AND survey_reviewer=$2) OR ($4 AND EXISTS(SELECT FROM v2_identity.users WHERE tenant_id=$1 AND id=$2 AND active AND role='quality')))`, tenant, user, queue, allow)
		case "listen", "coach", "barge":
			if allow {
				result, err = tx.ExecContext(ctx, `INSERT INTO v2_voice.monitor_grants(tenant_id,supervisor_id,queue_id,mode)
 SELECT tenant_id,id,$3,$4 FROM v2_identity.users WHERE tenant_id=$1 AND id=$2 AND active AND role='supervisor'
 ON CONFLICT DO NOTHING`, tenant, user, queue, mode)
			} else {
				result, err = tx.ExecContext(ctx, "DELETE FROM v2_voice.monitor_grants WHERE tenant_id=$1 AND supervisor_id=$2 AND queue_id=$3 AND mode=$4", tenant, user, queue, mode)
			}
		default:
			return struct{}{}, routing.ErrConflict
		}
		if err != nil {
			return struct{}{}, routing.ErrConflict
		}
		if n, e := result.RowsAffected(); e != nil || n != 1 {
			return struct{}{}, routing.ErrConflict
		}
		action := "revoke"
		if allow {
			action = "grant"
		}
		return struct{}{}, logRecording(ctx, tx, tenant, admin, user, action+":"+mode+":"+queue)
	})
	return err
}

func (s *Store) MonitorChoices(ctx context.Context, tenant, user string) ([]MonitorChoice, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]MonitorChoice, error) {
		rows, err := tx.QueryContext(ctx, "SELECT m.agent_id,m.id,g.mode"+monitorSource+" WHERE m.tenant_id=$1 AND g.supervisor_id=$2 AND "+monitorLive+" ORDER BY g.mode", tenant, user)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []MonitorChoice
		for rows.Next() {
			var v MonitorChoice
			if err := rows.Scan(&v.Agent, &v.Attempt, &v.Mode); err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	})
}

func (s *Store) Monitor(ctx context.Context, tenant, user, attempt, mode, digest string, session [32]byte) error {
	_, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (struct{}, error) {
		if mode == "stop" {
			_, err := tx.ExecContext(ctx, `UPDATE v2_voice.monitor_audit SET stopped_at=clock_timestamp() WHERE tenant_id=$1 AND supervisor_id=$2 AND attempt=$3 AND stopped_at IS NULL`, tenant, user, attempt)
			return struct{}{}, err
		}
		var id string
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_voice.monitor_audit(tenant_id,supervisor_id,queue_id,attempt,grant_id,mode,digest)
 SELECT m.tenant_id,g.supervisor_id,g.queue_id,m.id,g.id,g.mode,$5`+monitorSource+`
 WHERE m.tenant_id=$1 AND g.supervisor_id=$2 AND m.id=$3 AND g.mode=$4 AND `+monitorLive+`
 AND NOT EXISTS(SELECT FROM v2_voice.monitor_audit a WHERE a.tenant_id=m.tenant_id AND a.attempt=m.id AND a.requested_at>clock_timestamp()-interval '15 seconds' AND a.stopped_at IS NULL)
 RETURNING id`, tenant, user, attempt, mode, digest).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return struct{}{}, routing.ErrConflict
		}
		if err != nil {
			return struct{}{}, err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO v2_voice.monitor_sessions VALUES ($1,$2,$3)", tenant, id, session[:])
		return struct{}{}, err
	})
	return err
}

func receiveMonitorStation(ctx context.Context, tx *sql.Tx, b binding, e voicewire.Event) (bool, error) {
	var enabled bool
	if err := tx.QueryRowContext(ctx, "SELECT to_regclass('v2_voice.monitor_audit') IS NOT NULL").Scan(&enabled); err != nil || !enabled {
		return false, err
	}
	end := e
	end.Kind = "station_end"
	end.TokenDigest = ""
	r, err := tx.ExecContext(ctx, `UPDATE v2_voice.monitor_audit a SET station=$5 FROM v2_voice.media_attempts m
 JOIN v2_voice.calls c ON c.tenant_id=m.tenant_id AND c.id=m.call_id
 WHERE a.tenant_id=$1 AND a.attempt=m.id AND m.tenant_id=a.tenant_id AND c.binding=$2 AND c.observation=$3 AND c.core_uuid=$4
 AND a.station IS NULL AND a.digest=$6 AND a.stopped_at IS NULL AND a.requested_at BETWEEN clock_timestamp()-interval '8 seconds' AND $7::timestamptz
 AND NOT EXISTS(SELECT FROM v2_voice.receipts WHERE tenant_id=$1 AND binding=$2 AND event_id=$8)`, b.tenant, b.id, e.Observation, e.Core, e.Leg, e.TokenDigest, e.At, end.ID())
	if err != nil {
		return false, err
	}
	n, err := r.RowsAffected()
	return n == 1, err
}

func (s *Store) MonitorClaim(ctx context.Context, q voicewire.Claim) (voicewire.MonitorCommand, error) {
	b, err := s.resolveBinding(ctx, q.Binding)
	if err != nil {
		return voicewire.MonitorCommand{}, err
	}
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (voicewire.MonitorCommand, error) {
		var v voicewire.MonitorCommand
		var id string
		err := tx.QueryRowContext(ctx, `SELECT a.id,m.id,c.caller_leg,m.station_leg,c.media_deadline,coalesce(t.request_id::text,''),a.station,a.mode,
 least(c.media_deadline,a.requested_at+interval '15 seconds',clock_timestamp()+interval '1 second'),a.claimed_at IS NULL`+monitorSource+`
 JOIN v2_voice.monitor_audit a ON a.tenant_id=m.tenant_id AND a.attempt=m.id AND a.grant_id=g.id
 AND a.mode=g.mode AND a.queue_id=g.queue_id AND a.supervisor_id=g.supervisor_id
 JOIN v2_voice.monitor_sessions l ON l.tenant_id=a.tenant_id AND l.id=a.id
 AND v2_voice.monitor_session_live(l.tenant_id,a.supervisor_id,l.token_hash)
 WHERE m.tenant_id=$1 AND c.binding=$2 AND c.observation=$3 AND c.core_uuid=$4 AND `+monitorLive+`
 AND a.station IS NOT NULL AND a.stopped_at IS NULL AND a.requested_at>clock_timestamp()-interval '15 seconds'
 ORDER BY a.requested_at DESC LIMIT 1 FOR UPDATE OF a`, b.tenant, q.Binding, q.Observation, q.Core).Scan(&id, &v.Attempt, &v.Caller, &v.Station, &v.NativeDeadline, &v.Transfer, &v.Observer, &v.Mode, &v.Deadline, &v.Start)
		if errors.Is(err, sql.ErrNoRows) {
			return voicewire.MonitorCommand{}, nil
		}
		v.Core = q.Core
		v.Observation = q.Observation
		if err == nil && v.Start {
			_, err = tx.ExecContext(ctx, "UPDATE v2_voice.monitor_audit SET claimed_at=clock_timestamp() WHERE tenant_id=$1 AND id=$2", b.tenant, id)
		}
		return v, err
	})
}
