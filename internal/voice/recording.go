package voice

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"time"

	rec "projectpoutinev2/internal/recordingevidence"
	"projectpoutinev2/internal/routing"
)

type RecordingStatus struct {
	Attempt, Mode, State string
	Revision             int64
	Transferring         bool
}

func logRecording(ctx context.Context, tx *sql.Tx, t, user, id, event string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.recording_log(tenant_id,actor_id,subject_id,event) VALUES($1,$2,$3,$4)`, t, user, id, event)
	return err
}

func (s *Store) RecordingControl(ctx context.Context, t, user, id, action string, revision int64) (RecordingStatus, error) {
	return routing.InTenant(ctx, s.db, t, func(tx *sql.Tx) (RecordingStatus, error) {
		var r RecordingStatus
		var queue string
		err := tx.QueryRowContext(ctx, `SELECT m.id,coalesce(m.recording_mode,'off'),coalesce(m.recording_state,'idle'),m.recording_rev,i.queue_id,
 EXISTS (SELECT FROM v2_voice.transfers t WHERE t.tenant_id=m.tenant_id AND t.call_id=m.call_id AND t.attempt_id=m.id AND t.finished_at IS NULL)
 FROM v2_voice.media_attempts m JOIN v2_voice.calls c ON c.tenant_id=m.tenant_id AND c.id=m.call_id AND c.visit=m.visit
 JOIN v2_routing.interactions i ON i.tenant_id=c.tenant_id AND i.id=c.interaction_id
 JOIN v2_voice.bindings b ON b.generation=c.binding AND b.tenant_id=c.tenant_id
 JOIN v2_identity.users u ON u.tenant_id=m.tenant_id AND u.id=m.agent_id AND u.active AND u.role='agent'
 WHERE m.tenant_id=$1 AND m.agent_id=$2 AND i.assigned_agent_id=$2 AND i.id=$3 AND i.state='active' AND c.state='bridged'
 AND m.confirmed_at IS NOT NULL AND m.finished_at IS NULL AND m.end_request_id IS NULL AND b.enabled AND b.media_enabled
 AND c.media_deadline>clock_timestamp() FOR UPDATE OF m`, t, user, id).Scan(&r.Attempt, &r.Mode, &r.State, &r.Revision, &queue, &r.Transferring)
		if err != nil || s.voicemail == nil {
			return RecordingStatus{}, routing.ErrNotFound
		}
		if action == "status" {
			return r, nil
		}
		if r.Revision != revision || (r.Transferring && action != "revoke") {
			return RecordingStatus{}, routing.ErrNotFound
		}
		switch {
		case action == "consent" && r.Mode == "off", action == "resume" && r.Mode == "paused" && r.State == "paused":
			r.Mode = "recording"
		case action == "pause" && r.Mode == "recording" && r.State == "recording":
			r.Mode = "paused"
		case action == "revoke" && (r.Mode == "recording" || r.Mode == "paused"):
			r.Mode = "revoked"
		default:
			return RecordingStatus{}, routing.ErrNotFound
		}
		r.Revision++
		_, err = tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts SET recording_consent_at=coalesce(recording_consent_at,clock_timestamp()),
 recording_mode=$3,recording_rev=$4,recording_queue=$5,recording_interaction=$6,recording_sealed=NULL WHERE tenant_id=$1 AND id=$2`, t, r.Attempt, r.Mode, r.Revision, queue, id)
		if err != nil {
			return r, err
		}
		return r, logRecording(ctx, tx, t, user, r.Attempt, action)
	})
}

func (s *Store) RecordingReport(ctx context.Context, r rec.NativeReport) (rec.NativeCommand, error) {
	var none rec.NativeCommand
	if !r.Valid() || s.voicemail == nil {
		return none, routing.ErrNotFound
	}
	b, err := s.resolveBinding(ctx, r.Claim.Binding)
	if err != nil {
		return none, err
	}
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (rec.NativeCommand, error) {
		var d rec.NativeCommand
		var state string
		var active, transferring bool
		var digest []byte
		err := tx.QueryRowContext(ctx, `SELECT m.recording_mode,m.recording_rev,coalesce(m.recording_state,'idle'),m.recording_digest,
 (c.visit=m.visit AND m.finished_at IS NULL AND c.state='bridged' AND m.end_request_id IS NULL AND c.media_deadline>clock_timestamp() AND b.enabled AND b.media_enabled),
 EXISTS (SELECT FROM v2_voice.transfers t WHERE t.tenant_id=m.tenant_id AND t.call_id=m.call_id AND t.attempt_id=m.id AND t.claimed_at IS NOT NULL AND t.finished_at IS NULL)
 FROM v2_voice.media_attempts m JOIN v2_voice.calls c ON c.id=m.call_id AND c.tenant_id=m.tenant_id
 JOIN v2_voice.bindings b ON b.generation=m.binding AND b.tenant_id=m.tenant_id
 WHERE m.tenant_id=$1 AND m.binding=$2 AND m.id=$3 AND c.observation=$4 AND c.core_uuid=$5 AND c.caller_leg=$6 AND m.station_leg=$7
 AND m.recording_consent_at IS NOT NULL AND m.recording_consent_at>clock_timestamp()-interval '2 minutes' FOR UPDATE OF m`,
			b.tenant, b.id, r.Attempt, r.Claim.Observation, r.Claim.Core, r.Caller, r.Station).Scan(&d.Mode, &d.Revision, &state, &digest, &active, &transferring)
		if err == sql.ErrNoRows {
			return rec.NativeCommand{Mode: "off"}, nil
		}
		if err != nil {
			return none, err
		}
		if d.Mode == "revoked" {
			return d, nil
		}
		if r.Revision > d.Revision {
			return none, routing.ErrNotFound
		}
		if r.State == "final" {
			// REC-4. VoiceWatch stops before transferring or ending the bridge.
			// One outstanding pause/resume may never reach that recorder. Only
			// accept its prior confirmed revision when teardown has started.
			stoppingPrior := (!active || transferring) && r.Revision == d.Revision-1 && state != d.Mode &&
				(state == "paused" || state == "recording")
			if state == "failed" || (state != "final" && r.Revision != d.Revision && !stoppingPrior) {
				return none, routing.ErrNotFound
			}
			wav := recordingWave(r.In, r.Out)
			defer clear(wav)
			sum := recordingReceipt(r)
			if state == "final" {
				// Older deployments stored the mixed WAV checksum.
				legacy := sha256.Sum256(wav)
				if !bytes.Equal(sum, digest) && (r.Revision != d.Revision || !bytes.Equal(legacy[:], digest)) {
					return none, routing.ErrNotFound
				}
			} else {
				nonce := make([]byte, s.voicemail.NonceSize())
				rand.Read(nonce)
				sealed := s.voicemail.Seal(nonce, nonce, wav, recordingAAD(b.tenant, r.Attempt, sum))
				_, err = tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts SET recording_state='final',recording_digest=$3,recording_sealed=$4 WHERE tenant_id=$1 AND id=$2`, b.tenant, r.Attempt, sum, sealed)
			}
			return rec.NativeCommand{Mode: "saved"}, err
		}
		if state == "failed" || state == "final" || !active {
			return rec.NativeCommand{Mode: "stop"}, nil
		}
		// REC-5. An old poll still needs the next command. It cannot prove
		// that this particular pause or resume reached the switch.
		if r.Revision == d.Revision && (r.State == d.Mode || r.State == "failed") && state != r.State {
			_, err = tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts SET recording_state=$3 WHERE tenant_id=$1 AND id=$2`, b.tenant, r.Attempt, r.State)
		}
		if r.State == "idle" && state != "idle" {
			d.Mode = "stop"
		}
		return d, err
	})
}

// Mixing two streams loses their direction. A retry must match both original
// streams in order and the exact revision that stopped the recording.
func recordingReceipt(r rec.NativeReport) []byte {
	h := sha256.New()
	h.Write([]byte("v2:recording:receipt:1"))
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(r.Revision)))
	h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(r.In))))
	h.Write(r.In)
	h.Write(r.Out)
	return h.Sum(nil)
}

func recordingAAD(t, id string, sum []byte) []byte {
	return append([]byte("v2:recording:"+t+":"+id+":"), sum...)
}

// Both PCMU streams share the native clock. Pad only the bounded final skew.
func recordingWave(in, out []byte) []byte {
	n := max(len(in), len(out))
	b := make([]byte, 44+n*2)
	copy(b, "RIFF")
	copy(b[8:], "WAVEfmt ")
	copy(b[36:], "data")
	le := binary.LittleEndian
	le.PutUint32(b[4:], uint32(len(b)-8))
	le.PutUint32(b[16:], 16)
	le.PutUint16(b[20:], 1)
	le.PutUint16(b[22:], 1)
	le.PutUint32(b[24:], 8000)
	le.PutUint32(b[28:], 16000)
	le.PutUint16(b[32:], 2)
	le.PutUint16(b[34:], 16)
	le.PutUint32(b[40:], uint32(n*2))
	sample := func(data []byte, i int) int {
		if i >= len(data) {
			return 0
		}
		v := ^data[i]
		x := ((int(v&15)*8 + 132) << ((v >> 4) & 7)) - 132
		if v&128 != 0 {
			return -x
		}
		return x
	}
	for i := range n {
		le.PutUint16(b[44+2*i:], uint16((sample(in, i)+sample(out, i))/2))
	}
	return b
}

type RecordingItem struct {
	ID, Interaction string
	At              time.Time
}

const recordingScope = ` FROM v2_voice.media_attempts m
 JOIN v2_voice.recording_grants g ON g.tenant_id=m.tenant_id AND g.queue_id=m.recording_queue
 JOIN v2_identity.users u ON u.tenant_id=g.tenant_id AND u.id=g.reviewer_id
 WHERE m.tenant_id=$1 AND g.reviewer_id=$2 AND u.active AND u.role='quality' AND m.finished_at IS NOT NULL
 AND m.recording_sealed IS NOT NULL AND m.recording_mode<>'revoked' AND m.recording_state='final'
 AND m.recording_consent_at>clock_timestamp()-interval '24 hours' `

func (s *Store) Recordings(ctx context.Context, t, user string) ([]RecordingItem, error) {
	return routing.InTenant(ctx, s.db, t, func(tx *sql.Tx) ([]RecordingItem, error) {
		rows, err := tx.QueryContext(ctx, `SELECT m.id,m.recording_interaction,m.recording_consent_at`+recordingScope+`ORDER BY m.recording_consent_at DESC LIMIT 50`, t, user)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := []RecordingItem{}
		for rows.Next() {
			var item RecordingItem
			if err := rows.Scan(&item.ID, &item.Interaction, &item.At); err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		return items, rows.Err()
	})
}
func (s *Store) PlayRecording(ctx context.Context, t, user, id string) ([]byte, error) {
	return routing.InTenant(ctx, s.db, t, func(tx *sql.Tx) ([]byte, error) {
		var sealed, digest []byte
		// InTenant serializes grant revocation with the access check and audit.
		// The grants table deliberately carries no UPDATE (row-lock) privilege.
		err := tx.QueryRowContext(ctx, `SELECT m.recording_sealed,m.recording_digest`+recordingScope+`AND m.id=$3 FOR SHARE OF m`, t, user, id).Scan(&sealed, &digest)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
		if err != nil || s.voicemail == nil || len(sealed) <= s.voicemail.NonceSize() {
			return nil, routing.ErrNotFound
		}
		n := s.voicemail.NonceSize()
		wav, err := s.voicemail.Open(nil, sealed[:n], sealed[n:], recordingAAD(t, id, digest))
		if err != nil {
			return nil, routing.ErrNotFound
		}
		return wav, logRecording(ctx, tx, t, user, id, "listen")
	})
}
