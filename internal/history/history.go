// Package history delivers routing events and projects their durable chronology.
package history

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"projectpoutinev2/internal/wirejson"
)

const (
	Stream     = "V2_ROUTING_HISTORY"
	Filter     = "tenant.*.routing.>"
	Durable    = "V2_HISTORY"
	MaxPayload = 2048
	ZeroTenant = "00000000-0000-0000-0000-000000000000"
)

var uuid = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

type Event struct {
	Version       int       `json:"version"`
	EventID       string    `json:"eventId"`
	TenantID      string    `json:"tenantId"`
	InteractionID string    `json:"interactionId"`
	Revision      int64     `json:"revision"`
	Kind          string    `json:"kind"`
	OccurredAt    time.Time `json:"occurredAt"`
}

func (event Event) Subject() string { return "tenant." + event.TenantID + ".routing." + event.Kind }

func (event Event) valid() bool {
	if event.Version != 1 || !uuid.MatchString(event.EventID) || !uuid.MatchString(event.TenantID) ||
		!uuid.MatchString(event.InteractionID) || event.Revision < 1 || event.OccurredAt.IsZero() {
		return false
	}
	switch event.Kind {
	case "interaction.enqueued", "interaction.voice_transfer_arrived", "interaction.callback_queued":
		return event.Revision == 1
	case "interaction.callback_resumed", "interaction.callback_deferred_cancelled", "interaction.callback_cancelled",
		"interaction.callback_platform_fault_deferred", "interaction.callback_platform_exhausted":
		return event.Revision > 2
	case "offer.created", "offer.expired", "offer.declined", "offer.accepted", "interaction.wrap_up", "interaction.completed", "interaction.abandoned",
		"interaction.voice_timed_out", "interaction.interrupted", "interaction.voice_end_unknown",
		"interaction.voice_connect_requested", "interaction.voice_bridged", "interaction.voice_connect_failed", "interaction.voice_wrap_unconfirmed",
		"interaction.voice_end_requested", "interaction.voice_transferred", "interaction.callback_converted",
		"interaction.callback_bridged", "interaction.callback_wrap_up", "interaction.callback_completed",
		"interaction.callback_deferred", "interaction.callback_exhausted":
		return event.Revision > 1
	default:
		return false
	}
}

func scope(ctx context.Context, tx *sql.Tx, tenant string) error {
	_, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant', $1, true)`, tenant)
	return err
}

// Tenants pages through the tenant directory using the relay's ID-only grant.
func Tenants(ctx context.Context, db *sql.DB, after string) ([]string, error) {
	rows, err := db.QueryContext(ctx, `SELECT id::text FROM v2_identity.tenants WHERE id > $1::uuid ORDER BY id LIMIT 32`, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0, 32)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// RelayOne holds the tenant's relay fence until the publish acknowledgment and
// delivery marker commit. Ambiguous publishes retry the same durable event ID.
func RelayOne(ctx context.Context, db *sql.DB, tenant string, publish func(context.Context, Event) (int64, error)) (bool, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err := scope(ctx, tx, tenant); err != nil {
		return false, err
	}
	var locked bool
	err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1, 817534))`, tenant).Scan(&locked)
	if err != nil || !locked {
		return false, err
	}
	event := Event{Version: 1, TenantID: tenant}
	err = tx.QueryRowContext(ctx, `SELECT o.id::text,o.interaction_id::text,o.revision,o.event_kind,o.occurred_at
		FROM v2_routing.outbox o WHERE o.tenant_id=$1 AND NOT EXISTS
		    (SELECT FROM v2_history.delivery d WHERE (d.tenant_id,d.event_id)=(o.tenant_id,o.id))
		  AND NOT EXISTS (SELECT FROM v2_routing.outbox earlier
		    WHERE earlier.tenant_id=o.tenant_id AND earlier.interaction_id=o.interaction_id AND earlier.revision<o.revision
		      AND NOT EXISTS (SELECT FROM v2_history.delivery d WHERE (d.tenant_id,d.event_id)=(earlier.tenant_id,earlier.id)))
		ORDER BY o.occurred_at,o.id LIMIT 1`, tenant).
		Scan(&event.EventID, &event.InteractionID, &event.Revision, &event.Kind, &event.OccurredAt)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	event.OccurredAt = event.OccurredAt.UTC()
	if !event.valid() {
		return false, errors.New("unsupported routing outbox record")
	}
	sequence, err := publish(ctx, event)
	if err != nil {
		return false, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO v2_history.delivery (tenant_id,event_id,stream_sequence) VALUES ($1,$2,$3)`,
		tenant, event.EventID, sequence)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// Project commits either an immutable history event, a matching duplicate, or
// a bounded quarantine record. The caller acknowledges only after it returns nil.
func Project(ctx context.Context, db *sql.DB, subject string, data []byte, sequence int64) error {
	var event Event
	if len(data) > MaxPayload || !wirejson.Decode(data, &event) || !event.valid() || subject != event.Subject() {
		return quarantine(ctx, db, sequence, "invalid_envelope")
	}
	event.OccurredAt = event.OccurredAt.UTC()
	canonical, err := json.Marshal(event)
	if err != nil {
		return err
	}
	digest := sha256.Sum256(canonical)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := scope(ctx, tx, event.TenantID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO v2_history.events
		(tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
		event.TenantID, event.EventID, event.InteractionID, event.Revision, event.Kind, event.OccurredAt, digest[:], sequence)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		var prior []byte
		err = tx.QueryRowContext(ctx, `SELECT digest FROM v2_history.events WHERE tenant_id=$1 AND event_id=$2`,
			event.TenantID, event.EventID).Scan(&prior)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !bytes.Equal(prior, digest[:]) {
			_, err = tx.ExecContext(ctx, `INSERT INTO v2_history.quarantine (stream_sequence,reason)
				VALUES ($1,'conflicting_identity') ON CONFLICT DO NOTHING`, sequence)
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func quarantine(ctx context.Context, db *sql.DB, sequence int64, reason string) error {
	_, err := db.ExecContext(ctx, `INSERT INTO v2_history.quarantine (stream_sequence,reason)
		VALUES ($1,$2) ON CONFLICT DO NOTHING`, sequence, reason)
	return err
}

// Read returns a bounded chronology for an already authorized tenant.
func Read(ctx context.Context, db *sql.DB, tenant string) ([]Event, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := scope(ctx, tx, tenant); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT event_id::text,interaction_id::text,revision,kind,occurred_at
		FROM v2_history.events WHERE tenant_id=$1 ORDER BY occurred_at DESC,revision DESC,event_id DESC LIMIT 50`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := make([]Event, 0, 50)
	for rows.Next() {
		var event Event
		if err := rows.Scan(&event.EventID, &event.InteractionID, &event.Revision, &event.Kind, &event.OccurredAt); err != nil {
			return nil, err
		}
		event.OccurredAt = event.OccurredAt.UTC()
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return events, tx.Commit()
}
