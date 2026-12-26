package voice

import (
	"context"
	"database/sql"
	"time"

	"projectpoutinev2/internal/routing"
	vm "projectpoutinev2/internal/voicemailreturn"
	"projectpoutinev2/internal/voicewire"
)

// ReturnVoicemail never accepts a dial address. The original call UUID is
// the immutable recipient identity in this loopback-only installation.
func (s *Store) ReturnVoicemail(ctx context.Context, tenant, agent, id string, revision int64, fingerprint []byte, digest string) (string, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (string, error) {
		if digest != "" {
			_, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.voicemail_returns(tenant_id,asset,binding,observation,agent,revision,fingerprint,station_digest,state)
 SELECT a.tenant_id,a.id,b.generation,o.id,$2,$4,$5,$6,'requested' FROM v2_voice.voicemail_assets a
 JOIN v2_routing.interactions i ON i.tenant_id=a.tenant_id AND i.id=a.interaction_id
 JOIN v2_voice.bindings b ON b.tenant_id=a.tenant_id AND b.generation=a.binding AND b.enabled AND b.media_enabled
 JOIN v2_voice.observations o ON o.tenant_id=b.tenant_id AND o.binding=b.generation AND o.retired_at IS NULL
 WHERE a.tenant_id=$1 AND i.assigned_agent_id=$2 AND i.id=$3 AND i.revision=$4 AND i.state='active' AND i.work_kind='voicemail'
 AND a.queue_id=i.queue_id AND a.sealed IS NOT NULL AND a.expires_at>clock_timestamp()+interval '10 seconds'
 AND v2_identity.lock_agent_session($1,$2,$5)
 FOR SHARE OF i,a,b,o
 ON CONFLICT DO NOTHING`, tenant, agent, id, revision, fingerprint, digest)
			if err != nil {
				return "", err
			}
		}
		var state string
		err := tx.QueryRowContext(ctx, `SELECT CASE WHEN r.state IN ('requested','dialing','waiting','joining') AND r.deadline<=clock_timestamp() THEN 'unknown' ELSE r.state END
 FROM v2_voice.voicemail_returns r JOIN v2_voice.voicemail_assets a ON a.tenant_id=r.tenant_id AND a.id=r.asset
 JOIN v2_routing.interactions i ON i.tenant_id=a.tenant_id AND i.id=a.interaction_id
 WHERE r.tenant_id=$1 AND i.assigned_agent_id=$2 AND i.id=$3 AND r.agent=$2 AND r.fingerprint=$4 AND i.state='active'
 AND i.revision=r.revision AND a.sealed IS NOT NULL AND a.expires_at>clock_timestamp()
 AND (($5='' AND $6::bigint=0) OR (r.station_digest=$5 AND r.revision=$6))
 AND v2_identity.lock_agent_session(r.tenant_id,r.agent,r.fingerprint)`, tenant, agent, id, fingerprint, digest, revision).Scan(&state)
		if err == sql.ErrNoRows {
			return "", routing.ErrNotFound
		}
		return state, err
	})
}

func receiveReturnStation(ctx context.Context, tx *sql.Tx, b binding, e voicewire.Event, deadline time.Time) (bool, error) {
	result, err := tx.ExecContext(ctx, `UPDATE v2_voice.voicemail_returns SET station=$4,deadline=least(deadline,$6)
 WHERE tenant_id=$1 AND binding=$2 AND observation=$3 AND station_digest=$5 AND state='waiting'
 AND station IS NULL AND recipient_leg<>$4 AND deadline>clock_timestamp() AND requested_at<=$7
 AND v2_identity.lock_agent_session(tenant_id,agent,fingerprint)`, b.tenant, b.id, e.Observation, e.Leg, e.TokenDigest, deadline, e.At)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) ReturnExchange(ctx context.Context, e vm.Exchange) (vm.Permit, error) {
	if !e.Valid() {
		return vm.Permit{}, routing.ErrConflict
	}
	b, err := s.resolveBinding(ctx, e.Binding)
	if err != nil {
		return vm.Permit{}, err
	}
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (vm.Permit, error) {
		var p vm.Permit
		err := tx.QueryRowContext(ctx, `SELECT r.attempt,a.call_id,r.recipient_leg,coalesce(r.station::text,''),r.state,r.deadline
 FROM v2_voice.voicemail_returns r JOIN v2_voice.voicemail_assets a ON a.tenant_id=r.tenant_id AND a.id=r.asset
 JOIN v2_routing.interactions i ON i.tenant_id=a.tenant_id AND i.id=a.interaction_id
 JOIN v2_voice.bindings b ON b.generation=r.binding AND b.tenant_id=r.tenant_id
 JOIN v2_voice.observations o ON o.tenant_id=r.tenant_id AND o.binding=r.binding AND o.id=r.observation
 WHERE r.tenant_id=$1 AND r.binding=$2 AND r.observation=$3 AND o.retired_at IS NULL AND b.enabled AND b.media_enabled
 AND (($4='' AND r.state='requested') OR (r.attempt::text=$4 AND r.recipient_leg::text=$5))
 AND ($6 IN ('unknown','drained','no_answer') OR (r.deadline>clock_timestamp() AND a.sealed IS NOT NULL AND a.expires_at>clock_timestamp()
 AND i.state='active' AND i.assigned_agent_id=r.agent AND i.revision=r.revision AND v2_identity.lock_agent_session(r.tenant_id,r.agent,r.fingerprint)))
 ORDER BY r.requested_at,r.attempt LIMIT 1 FOR UPDATE OF r FOR SHARE OF i,a,b,o`, b.tenant, b.id, e.Observation, e.Attempt, e.RecipientLeg, e.Result).Scan(&p.Attempt, &p.Recipient, &p.RecipientLeg, &p.Station, &p.State, &p.Deadline)
		if err == sql.ErrNoRows {
			return vm.Permit{}, nil
		}
		if err != nil {
			return vm.Permit{}, err
		}
		// VOX-5. A lock wait can outlive the permit, session or archive.
		// Only terminal evidence may settle an attempt after authority expires.
		if e.Result != "unknown" && e.Result != "drained" && e.Result != "no_answer" {
			var current bool
			if err := tx.QueryRowContext(ctx, `SELECT r.deadline>clock_timestamp() AND a.expires_at>clock_timestamp()
 AND v2_identity.lock_agent_session(r.tenant_id,r.agent,r.fingerprint)
 FROM v2_voice.voicemail_returns r JOIN v2_voice.voicemail_assets a ON (a.tenant_id,a.id)=(r.tenant_id,r.asset)
 WHERE r.tenant_id=$1 AND r.attempt=$2`, b.tenant, p.Attempt).Scan(&current); err != nil || !current {
				return vm.Permit{}, err
			}
		}
		seconds := 0
		switch {
		case e.Result == "" && p.State == "requested":
			p.State = "dialing"
			seconds = 4
		case e.Result == "waiting" && p.State == "dialing":
			p.State = "waiting"
			seconds = 5
		case e.Result == "poll" && p.State == "waiting":
			if p.Station == "" {
				return p, nil
			}
			p.State = "joining"
		case e.Result == "connected" && p.State == "joining" && e.Station == p.Station:
			p.State = "connected"
		case e.Result == "no_answer" && p.State == "dialing":
			p.State = "no_answer"
		case e.Result == "unknown" && (e.Station == "" || e.Station == p.Station) && (p.State == "dialing" || p.State == "waiting" || p.State == "joining"):
			p.State = "unknown"
		case e.Result == "drained" && p.State == "unknown" && e.Station == p.Station:
			p.State = "drained"
		default:
			return vm.Permit{}, routing.ErrConflict
		}
		err = tx.QueryRowContext(ctx, `UPDATE v2_voice.voicemail_returns SET state=$3,deadline=CASE WHEN $4::int>0 THEN clock_timestamp()+$4::int*interval '1 second' ELSE deadline END
 WHERE tenant_id=$1 AND attempt=$2 RETURNING deadline`, b.tenant, p.Attempt, p.State, seconds).Scan(&p.Deadline)
		return p, err
	})
}
