package routing

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

const (
	maxDispositionGroups          = 100
	maxMembersPerDispositionGroup = 100
	maxGroupsPerQueue             = 20
)

var dispositionGroupIDPattern = regexp.MustCompile(`^dgrp-[0-9a-f]{32}$`)

type DispositionGroup struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	MemberIDs []string `json:"memberIds"`
}

func canonicalDispositionSet(ids []string, limit int, valid func(string) bool) ([]string, error) {
	if ids == nil || len(ids) > limit {
		return nil, ErrDispositionInput
	}
	ordered := slices.Clone(ids)
	slices.Sort(ordered)
	for i, id := range ordered {
		if !valid(id) || (i > 0 && id == ordered[i-1]) {
			return nil, ErrDispositionInput
		}
	}
	return ordered, nil
}

func (s *Store) DispositionGroups(ctx context.Context, tenant string) ([]DispositionGroup, error) {
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]DispositionGroup, error) {
		rows, err := tx.QueryContext(ctx, `SELECT g.id,g.name,COALESCE((
				SELECT jsonb_agg(m.disposition_id ORDER BY m.disposition_id COLLATE "C") FROM v2_routing.disposition_group_members AS m
				WHERE m.tenant_id=g.tenant_id AND m.group_id=g.id
			),'[]'::jsonb)
			FROM v2_routing.disposition_groups AS g WHERE g.tenant_id=$1 ORDER BY lower(g.name),g.id LIMIT $2`, tenant, maxDispositionGroups)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		groups := make([]DispositionGroup, 0)
		for rows.Next() {
			var group DispositionGroup
			var members []byte
			if err := rows.Scan(&group.ID, &group.Name, &members); err != nil {
				return nil, err
			}
			if err := json.Unmarshal(members, &group.MemberIDs); err != nil {
				return nil, err
			}
			groups = append(groups, group)
		}
		return groups, rows.Err()
	})
}

func (s *Store) CreateDispositionGroup(ctx context.Context, tenant, name string, memberIDs []string) (DispositionGroup, error) {
	name = strings.TrimSpace(name)
	if !validText(name, 100) || len(memberIDs) == 0 {
		return DispositionGroup{}, ErrDispositionInput
	}
	members, err := canonicalDispositionSet(memberIDs, maxMembersPerDispositionGroup, validDispositionID)
	if err != nil {
		return DispositionGroup{}, err
	}
	encoded, err := json.Marshal(members)
	if err != nil {
		return DispositionGroup{}, err
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (DispositionGroup, error) {
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.disposition_groups WHERE tenant_id=$1`, tenant).Scan(&count); err != nil {
			return DispositionGroup{}, err
		}
		if count >= maxDispositionGroups {
			return DispositionGroup{}, ErrDispositionLimit
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.dispositions
			WHERE tenant_id=$1 AND id IN (SELECT jsonb_array_elements_text($2::jsonb))`, tenant, string(encoded)).Scan(&count); err != nil {
			return DispositionGroup{}, err
		}
		if count != len(members) {
			return DispositionGroup{}, ErrConflict
		}
		group := DispositionGroup{Name: name, MemberIDs: members}
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_routing.disposition_groups (tenant_id,name)
			VALUES ($1,$2) ON CONFLICT DO NOTHING RETURNING id`, tenant, name).Scan(&group.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return DispositionGroup{}, ErrConflict
		}
		if err != nil {
			return DispositionGroup{}, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_routing.disposition_group_members (tenant_id,group_id,disposition_id)
			SELECT $1,$2,jsonb_array_elements_text($3::jsonb)`, tenant, group.ID, string(encoded))
		return group, err
	})
}

func queueDispositionGroups(ctx context.Context, tx *sql.Tx, tenant, queue string) ([]string, error) {
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2)`, tenant, queue).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrNotFound
	}
	rows, err := tx.QueryContext(ctx, `SELECT group_id FROM v2_routing.queue_disposition_groups
		WHERE tenant_id=$1 AND queue_id=$2 ORDER BY group_id COLLATE "C"`, tenant, queue)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	groups := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		groups = append(groups, id)
	}
	return groups, rows.Err()
}

func (s *Store) QueueDispositionGroups(ctx context.Context, tenant, queue string) ([]string, error) {
	if !uuidPattern.MatchString(queue) {
		return nil, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]string, error) {
		return queueDispositionGroups(ctx, tx, tenant, queue)
	})
}

func (s *Store) SetQueueDispositionGroups(ctx context.Context, tenant, queue string, expected, groupIDs []string) ([]string, error) {
	if !uuidPattern.MatchString(queue) {
		return nil, ErrNotFound
	}
	prior, err := canonicalDispositionSet(expected, maxGroupsPerQueue, dispositionGroupIDPattern.MatchString)
	if err != nil {
		return nil, err
	}
	groups, err := canonicalDispositionSet(groupIDs, maxGroupsPerQueue, dispositionGroupIDPattern.MatchString)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(groups)
	if err != nil {
		return nil, err
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) ([]string, error) {
		current, err := queueDispositionGroups(ctx, tx, tenant, queue)
		if err != nil {
			return nil, err
		}
		if !slices.Equal(current, prior) {
			return nil, ErrConflict
		}
		if slices.Equal(current, groups) {
			return current, nil
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.disposition_groups
			WHERE tenant_id=$1 AND id IN (SELECT jsonb_array_elements_text($2::jsonb))`, tenant, string(encoded)).Scan(&count); err != nil {
			return nil, err
		}
		if count != len(groups) {
			return nil, ErrConflict
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM v2_routing.queue_disposition_groups WHERE tenant_id=$1 AND queue_id=$2`, tenant, queue); err != nil {
			return nil, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_routing.queue_disposition_groups (tenant_id,queue_id,group_id)
			SELECT $1,$2,jsonb_array_elements_text($3::jsonb)`, tenant, queue, string(encoded))
		return groups, err
	})
}
