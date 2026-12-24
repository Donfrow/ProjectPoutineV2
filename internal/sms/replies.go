package sms

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	maxInteractionReplies = 20
	maxTenantReplies      = 1000
)

type Reply struct {
	ID        string    `json:"id"`
	RequestID string    `json:"requestId"`
	Revision  int64     `json:"revision"`
	Text      string    `json:"text"`
	Status    string    `json:"status"`
	Reason    string    `json:"reason,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

type assignedSMSReceipt struct {
	id, sender, text string
	revision         int64
	canReply         bool
}

const replyFields = `id,request_id,route_revision,body,status,coalesce(reason,''),created_at`

func assignedSMS(ctx context.Context, tx *sql.Tx, tenant, actor, interaction string) (assignedSMSReceipt, error) {
	var source assignedSMSReceipt
	err := tx.QueryRowContext(ctx, `SELECT r.id,r.sender,r.body,i.revision,b.allow_replies
		AND NOT EXISTS (SELECT FROM v2_sms.reply_safety AS f WHERE f.tenant_id=r.tenant_id)
		AND NOT EXISTS (SELECT FROM v2_sms.conflicting_stops c WHERE c.tenant_id=r.tenant_id AND c.binding_id=b.id AND c.sender=r.sender)
		AND NOT EXISTS (SELECT FROM v2_sms.reply_suppressions AS p WHERE p.tenant_id=r.tenant_id AND p.binding_id=b.id AND p.sender=r.sender)
		FROM v2_sms.receipts AS r
		JOIN v2_sms.bindings AS b ON b.tenant_id=r.tenant_id AND b.id=r.binding_id AND b.queue_id=r.queue_id
		JOIN v2_routing.interactions AS i ON i.tenant_id=r.tenant_id AND i.id=r.interaction_id AND i.queue_id=r.queue_id
		JOIN v2_identity.tenants AS t ON t.id=r.tenant_id AND t.active
		WHERE r.tenant_id=$1 AND i.id=$2 AND i.assigned_agent_id=$3 AND i.state='active' AND r.kind='message' AND i.external_id=('sms:' || r.id::text)`,
		tenant, interaction, actor).Scan(&source.id, &source.sender, &source.text, &source.revision, &source.canReply)
	if errors.Is(err, sql.ErrNoRows) {
		return assignedSMSReceipt{}, ErrNotFound
	}
	return source, err
}

func scanReply(row interface{ Scan(...any) error }) (Reply, error) {
	var reply Reply
	err := row.Scan(&reply.ID, &reply.RequestID, &reply.Revision, &reply.Text, &reply.Status, &reply.Reason, &reply.CreatedAt)
	return reply, err
}

func assignedReplies(ctx context.Context, tx *sql.Tx, tenant, actor, interaction string) ([]Reply, error) {
	// A committed mailbox effect awaiting acknowledgement is never a
	// reason to send again. Expose it until relay reconciliation finishes.
	rows, err := tx.QueryContext(ctx, `SELECT id,request_id,route_revision,body,
		CASE WHEN status='queued' AND EXISTS (SELECT FROM v2_sms.reply_mailbox m
			WHERE m.tenant_id=i.tenant_id AND m.intent_id=i.id) THEN 'unknown' ELSE status END,
		coalesce(reason,''),created_at FROM v2_sms.reply_intents i
		WHERE tenant_id=$1 AND interaction_id=$2 AND agent_id=$3 ORDER BY created_at,id LIMIT $4`, tenant, interaction, actor, maxInteractionReplies)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	replies := make([]Reply, 0)
	for rows.Next() {
		reply, err := scanReply(rows)
		if err != nil {
			return nil, err
		}
		replies = append(replies, reply)
	}
	return replies, rows.Err()
}

func (s *Store) SendReply(ctx context.Context, tenant, actor, interaction, requestID string, revision int64, text string) (Reply, error) {
	if !uuidPattern.MatchString(actor) || !uuidPattern.MatchString(interaction) {
		return Reply{}, ErrNotFound
	}
	if !uuidPattern.MatchString(requestID) || revision < 1 || !validText(text) {
		return Reply{}, ErrInput
	}
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (Reply, error) {
		source, err := assignedSMS(ctx, tx, tenant, actor, interaction)
		if err != nil {
			return Reply{}, err
		}
		reply, err := scanReply(tx.QueryRowContext(ctx, `SELECT `+replyFields+` FROM v2_sms.reply_intents
			WHERE tenant_id=$1 AND interaction_id=$2 AND agent_id=$3 AND request_id=$4`, tenant, interaction, actor, requestID))
		if err == nil {
			if reply.Revision != revision || reply.Text != text {
				return Reply{}, ErrConflict
			}
			return reply, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Reply{}, err
		}
		if !source.canReply || source.revision != revision {
			return Reply{}, ErrConflict
		}
		var perInteraction, perTenant int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE interaction_id=$2),count(*)
			FROM v2_sms.reply_intents WHERE tenant_id=$1`, tenant, interaction).Scan(&perInteraction, &perTenant); err != nil {
			return Reply{}, err
		}
		if perInteraction >= maxInteractionReplies || perTenant >= maxTenantReplies {
			return Reply{}, ErrLimit
		}
		return scanReply(tx.QueryRowContext(ctx, `INSERT INTO v2_sms.reply_intents (tenant_id,receipt_id,interaction_id,agent_id,request_id,route_revision,body)
			VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING `+replyFields, tenant, source.id, interaction, actor, requestID, revision, text))
	})
}
