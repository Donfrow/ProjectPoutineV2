package routing

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"
)

var ErrIntakeFull = errors.New("tenant intake backlog is full")

type IntakeReceipt struct {
	Interaction
	EventID    string    `json:"eventId"`
	ReceivedAt time.Time `json:"receivedAt"`
}

func adminExternalID(id string) bool {
	if !validText(id, 120) {
		return false
	}
	prefix, _, ok := strings.Cut(strings.ToLower(id), ":")
	if ok {
		switch prefix {
		case "chat", "sms", "voice", "voicemail", "callback", "mailbox", "whatsapp", "customapi", "campaign":
			return false
		}
	}
	return true
}

// CreateTask commits the receipt before attempting the local task.received
// handoff. A failed or ambiguous handoff cannot invalidate that acknowledgement.
func (s *Store) CreateTask(ctx context.Context, tenant, queue, externalID, subject string) (IntakeReceipt, error) {
	externalID, subject = strings.TrimSpace(externalID), strings.TrimSpace(subject)
	if !uuidPattern.MatchString(queue) {
		return IntakeReceipt{}, ErrNotFound
	}
	if !adminExternalID(externalID) || !validText(subject, 200) {
		return IntakeReceipt{}, ErrConflict
	}
	receipt, err := InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (IntakeReceipt, error) {
		if err := checkRoutingTenant(ctx, tx); err != nil {
			return IntakeReceipt{}, err
		}
		var id, originalQueue, originalSubject string
		err := tx.QueryRowContext(ctx, `SELECT id,queue_id,subject FROM v2_routing.intake_outbox
 WHERE tenant_id=$1 AND external_id=$2`, tenant, externalID).Scan(&id, &originalQueue, &originalSubject)
		if err == nil {
			if !strings.EqualFold(originalQueue, queue) || originalSubject != subject {
				return IntakeReceipt{}, ErrConflict
			}
			return readReceipt(ctx, tx, tenant, id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return IntakeReceipt{}, err
		}

		// Preserve pre-upgrade IDs without emitting a second interaction.enqueued.
		var legacyAt time.Time
		err = tx.QueryRowContext(ctx, `SELECT id,queue_id,subject,enqueued_at FROM v2_routing.interactions
 WHERE tenant_id=$1 AND external_id=$2`, tenant, externalID).Scan(&id, &originalQueue, &originalSubject, &legacyAt)
		if err == nil {
			if !strings.EqualFold(originalQueue, queue) || originalSubject != subject {
				return IntakeReceipt{}, ErrConflict
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO v2_routing.intake_outbox
 (tenant_id,id,queue_id,external_id,subject,received_at,dispatch_after,delivered_at)
 VALUES($1,$2,$3,$4,$5,$6,NULL,$6)`, tenant, id, queue, externalID, subject, legacyAt)
			if err != nil {
				return IntakeReceipt{}, err
			}
			return readReceipt(ctx, tx, tenant, id)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return IntakeReceipt{}, err
		}
		var exists bool
		var pending int
		err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2),
 (SELECT count(*) FROM v2_routing.intake_outbox WHERE tenant_id=$1 AND delivered_at IS NULL)`, tenant, queue).Scan(&exists, &pending)
		if err != nil {
			return IntakeReceipt{}, err
		}
		if !exists {
			return IntakeReceipt{}, ErrNotFound
		}
		if pending >= maxLiveWork {
			return IntakeReceipt{}, ErrIntakeFull
		}
		// INT-4: only a new intake creates a history publication obligation.
		if err = tx.QueryRowContext(ctx, `INSERT INTO v2_routing.intake_outbox(tenant_id,queue_id,external_id,subject,history_required)
 VALUES ($1,$2,$3,$4,true) RETURNING id`, tenant, queue, externalID, subject).Scan(&id); err != nil {
			return IntakeReceipt{}, err
		}
		return readReceipt(ctx, tx, tenant, id)
	})
	if err != nil || receipt.State != "received" {
		return receipt, err
	}
	routed, err := s.relayReceipt(ctx, tenant, receipt.ID)
	if err == nil && routed.ID == receipt.ID {
		return routed, nil
	}
	return receipt, nil
}

func (s *Store) Intake(ctx context.Context, tenant, id string) (IntakeReceipt, error) {
	if !uuidPattern.MatchString(id) {
		return IntakeReceipt{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (IntakeReceipt, error) {
		if err := checkRoutingTenant(ctx, tx); err != nil {
			return IntakeReceipt{}, err
		}
		return readReceipt(ctx, tx, tenant, id)
	})
}

func readReceipt(ctx context.Context, tx *sql.Tx, tenant, id string) (IntakeReceipt, error) {
	var r IntakeReceipt
	var delivered bool
	err := tx.QueryRowContext(ctx, `SELECT id,queue_id,subject,event_id,received_at,delivered_at IS NOT NULL
 FROM v2_routing.intake_outbox WHERE tenant_id=$1 AND id=$2`, tenant, id).Scan(&r.ID, &r.QueueID, &r.Subject, &r.EventID, &r.ReceivedAt, &delivered)
	if errors.Is(err, sql.ErrNoRows) {
		return IntakeReceipt{}, ErrNotFound
	}
	if err != nil {
		return IntakeReceipt{}, err
	}
	r.State = "received"
	if delivered {
		r.Interaction, err = scanInteraction(tx.QueryRowContext(ctx, `SELECT `+interactionFields+` FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, tenant, id))
	}
	return r, err
}

// Only the oldest pending event per queue is eligible. Recheck its due time under
// lock so neither replicas nor repeated HTTP requests bypass retry delay.
func (s *Store) relayReceipt(parent context.Context, tenant, wanted string) (IntakeReceipt, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	var failed bool
	result, err := tenantTransaction(ctx, s.db, tenant, true, func(tx *sql.Tx) (IntakeReceipt, error) {
		if err := checkRoutingTenant(ctx, tx); err != nil {
			return IntakeReceipt{}, err
		}
		var id string
		var due bool
		err := tx.QueryRowContext(ctx, `SELECT id,dispatch_after<=clock_timestamp() FROM v2_routing.intake_outbox
			WHERE tenant_id=$1 AND delivered_at IS NULL AND dispatch_after<=statement_timestamp()
			AND ($2='' OR id=nullif($2,'')::uuid) AND id IN (
				SELECT DISTINCT ON (queue_id) id FROM v2_routing.intake_outbox
				WHERE tenant_id=$1 AND delivered_at IS NULL ORDER BY queue_id,received_at,id
			) ORDER BY received_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`, tenant, wanted).Scan(&id, &due)
		if errors.Is(err, sql.ErrNoRows) {
			return IntakeReceipt{}, nil
		}
		if err != nil {
			return IntakeReceipt{}, err
		}
		if !due || (wanted != "" && wanted != id) {
			return IntakeReceipt{}, nil
		}
		if _, err = tx.ExecContext(ctx, "SAVEPOINT handoff"); err != nil {
			return IntakeReceipt{}, err
		}
		// Leave time to persist the retry delay when a downstream write stalls.
		if _, err = tx.ExecContext(ctx, "SET LOCAL lock_timeout='1s'"); err != nil {
			return IntakeReceipt{}, err
		}
		item, err := scanInteraction(tx.QueryRowContext(ctx, `INSERT INTO v2_routing.interactions (tenant_id,id,queue_id,external_id,subject)
 SELECT tenant_id,id,queue_id,external_id,subject FROM v2_routing.intake_outbox
 WHERE tenant_id=$1 AND id=$2 AND (SELECT count(*) FROM v2_routing.interactions
 WHERE tenant_id=$1 AND state IN ('pending','offered','connecting','active','wrap_up')) < $3
 RETURNING `+interactionFields, tenant, id, maxLiveWork))
		if err == nil {
			err = appendEvent(ctx, tx, tenant, item, "interaction.enqueued", nil)
		}
		if err != nil {
			failed = true
			if _, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT handoff"); err != nil {
				return IntakeReceipt{}, err
			}
			_, err = tx.ExecContext(ctx, `UPDATE v2_routing.intake_outbox SET dispatch_after=clock_timestamp()+interval '30 seconds'
 WHERE tenant_id=$1 AND id=$2`, tenant, id)
			return IntakeReceipt{}, err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE v2_routing.intake_outbox SET delivered_at=clock_timestamp(),dispatch_after=NULL
 WHERE tenant_id=$1 AND id=$2`, tenant, id); err != nil {
			return IntakeReceipt{}, err
		}
		return readReceipt(ctx, tx, tenant, id)
	})
	if failed && err == nil {
		log.Print("admin intake handoff deferred for 30 seconds")
	}
	return result, err
}

// RelayIntake recovers committed receipts even if the request dies immediately
// after commit. Each page has a time budget and advances by tenant ID.
func (s *Store) RelayIntake(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var cursor any
	for ctx.Err() == nil {
		page, cancel := context.WithTimeout(ctx, 15*time.Second)
		tenants, err := s.dueIntake(page, cursor)
		if err != nil && ctx.Err() == nil {
			log.Print("admin intake discovery will retry")
		}
		for _, tenant := range tenants {
			if page.Err() != nil {
				break
			}
			cursor = tenant
			// Bound each turn and release the tenant lock between receipts.
			for range 16 {
				r, err := s.relayReceipt(page, tenant, "")
				if err != nil && ctx.Err() == nil {
					log.Print("admin intake handoff will retry")
				}
				if err != nil || r.ID == "" {
					break
				}
			}
		}
		if page.Err() == nil && len(tenants) < 64 {
			cursor = nil
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Store) dueIntake(ctx context.Context, after any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM v2_routing.intake_due($1::uuid) ORDER BY id`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
