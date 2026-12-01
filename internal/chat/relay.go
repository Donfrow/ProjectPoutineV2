package chat

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"
)

const (
	firstTenant = "00000000-0000-0000-0000-000000000000"
	tenantPage  = 32
	chatSubject = "Web chat"
)

type pendingThread struct {
	id, queue string
}

func (s *Store) relayTenants(ctx context.Context, after string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM v2_identity.tenants WHERE id > $1 ORDER BY id LIMIT 32`, after)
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

func (s *Store) claim(ctx context.Context, tenant string) (*pendingThread, error) {
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (*pendingThread, error) {
		var work pendingThread
		err := tx.QueryRowContext(ctx, `WITH next AS (
			SELECT id FROM v2_chat.threads WHERE tenant_id = $1 AND interaction_id IS NULL AND left_at IS NULL AND next_attempt_at <= clock_timestamp()
			ORDER BY created_at,id LIMIT 1
		)
		UPDATE v2_chat.threads AS t SET attempts = LEAST(attempts + 1, 6),
		    next_attempt_at = clock_timestamp() + (2 << LEAST(attempts, 4)) * interval '1 second'
		FROM next WHERE t.tenant_id = $1 AND t.id = next.id RETURNING t.id,t.queue_id`, tenant).Scan(&work.id, &work.queue)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &work, nil
	})
}

func (s *Store) link(ctx context.Context, tenant string, work pendingThread, externalID, interactionID string) error {
	if !uuidPattern.MatchString(interactionID) {
		return ErrConflict
	}
	_, err := inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (struct{}, error) {
		result, err := tx.ExecContext(ctx, `UPDATE v2_chat.threads AS t SET interaction_id = i.id
			FROM v2_routing.interactions AS i
			WHERE t.tenant_id = $1 AND t.id = $2 AND t.interaction_id IS NULL AND t.left_at IS NULL AND i.tenant_id = t.tenant_id
			  AND i.queue_id = t.queue_id AND i.external_id = $3 AND i.id = $4`, tenant, work.id, externalID, interactionID)
		if err != nil {
			return struct{}{}, err
		}
		count, err := result.RowsAffected()
		if err != nil || count == 1 {
			return struct{}{}, err
		}
		var existing string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(interaction_id::text,'') FROM v2_chat.threads
			WHERE tenant_id = $1 AND id = $2`, tenant, work.id).Scan(&existing); err != nil {
			return struct{}{}, err
		}
		if existing != interactionID {
			return struct{}{}, ErrConflict
		}
		return struct{}{}, nil
	})
	return err
}

// Relay links at most one pending thread per tenant per pass through a page.
// The claim commits before Enqueue calls the Router, which takes the same lock.
func (s *Store) Relay(ctx context.Context, enqueue func(context.Context, string, string, string, string) (string, error)) {
	cursor := firstTenant
	for ctx.Err() == nil {
		pageCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		tenants, err := s.relayTenants(pageCtx, cursor)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Print("chat relay tenant lookup will retry")
			wait(ctx, time.Second)
			continue
		}
		linked, failures := 0, 0
		for _, tenant := range tenants {
			if ctx.Err() != nil {
				return
			}
			cursor = tenant
			job, cancel := context.WithTimeout(ctx, 5*time.Second)
			done, err := s.relayOne(job, tenant, enqueue)
			cancel()
			if err != nil {
				failures++
			} else if done {
				linked++
			}
		}
		if len(tenants) < tenantPage {
			cursor = firstTenant
		}
		if failures > 0 {
			log.Printf("chat relay will retry linking work for %d tenant scopes", failures)
		}
		if linked == 0 && len(tenants) < tenantPage {
			wait(ctx, 500*time.Millisecond)
		}
	}
}

func (s *Store) relayOne(ctx context.Context, tenant string, enqueue func(context.Context, string, string, string, string) (string, error)) (bool, error) {
	work, err := s.claim(ctx, tenant)
	if err != nil || work == nil {
		return false, err
	}
	externalID := "chat:" + work.id
	interaction, err := enqueue(ctx, tenant, work.queue, externalID, chatSubject)
	if err != nil {
		return false, err
	}
	if err := s.link(ctx, tenant, *work, externalID, interaction); err != nil {
		return false, err
	}
	return true, nil
}

func wait(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
