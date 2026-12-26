package voice

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

type VoicemailGrant struct {
	ReviewerID string `json:"reviewerId"`
	QueueID    string `json:"queueId"`
}

type VoicemailReview struct {
	ID         string    `json:"id"`
	QueueID    string    `json:"queueId"`
	QueueName  string    `json:"queueName"`
	RecordedAt time.Time `json:"recordedAt"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

type PlaybackGrants struct {
	Voicemail  []VoicemailGrant `json:"grants"`
	Recording  []VoicemailGrant `json:"recordingGrants"`
	NextCursor string           `json:"nextCursor,omitempty"`
}

var ErrPlaybackCursor = errors.New("invalid playback continuation")

func requirePlaybackAdmin(ctx context.Context, tx *sql.Tx, tenant, actor string) error {
	var authorized bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_identity.users
		WHERE tenant_id=$1 AND id=$2 AND active AND role='admin')`, tenant, actor).Scan(&authorized); err != nil {
		return err
	}
	if !authorized {
		return routing.ErrNotFound
	}
	return nil
}

func (s *Store) PlaybackGrants(ctx context.Context, tenant, actor string) (PlaybackGrants, error) {
	return s.PlaybackGrantPage(ctx, tenant, actor, "")
}

// A grant can exist for both media types. Include the type in the key so
// a page ending on voicemail never skips the corresponding recording.
func (s *Store) PlaybackGrantPage(ctx context.Context, tenant, actor, cursor string) (PlaybackGrants, error) {
	const pageSize = 2000
	args := []any{tenant, pageSize + 1}
	filter := ""
	if cursor != "" {
		reviewer, rest, _ := strings.Cut(cursor, ".")
		queue, kind, _ := strings.Cut(rest, ".")
		if !voicewire.IsUUID(reviewer) || !voicewire.IsUUID(queue) || (kind != "0" && kind != "1") {
			return PlaybackGrants{}, ErrPlaybackCursor
		}
		filter = "WHERE (reviewer_id,queue_id,recording)>($3::uuid,$4::uuid,$5::boolean)"
		args = append(args, reviewer, queue, kind == "1")
	}
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (PlaybackGrants, error) {
		if err := requirePlaybackAdmin(ctx, tx, tenant, actor); err != nil {
			return PlaybackGrants{}, err
		}
		rows, err := tx.QueryContext(ctx, `SELECT reviewer_id,queue_id,recording FROM (
			SELECT reviewer_id,queue_id,false AS recording FROM v2_voice.voicemail_quality_queues WHERE tenant_id=$1
			UNION ALL SELECT reviewer_id,queue_id,true FROM v2_voice.recording_grants WHERE tenant_id=$1
			) grants `+filter+` ORDER BY reviewer_id,queue_id,recording LIMIT $2`, args...)
		if err != nil {
			return PlaybackGrants{}, err
		}
		defer rows.Close()
		out := PlaybackGrants{Voicemail: []VoicemailGrant{}, Recording: []VoicemailGrant{}}
		var item VoicemailGrant
		var recording bool
		for rows.Next() {
			if len(out.Voicemail)+len(out.Recording) == pageSize {
				kind := "0"
				if recording {
					kind = "1"
				}
				out.NextCursor = item.ReviewerID + "." + item.QueueID + "." + kind
				break
			}
			if err := rows.Scan(&item.ReviewerID, &item.QueueID, &recording); err != nil {
				return PlaybackGrants{}, err
			}
			if recording {
				out.Recording = append(out.Recording, item)
			} else {
				out.Voicemail = append(out.Voicemail, item)
			}
		}
		return out, rows.Err()
	})
}

func (s *Store) SetVoicemailGrant(ctx context.Context, tenant, actor, reviewer, queue string, allow bool) error {
	return s.setPlaybackGrant(ctx, tenant, actor, reviewer, queue, allow, false)
}

func (s *Store) RecordingGrant(ctx context.Context, tenant, actor, reviewer, queue string, allow bool) error {
	return s.setPlaybackGrant(ctx, tenant, actor, reviewer, queue, allow, true)
}

// INV-3. Recheck authority and eligibility under the same tenant lock used
// for deactivation. Existing grants stay removable after a role change.
func (s *Store) setPlaybackGrant(ctx context.Context, tenant, actor, reviewer, queue string, allow, recording bool) error {
	_, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (struct{}, error) {
		if err := requirePlaybackAdmin(ctx, tx, tenant, actor); err != nil {
			return struct{}{}, err
		}
		table, prefix := "v2_voice.voicemail_quality_queues", "voicemail_"
		if recording {
			table, prefix = "v2_voice.recording_grants", ""
		}
		stmt, action := `DELETE FROM `+table+` WHERE tenant_id=$1 AND reviewer_id=$2 AND queue_id=$3`, "remove"
		if allow {
			var valid bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_identity.users u JOIN v2_routing.queues q ON q.tenant_id=u.tenant_id
				WHERE u.tenant_id=$1 AND u.id=$2 AND u.active AND u.role='quality' AND q.id=$3)`, tenant, reviewer, queue).Scan(&valid)
			if err != nil {
				return struct{}{}, err
			}
			if !valid {
				return struct{}{}, routing.ErrNotFound
			}
			stmt, action = `INSERT INTO `+table+` (tenant_id,reviewer_id,queue_id) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, "grant"
		}
		result, err := tx.ExecContext(ctx, stmt, tenant, reviewer, queue)
		if err != nil {
			return struct{}{}, err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return struct{}{}, err
		}
		return struct{}{}, logRecording(ctx, tx, tenant, actor, reviewer, prefix+action+":"+queue)
	})
	return err
}

func (s *Store) VoicemailReviews(ctx context.Context, tenant, actor string) ([]VoicemailReview, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]VoicemailReview, error) {
		rows, err := tx.QueryContext(ctx, `SELECT a.interaction_id,a.queue_id,q.name,a.recorded_at,a.expires_at
			FROM v2_voice.voicemail_assets a JOIN v2_routing.interactions i ON i.tenant_id=a.tenant_id AND i.id=a.interaction_id
			JOIN v2_routing.queues q ON q.tenant_id=a.tenant_id AND q.id=a.queue_id
			JOIN v2_voice.voicemail_quality_queues g ON g.tenant_id=a.tenant_id AND g.queue_id=a.queue_id AND g.reviewer_id=$2
			JOIN v2_identity.users u ON u.tenant_id=g.tenant_id AND u.id=g.reviewer_id AND u.role='quality' AND u.active
			WHERE a.tenant_id=$1 AND a.sealed IS NOT NULL AND a.expires_at>clock_timestamp()
			  AND i.state='completed' AND i.assigned_agent_id<>u.id
			ORDER BY a.recorded_at DESC,a.id LIMIT 50`, tenant, actor)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []VoicemailReview{}
		for rows.Next() {
			var item VoicemailReview
			if err := rows.Scan(&item.ID, &item.QueueID, &item.QueueName, &item.RecordedAt, &item.ExpiresAt); err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		return out, rows.Err()
	})
}

func (s *Store) PurgeVoicemail(ctx context.Context, tenant, actor, interaction string) error {
	_, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (struct{}, error) {
		if err := requirePlaybackAdmin(ctx, tx, tenant, actor); err != nil {
			return struct{}{}, err
		}
		result, err := tx.ExecContext(ctx, `UPDATE v2_voice.voicemail_assets a SET sealed=NULL,purged_at=clock_timestamp()
			FROM v2_routing.interactions i WHERE a.tenant_id=$1 AND a.interaction_id=$2 AND a.purged_at IS NULL
			  AND i.tenant_id=a.tenant_id AND i.id=a.interaction_id AND i.state='completed'`, tenant, interaction)
		if err != nil {
			return struct{}{}, err
		}
		n, err := result.RowsAffected()
		if err != nil {
			return struct{}{}, err
		}
		if n == 0 {
			var purged bool
			err = tx.QueryRowContext(ctx, `SELECT purged_at IS NOT NULL FROM v2_voice.voicemail_assets WHERE tenant_id=$1 AND interaction_id=$2`,
				tenant, interaction).Scan(&purged)
			if err == sql.ErrNoRows {
				err = routing.ErrNotFound
			} else if err == nil && !purged {
				err = routing.ErrConflict
			}
			return struct{}{}, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_voice.voicemail_audit (tenant_id,actor_id,interaction_id,outcome)
			VALUES ($1,$2,$3,'purged')`, tenant, actor, interaction)
		return struct{}{}, err
	})
	return err
}
