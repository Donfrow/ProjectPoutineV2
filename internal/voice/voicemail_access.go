package voice

import (
	"context"
	"database/sql"
	"time"

	"projectpoutinev2/internal/routing"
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

func (s *Store) VoicemailGrants(ctx context.Context, tenant string) ([]VoicemailGrant, error) {
	return routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]VoicemailGrant, error) {
		rows, err := tx.QueryContext(ctx, `SELECT reviewer_id,queue_id FROM v2_voice.voicemail_quality_queues
			WHERE tenant_id=$1 ORDER BY reviewer_id,queue_id LIMIT 1000`, tenant)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []VoicemailGrant{}
		for rows.Next() {
			var item VoicemailGrant
			if err := rows.Scan(&item.ReviewerID, &item.QueueID); err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		return out, rows.Err()
	})
}

func (s *Store) SetVoicemailGrant(ctx context.Context, tenant, reviewer, queue string, allow bool) error {
	_, err := routing.InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (struct{}, error) {
		var valid bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_identity.users u JOIN v2_routing.queues q ON q.tenant_id=u.tenant_id
			WHERE u.tenant_id=$1 AND u.id=$2 AND u.active AND u.role='quality' AND q.id=$3)`, tenant, reviewer, queue).Scan(&valid)
		if err != nil {
			return struct{}{}, err
		}
		if !valid {
			return struct{}{}, routing.ErrNotFound
		}
		if allow {
			_, err = tx.ExecContext(ctx, `INSERT INTO v2_voice.voicemail_quality_queues VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, tenant, reviewer, queue)
		} else {
			_, err = tx.ExecContext(ctx, `DELETE FROM v2_voice.voicemail_quality_queues WHERE tenant_id=$1 AND reviewer_id=$2 AND queue_id=$3`, tenant, reviewer, queue)
		}
		return struct{}{}, err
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
