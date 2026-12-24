package sms

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"
)

const (
	zeroTenant = "00000000-0000-0000-0000-000000000000"
	tenantPage = 32
)

type claim struct {
	id, queue  string
	generation int64
}

func (s *Store) relayTenants(ctx context.Context, after string, includeInactive bool) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM v2_identity.tenants WHERE (active OR $2) AND id>$1 ORDER BY id LIMIT $3`, after, includeInactive, tenantPage)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tenants []string
	for rows.Next() {
		var tenant string
		if err := rows.Scan(&tenant); err != nil {
			return nil, err
		}
		tenants = append(tenants, tenant)
	}
	return tenants, rows.Err()
}

func (s *Store) claimReceipt(ctx context.Context, tenant string) (*claim, error) {
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (*claim, error) {
		var work claim
		err := tx.QueryRowContext(ctx, `WITH due AS (
			SELECT r.id FROM v2_sms.receipts AS r JOIN v2_identity.tenants AS t ON t.id=r.tenant_id AND t.active
			WHERE r.tenant_id=$1 AND r.kind='message' AND r.thread_root IS NULL AND r.interaction_id IS NULL AND r.next_attempt_at <= clock_timestamp()
			ORDER BY r.accepted_at,r.id LIMIT 1
		)
		UPDATE v2_sms.receipts AS r SET dispatch_generation=r.dispatch_generation+1, attempts=LEAST(r.attempts+1,6),
			 next_attempt_at=clock_timestamp() + (5 << LEAST(r.attempts, 4)) * interval '1 second'
		FROM due WHERE r.tenant_id=$1 AND r.id=due.id RETURNING r.id,r.queue_id,r.dispatch_generation`, tenant).
			Scan(&work.id, &work.queue, &work.generation)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &work, nil
	})
}

func (s *Store) link(ctx context.Context, tenant string, work claim, interaction string) error {
	if !uuidPattern.MatchString(interaction) {
		return ErrConflict
	}
	_, err := inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (struct{}, error) {
		result, err := tx.ExecContext(ctx, `UPDATE v2_sms.receipts AS r SET interaction_id=i.id
			FROM v2_routing.interactions AS i WHERE r.tenant_id=$1 AND r.id=$2 AND r.dispatch_generation=$3
			AND r.interaction_id IS NULL AND i.tenant_id=r.tenant_id AND i.queue_id=r.queue_id AND i.id=$4
			AND i.external_id=('sms:' || r.id::text)`, tenant, work.id, work.generation, interaction)
		if err != nil {
			return struct{}{}, err
		}
		count, err := result.RowsAffected()
		if err != nil || count == 1 {
			return struct{}{}, err
		}
		var linked string
		var generation int64
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(interaction_id::text,''),dispatch_generation FROM v2_sms.receipts
			WHERE tenant_id=$1 AND id=$2`, tenant, work.id).Scan(&linked, &generation); err != nil {
			return struct{}{}, err
		}
		if linked == interaction || (linked == "" && generation != work.generation) {
			return struct{}{}, nil
		}
		return struct{}{}, ErrConflict
	})
	return err
}

func (s *Store) relayOne(ctx context.Context, tenant string, enqueue func(context.Context, string, string, string, string) (string, error)) (bool, error) {
	work, err := s.claimReceipt(ctx, tenant)
	if err != nil || work == nil {
		return false, err
	}
	// The claim commits before Enqueue acquires the same tenant routing lock.
	// A retry after an ambiguous response uses the original Router identity.
	interaction, err := enqueue(ctx, tenant, work.queue, "sms:"+work.id, "SMS")
	if err != nil {
		return false, err
	}
	if err := s.link(ctx, tenant, *work, interaction); err != nil {
		return false, err
	}
	return true, nil
}

// RunRelay offers each active tenant one claim in a bounded paging pass.
func (s *Store) RunRelay(ctx context.Context, enqueue func(context.Context, string, string, string, string) (string, error)) {
	s.runTenantRelay(ctx, "intake", false, func(ctx context.Context, tenant string) (bool, error) {
		return s.relayOne(ctx, tenant, enqueue)
	})
}

func (s *Store) runTenantRelay(ctx context.Context, worker string, includeInactive bool, relay func(context.Context, string) (bool, error)) {
	cursor := zeroTenant
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		tenants, err := s.relayTenants(pageCtx, cursor, includeInactive)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("SMS %s relay tenant lookup will retry", worker)
			waitRelay(ctx, time.Second)
			continue
		}
		linked, failures := 0, 0
		for _, tenant := range tenants {
			if ctx.Err() != nil {
				return
			}
			cursor = tenant
			job, cancel := context.WithTimeout(ctx, 5*time.Second)
			done, err := relay(job, tenant)
			cancel()
			if err != nil {
				failures++
			} else if done {
				linked++
			}
		}
		if failures > 0 {
			log.Printf("SMS %s relay will retry pending work in %d tenant scopes", worker, failures)
		}
		if len(tenants) < tenantPage {
			cursor = zeroTenant
			if linked == 0 {
				waitRelay(ctx, 500*time.Millisecond)
			}
		}
	}
}

func waitRelay(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
