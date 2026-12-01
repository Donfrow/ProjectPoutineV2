package sms

import (
	"context"
	"database/sql"
	"errors"
)

type replyStage struct {
	intentID     string
	materialized bool
}

// RunReplyRelay delivers only to the local mailbox. The two commits allow
// recovery of a durable mailbox receipt after any interrupted finalization.
func (s *Store) RunReplyRelay(ctx context.Context) {
	s.runTenantRelay(ctx, "reply", true, s.relayReply)
}

func (s *Store) relayReply(ctx context.Context, tenant string) (bool, error) {
	stage, err := s.stageReply(ctx, tenant)
	if err != nil || stage.intentID == "" {
		return false, err
	}
	if !stage.materialized {
		return true, nil
	}
	_, err = inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (struct{}, error) {
		_, err := tx.ExecContext(ctx, `UPDATE v2_sms.reply_intents AS i SET status='received'
			WHERE i.tenant_id=$1 AND i.id=$2 AND i.status='queued' AND EXISTS (
				SELECT FROM v2_sms.reply_mailbox AS m WHERE m.tenant_id=i.tenant_id AND m.intent_id=i.id
			)`, tenant, stage.intentID)
		return struct{}{}, err
	})
	return err == nil, err
}

func (s *Store) stageReply(ctx context.Context, tenant string) (replyStage, error) {
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (replyStage, error) {
		var stage replyStage
		var receiptID, actor, interaction string
		var revision int64
		err := tx.QueryRowContext(ctx, `SELECT i.id,i.receipt_id,i.agent_id,i.interaction_id,i.route_revision,
			EXISTS (SELECT FROM v2_sms.reply_mailbox AS m WHERE m.tenant_id=i.tenant_id AND m.intent_id=i.id)
			FROM v2_sms.reply_intents AS i WHERE i.tenant_id=$1 AND i.status='queued' ORDER BY i.created_at,i.id LIMIT 1`, tenant).
			Scan(&stage.intentID, &receiptID, &actor, &interaction, &revision, &stage.materialized)
		if errors.Is(err, sql.ErrNoRows) {
			return replyStage{}, nil
		}
		if err != nil {
			return replyStage{}, err
		}
		if stage.materialized {
			return stage, nil
		}
		// The shared routing lock covers the live assignment, consent, and mailbox write.
		source, err := assignedSMS(ctx, tx, tenant, actor, interaction)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return replyStage{}, err
		}
		reason := ""
		switch {
		case errors.Is(err, ErrNotFound) || source.id != receiptID || source.revision != revision:
			reason = "assignment"
		case !source.canReply:
			reason = "policy"
		}
		if reason != "" {
			_, err := tx.ExecContext(ctx, `UPDATE v2_sms.reply_intents SET status='blocked',reason=$3
				WHERE tenant_id=$1 AND id=$2 AND status='queued'`, tenant, stage.intentID, reason)
			return stage, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_sms.reply_mailbox (tenant_id,intent_id,sender,recipient)
			SELECT r.tenant_id,$2,b.destination,r.sender FROM v2_sms.receipts AS r JOIN v2_sms.bindings AS b
			ON b.tenant_id=r.tenant_id AND b.id=r.binding_id WHERE r.tenant_id=$1 AND r.id=$3`, tenant, stage.intentID, receiptID)
		stage.materialized = true
		return stage, err
	})
}
