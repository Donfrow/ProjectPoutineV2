package routing

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
)

const maxDispositions = 100

var (
	ErrDispositionInput  = errors.New("invalid disposition definition")
	ErrDispositionLimit  = errors.New("tenant disposition limit reached")
	dispositionIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,99}$`)
)

type Disposition struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func validDispositionID(id string) bool {
	return dispositionIDPattern.MatchString(id) && !strings.HasPrefix(strings.ToLower(id), "dgrp-")
}

func (s *Store) Dispositions(ctx context.Context, tenant string) ([]Disposition, error) {
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]Disposition, error) {
		return dispositionOptions(ctx, tx, tenant, "")
	})
}

func dispositionOptions(ctx context.Context, tx *sql.Tx, tenant, queue string) ([]Disposition, error) {
	rows, err := tx.QueryContext(ctx, `WITH assigned AS (
			SELECT group_id FROM v2_routing.queue_disposition_groups WHERE tenant_id=$1 AND queue_id=NULLIF($2,'')::uuid
		)
		SELECT d.id,d.label FROM v2_routing.dispositions AS d WHERE d.tenant_id=$1 AND (
			NOT EXISTS (SELECT FROM assigned) OR EXISTS (
				SELECT FROM v2_routing.disposition_group_members AS m JOIN assigned AS a ON a.group_id=m.group_id
				WHERE m.tenant_id=d.tenant_id AND m.disposition_id=d.id
			)
		) ORDER BY lower(d.label),d.id LIMIT $3`, tenant, queue, maxDispositions)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	options := make([]Disposition, 0)
	for rows.Next() {
		var option Disposition
		if err := rows.Scan(&option.ID, &option.Label); err != nil {
			return nil, err
		}
		options = append(options, option)
	}
	return options, rows.Err()
}

func (s *Store) CreateDisposition(ctx context.Context, tenant, id, label string) (Disposition, error) {
	label = strings.TrimSpace(label)
	if !validDispositionID(id) || !validText(label, 100) {
		return Disposition{}, ErrDispositionInput
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (Disposition, error) {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.dispositions WHERE tenant_id=$1`, tenant).Scan(&count); err != nil {
			return Disposition{}, err
		}
		if count >= maxDispositions {
			return Disposition{}, ErrDispositionLimit
		}
		var option Disposition
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_routing.dispositions (tenant_id,id,label)
			VALUES ($1,$2,$3) ON CONFLICT DO NOTHING RETURNING id,label`, tenant, id, label).Scan(&option.ID, &option.Label)
		if errors.Is(err, sql.ErrNoRows) {
			return Disposition{}, ErrConflict
		}
		return option, err
	})
}

type keyedCompletion struct {
	requestID     string
	dispositionID string
}

func (s *Store) Complete(ctx context.Context, tenant, agent, id string, revision int64, requestID, dispositionID string) (AgentSnapshot, error) {
	if !uuidPattern.MatchString(requestID) {
		return AgentSnapshot{}, ErrDispositionInput
	}
	return s.transition(ctx, tenant, agent, id, "complete", revision, keyedCompletion{requestID, dispositionID})
}

func completionReplayed(ctx context.Context, tx *sql.Tx, tenant, actor, interaction string, revision int64, completion keyedCompletion) (bool, error) {
	var previousInteraction, previousActor, previousDisposition string
	var previousRevision int64
	err := tx.QueryRowContext(ctx, `SELECT interaction_id,agent_id,from_revision,COALESCE(disposition_id,'')
		FROM v2_routing.completion_receipts WHERE tenant_id=$1 AND request_id=$2`, tenant, completion.requestID).
		Scan(&previousInteraction, &previousActor, &previousRevision, &previousDisposition)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !strings.EqualFold(previousInteraction, interaction) || !strings.EqualFold(previousActor, actor) || previousRevision != revision || previousDisposition != completion.dispositionID {
		return false, ErrConflict
	}
	return true, nil
}

func recordCompletion(ctx context.Context, tx *sql.Tx, tenant, actor string, item Interaction, revision int64, completion keyedCompletion) error {
	var label string
	if completion.dispositionID != "" {
		if !validDispositionID(completion.dispositionID) {
			return ErrConflict
		}
		options, err := dispositionOptions(ctx, tx, tenant, item.QueueID)
		if err != nil {
			return err
		}
		for _, option := range options {
			if option.ID == completion.dispositionID {
				label = option.Label
				break
			}
		}
		if label == "" {
			return ErrConflict
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO v2_routing.completion_receipts
		(tenant_id,interaction_id,agent_id,request_id,from_revision,disposition_id,disposition_label)
		VALUES ($1,$2,$3,$4,$5,NULLIF($6,''),NULLIF($7,''))`, tenant, item.ID, actor, completion.requestID, revision, completion.dispositionID, label)
	return err
}
