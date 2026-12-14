package voice

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const voicemailQuota = 32

// ReceiveVoicemail archives and routes one positively closed native recording.
// The authenticated adapter supplies only bounded PCMU from its fixed scratch area.
func (s *Store) ReceiveVoicemail(ctx context.Context, native voicewire.VoicemailUpload) (string, error) {
	if s.voicemail == nil || !native.Valid() || native.At.After(time.Now().Add(maxClockLead)) {
		return "retired", nil
	}
	b, err := s.resolveBinding(ctx, native.Binding)
	if err != nil {
		return "", err
	}
	call := (voicewire.Event{Core: native.Core, Leg: native.Caller}).CallID()
	wav, valid := voicemailWAV(native.PCMU)
	if !valid {
		return "retired", nil
	}
	defer clear(wav)
	digest := sha256.Sum256(wav)
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (string, error) {
		return s.receiveVoicemailTx(ctx, tx, b, native, call, wav, digest)
	})
}

func (s *Store) receiveVoicemailTx(ctx context.Context, tx *sql.Tx, b binding, native voicewire.VoicemailUpload,
	call string, wav []byte, digest [sha256.Size]byte) (string, error) {
	var previous []byte
	var live, same bool
	err := tx.QueryRowContext(ctx, `SELECT digest,sealed IS NOT NULL AND expires_at>clock_timestamp(),
			call_id=$3::uuid AND binding=$4::uuid AND observation_id=$5::uuid AND recorded_at=$6::timestamptz
			FROM v2_voice.voicemail_assets WHERE tenant_id=$1 AND id=$2`, b.tenant, native.Operation, call, b.id,
		native.Observation, native.At.UTC().Truncate(time.Microsecond)).Scan(&previous, &live, &same)
	if err == nil {
		if !same || !bytes.Equal(previous, digest[:]) {
			return "conflict", nil
		}
		if live {
			return "accepted", nil
		}
		return "retired", nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	var node string
	err = tx.QueryRowContext(ctx, `SELECT e.node_id FROM v2_voice.workflow_effects e
			JOIN v2_voice.workflow_runs r ON r.tenant_id=e.tenant_id AND r.call_id=e.call_id
			JOIN v2_voice.calls c ON c.tenant_id=r.tenant_id AND c.id=r.call_id AND c.binding=r.binding
			JOIN v2_voice.workflow_bindings p ON p.tenant_id=c.tenant_id AND p.binding=c.binding
			JOIN v2_voice.bindings b ON b.tenant_id=c.tenant_id AND b.generation=c.binding
			JOIN v2_voice.observations o ON o.tenant_id=c.tenant_id AND o.binding=c.binding AND o.id=c.observation
			WHERE e.tenant_id=$1 AND c.binding=$2 AND c.id=$3 AND c.observation=$4 AND c.core_uuid=$5 AND c.caller_leg=$6
			  AND e.operation=$7 AND e.kind='voicemail' AND e.target_queue_id=p.queue_id AND e.outcome IS NULL
			  AND p.voicemail_enabled AND b.enabled AND o.retired_at IS NULL AND c.visit=1 AND c.interaction_id IS NULL
			  AND $8::timestamptz BETWEEN e.claimed_at+interval '850 milliseconds' AND e.deadline
			  AND clock_timestamp()<=e.deadline+interval '1250 milliseconds'
			  AND ((c.state='parked' AND r.status='running' AND c.switched_end_at IS NULL AND c.deadline>clock_timestamp())
			    OR (c.state='closed' AND r.status='interrupted' AND c.closed_at+interval '1250 milliseconds'>clock_timestamp()
			        AND c.switched_end_at IS NOT NULL AND $8::timestamptz<=c.switched_end_at))
			  AND (SELECT count(*) FROM v2_voice.voicemail_assets a WHERE a.tenant_id=e.tenant_id AND a.purged_at IS NULL
			    AND a.expires_at>clock_timestamp())<$9`, b.tenant, b.id, call, native.Observation, native.Core, native.Caller,
		native.Operation, native.At, voicemailQuota).Scan(&node)
	if errors.Is(err, sql.ErrNoRows) {
		return "retired", nil
	}
	if err != nil {
		return "", err
	}
	nonce := make([]byte, s.voicemail.NonceSize())
	_, _ = rand.Read(nonce)
	sealed := s.voicemail.Seal(nil, nonce, wav, voicemailAAD(b.tenant, call, native.Operation, digest[:]))
	if _, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.voicemail_assets
			(tenant_id,id,call_id,binding,queue_id,digest,nonce,sealed,recorded_at,observation_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		b.tenant, native.Operation, call, b.id, b.queue, digest[:], nonce, sealed, native.At.UTC().Truncate(time.Microsecond), native.Observation); err != nil {
		return "", err
	}
	task, err := routing.EnqueueVoicemail(ctx, tx, b.tenant, b.queue, native.Operation)
	if err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE v2_voice.voicemail_assets SET interaction_id=$3 WHERE tenant_id=$1 AND id=$2`,
		b.tenant, native.Operation, task.ID); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE v2_voice.workflow_effects SET outcome='recorded' WHERE tenant_id=$1 AND operation=$2`,
		b.tenant, native.Operation); err != nil {
		return "", err
	}
	result, err := tx.ExecContext(ctx, `UPDATE v2_voice.workflow_runs SET status='voicemail_ready',
			trace=jsonb_set(trace,ARRAY[(jsonb_array_length(trace)-1)::text,'exit'],to_jsonb('recorded'::text))
			WHERE tenant_id=$1 AND call_id=$2 AND trace->-1->>'nodeId'=$3`, b.tenant, call, node)
	if err != nil {
		return "", err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return "", errors.Join(err, routing.ErrConflict)
	}
	return "accepted", nil
}

func (s *Store) VoicemailAudio(ctx context.Context, tenant, actor, role, interaction string) ([]byte, error) {
	if s.voicemail == nil || !voicewire.IsUUID(interaction) || (role != "agent" && role != "quality") {
		return nil, routing.ErrNotFound
	}
	wav, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]byte, error) {
		var call, id string
		var digest, nonce, sealed []byte
		err := tx.QueryRowContext(ctx, `SELECT a.call_id,a.id,a.digest,a.nonce,a.sealed FROM v2_voice.voicemail_assets a
			JOIN v2_routing.interactions i ON i.tenant_id=a.tenant_id AND i.id=a.interaction_id
			JOIN v2_identity.users u ON u.tenant_id=a.tenant_id AND u.id=$2 AND u.active AND u.role=$4
			WHERE a.tenant_id=$1 AND a.interaction_id=$3 AND i.work_kind='voicemail' AND a.sealed IS NOT NULL
			  AND a.expires_at>clock_timestamp() AND ((u.role='agent' AND i.assigned_agent_id=u.id AND i.state IN ('active','wrap_up'))
			    OR (u.role='quality' AND i.state='completed' AND i.assigned_agent_id<>u.id AND EXISTS (
			      SELECT FROM v2_voice.voicemail_quality_queues q WHERE q.tenant_id=a.tenant_id AND q.queue_id=a.queue_id AND q.reviewer_id=u.id)))`,
			tenant, actor, interaction, role).Scan(&call, &id, &digest, &nonce, &sealed)
		var audio []byte
		if err == nil && len(nonce) == s.voicemail.NonceSize() {
			audio, err = s.voicemail.Open(nil, nonce, sealed, voicemailAAD(tenant, call, id, digest))
			if err != nil {
				return nil, err
			}
		} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		decision := "denied"
		if len(audio) != 0 {
			decision = "read"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.voicemail_audit (tenant_id,actor_id,interaction_id,outcome)
			VALUES ($1,$2,$3,$4)`, tenant, actor, interaction, decision); err != nil {
			clear(audio)
			return nil, err
		}
		return audio, nil
	})
	if err == nil && len(wav) == 0 {
		err = routing.ErrNotFound
	}
	return wav, err
}
