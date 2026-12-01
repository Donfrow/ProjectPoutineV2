// Package voice owns the local call inbox and voice admission lifecycle.
package voice

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

const (
	maxClockLead = 2 * time.Second
	retention    = 24 * time.Hour
)

var (
	ErrUnknownBinding = errors.New("unknown local voice binding")
	ErrGenerationBusy = errors.New("voice generation requires reconciliation")
)

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

type binding struct {
	id, tenant, queue string
}

func (s *Store) resolveBinding(ctx context.Context, generation string) (binding, error) {
	b := binding{id: generation}
	err := s.db.QueryRowContext(ctx, `SELECT tenant_id,queue_id FROM v2_voice.bindings WHERE generation=$1`, b.id).Scan(&b.tenant, &b.queue)
	if errors.Is(err, sql.ErrNoRows) {
		return binding{}, ErrUnknownBinding
	}
	return b, err
}

func (s *Store) Receive(ctx context.Context, event voicewire.Event) (voicewire.Receipt, error) {
	b, err := s.resolveBinding(ctx, event.Binding)
	if err != nil {
		return voicewire.Receipt{}, err
	}
	digest, err := event.Digest()
	if err != nil {
		return voicewire.Receipt{}, err
	}
	return routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (voicewire.Receipt, error) {
		receipt := voicewire.Receipt{ID: event.ID()}
		var previous string
		err := tx.QueryRowContext(ctx, `SELECT digest,outcome FROM v2_voice.receipts
			WHERE tenant_id=$1 AND binding=$2 AND event_id=$3`, b.tenant, b.id, receipt.ID).
			Scan(&previous, &receipt.Outcome)
		switch {
		case err == nil && previous == digest:
			return receipt, nil
		case err == nil:
			receipt.Outcome = "conflict"
			_, err = tx.ExecContext(ctx, `UPDATE v2_voice.receipts SET conflict_at=COALESCE(conflict_at,clock_timestamp())
				WHERE tenant_id=$1 AND binding=$2 AND event_id=$3`, b.tenant, b.id, receipt.ID)
			return receipt, err
		case !errors.Is(err, sql.ErrNoRows):
			return voicewire.Receipt{}, err
		}
		var enabled bool
		var now time.Time
		err = tx.QueryRowContext(ctx, `SELECT enabled,clock_timestamp() FROM v2_voice.bindings
			WHERE generation=$1 AND tenant_id=$2`, b.id, b.tenant).Scan(&enabled, &now)
		if err != nil {
			return voicewire.Receipt{}, err
		}
		receipt.Outcome, err = receiveFact(ctx, tx, b, enabled, event, now)
		if err != nil {
			return voicewire.Receipt{}, err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO v2_voice.receipts
			(tenant_id,binding,queue_id,event_id,digest,outcome) VALUES ($1,$2,$3,$4,$5,$6)`,
			b.tenant, b.id, b.queue, receipt.ID, digest, receipt.Outcome)
		return receipt, err
	})
}

func receiveFact(ctx context.Context, tx *sql.Tx, b binding, enabled bool, event voicewire.Event, now time.Time) (string, error) {
	if event.At.After(now.Add(maxClockLead)) ||
		(event.Kind != "retire" && event.At.Before(now.Add(-retention))) {
		return "stale", nil
	}
	if event.Kind == "retire" {
		return "accepted", retire(ctx, tx, b, event.Observation)
	}

	var opened, retired sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT opened_at,retired_at FROM v2_voice.observations
		WHERE tenant_id=$1 AND binding=$2 AND id=$3`, b.tenant, b.id, event.Observation).Scan(&opened, &retired)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if retired.Valid {
		if event.Kind == "end" {
			return "retired", recordEnd(ctx, tx, b, event)
		}
		return "retired", nil
	}
	if !enabled && ((event.Kind != "end" && event.Kind != "station_end") || !opened.Valid) {
		return "disabled", nil
	}
	if event.Kind == "open" {
		result, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.observations
			(tenant_id,binding,queue_id,id,opened_at)
			VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`,
			b.tenant, b.id, b.queue, event.Observation, event.At)
		if err != nil {
			return "", err
		}
		n, err := result.RowsAffected()
		if err == nil && n == 0 && !opened.Valid {
			return "", ErrGenerationBusy
		}
		return "accepted", err
	}
	if !opened.Valid {
		return "", ErrGenerationBusy
	}
	if event.At.Before(opened.Time.Add(-maxClockLead)) {
		return "stale", nil
	}
	switch event.Kind {
	case "end":
		return "accepted", endCall(ctx, tx, b, event)
	case "station":
		return bindStation(ctx, tx, b, event, now)
	case "station_end":
		return "accepted", endStation(ctx, tx, b, event)
	case "bridged":
		return bridgeProof(ctx, tx, b, event)
	}
	deadline := event.At.Add(voicewire.ParkLimit)
	if !deadline.After(now) {
		return "stale", nil
	}
	if deadline.After(now.Add(voicewire.ParkLimit)) {
		deadline = now.Add(voicewire.ParkLimit)
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.calls
		(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
		VALUES ($1,$2,$3,$4,$5,'parked',$6,$7,$8)
		ON CONFLICT (id) DO NOTHING`, b.tenant, b.id, b.queue, event.CallID(), event.Observation, deadline, event.Core, event.Leg)
	if err != nil {
		return "", err
	}
	n, err := result.RowsAffected()
	if n == 0 {
		return "retired", err
	}
	return "accepted", err
}

func retire(ctx context.Context, tx *sql.Tx, b binding, observation string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.observations (tenant_id,binding,queue_id,id,retired_at)
		VALUES ($1,$2,$3,$4,clock_timestamp())
		ON CONFLICT (tenant_id,binding,id) DO UPDATE
		SET retired_at=COALESCE(observations.retired_at,EXCLUDED.retired_at)`, b.tenant, b.id, b.queue, observation)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM v2_voice.calls WHERE
		tenant_id=$1 AND binding=$2 AND observation=$3 AND state IN ('parked','bridged')`, b.tenant, b.id, observation)
	if err != nil {
		return err
	}
	calls, err := callIDs(rows)
	if err != nil {
		return err
	}
	for _, id := range calls {
		if err := closeCall(ctx, tx, b, observation, id, "interrupted"); err != nil {
			return err
		}
	}
	return nil
}

func callIDs(rows *sql.Rows) ([]string, error) {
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

func recordEnd(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event) error {
	_, err := tx.ExecContext(ctx, `UPDATE v2_voice.calls SET switched_end_at=$5, switched_end_reason=$6
		WHERE tenant_id=$1 AND binding=$2 AND observation=$3 AND id=$4 AND switched_end_at IS NULL`,
		b.tenant, b.id, event.Observation, event.CallID(), event.At, event.Reason)
	return err
}

func endCall(ctx context.Context, tx *sql.Tx, b binding, event voicewire.Event) error {
	id := event.CallID()
	_, err := tx.ExecContext(ctx, `INSERT INTO v2_voice.calls
		(tenant_id,binding,queue_id,id,observation,state,switched_end_at,switched_end_reason,closed_at,outcome)
		VALUES ($1,$2,$3,$4,$5,'closed',$6,$7,clock_timestamp(),$7) ON CONFLICT (id) DO NOTHING`,
		b.tenant, b.id, b.queue, id, event.Observation, event.At, event.Reason)
	if err != nil {
		return err
	}
	if err := recordEnd(ctx, tx, b, event); err != nil {
		return err
	}
	return closeCall(ctx, tx, b, event.Observation, id, event.Reason)
}

func closeCall(ctx context.Context, tx *sql.Tx, b binding, observation, id, outcome string) error {
	var interaction sql.NullString
	var wasBridged bool
	err := tx.QueryRowContext(ctx, `UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome=$5
		WHERE tenant_id=$1 AND binding=$2 AND observation=$3 AND id=$4 AND state IN ('parked','bridged')
		RETURNING interaction_id,media_deadline IS NOT NULL`, b.tenant, b.id, observation, id, outcome).
		Scan(&interaction, &wasBridged)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE v2_voice.media_attempts SET finished_at=clock_timestamp()
		WHERE tenant_id=$1 AND call_id=$2 AND finished_at IS NULL`, b.tenant, id)
	if err != nil {
		return err
	}
	if wasBridged && interaction.Valid {
		return routing.WrapVoice(ctx, tx, b.tenant, interaction.String, outcome != "interrupted")
	}
	_, err = routing.CloseVoice(ctx, tx, b.tenant, id, outcome)
	return err
}

func (s *Store) Run(ctx context.Context) {
	poll := time.NewTicker(250 * time.Millisecond)
	prune := time.NewTicker(time.Minute)
	defer poll.Stop()
	defer prune.Stop()
	var lastWarning time.Time
	var pruneAfter string
	for {
		cleanup := false
		select {
		case <-ctx.Done():
			return
		case <-poll.C:
		case <-prune.C:
			cleanup = true
		}
		cycle, cancel := context.WithTimeout(ctx, 3*time.Second)
		var err error
		if cleanup {
			pruneAfter, err = s.prune(cycle, pruneAfter)
		} else {
			err = s.sweep(cycle)
		}
		cancel()
		if err != nil && ctx.Err() == nil && time.Since(lastWarning) >= time.Minute {
			log.Print("local voice intake maintenance will retry")
			lastWarning = time.Now()
		}
	}
}

func readBindings(rows *sql.Rows) ([]binding, error) {
	defer rows.Close()
	var bindings []binding
	for rows.Next() {
		var b binding
		if err := rows.Scan(&b.id, &b.tenant, &b.queue); err != nil {
			return nil, err
		}
		bindings = append(bindings, b)
	}
	return bindings, rows.Err()
}

func (s *Store) sweep(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT generation,tenant_id,queue_id FROM v2_voice.bindings
		WHERE enabled OR NOT drained ORDER BY enabled DESC,generation LIMIT 16`)
	if err != nil {
		return err
	}
	bindings, err := readBindings(rows)
	if err != nil {
		return err
	}
	var sweepErr error
	for _, b := range bindings {
		_, err := routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (struct{}, error) {
			return struct{}{}, advance(ctx, tx, b)
		})
		sweepErr = errors.Join(sweepErr, err)
	}
	return sweepErr
}

func advance(ctx context.Context, tx *sql.Tx, b binding) error {
	var enabled, mediaEnabled bool
	if err := tx.QueryRowContext(ctx, `SELECT enabled,media_enabled FROM v2_voice.bindings
		WHERE generation=$1 AND tenant_id=$2`, b.id, b.tenant).Scan(&enabled, &mediaEnabled); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.id,c.observation,c.deadline,
			NOT $3 OR coalesce(c.media_deadline,least(m.station_deadline,c.deadline),c.deadline) + interval '1 second' <= clock_timestamp() AS due,
			m.id IS NOT NULL AND m.dispatched_at IS NULL
		FROM v2_voice.calls c LEFT JOIN v2_voice.media_attempts m
		  ON m.tenant_id=c.tenant_id AND m.call_id=c.id AND m.finished_at IS NULL
		WHERE c.tenant_id=$1 AND c.binding=$2 AND c.state IN ('parked','bridged')
		  AND (NOT $3 OR coalesce(c.media_deadline,least(m.station_deadline,c.deadline),c.deadline) + interval '1 second' <= clock_timestamp()
		    OR (c.state='parked' AND c.interaction_id IS NULL AND c.deadline > clock_timestamp() + interval '250 milliseconds'))
		ORDER BY due DESC,c.deadline,c.id LIMIT 16`, b.tenant, b.id, enabled)
	if err != nil {
		return err
	}
	type work struct {
		id, observation string
		deadline        time.Time
		due             bool
		waitingStation  bool
	}
	var batch []work
	for rows.Next() {
		var item work
		if err := rows.Scan(&item.id, &item.observation, &item.deadline, &item.due, &item.waitingStation); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, item := range batch {
		if item.due {
			outcome := "interrupted"
			if enabled && item.waitingStation {
				outcome = "connection_failed"
			}
			if err := closeCall(ctx, tx, b, item.observation, item.id, outcome); err != nil {
				return err
			}
			continue
		}
		interaction, err := routing.EnqueueVoice(ctx, tx, b.tenant, b.queue, item.id, item.deadline, mediaEnabled)
		if errors.Is(err, routing.ErrConflict) || errors.Is(err, routing.ErrNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE v2_voice.calls SET interaction_id=$4
			WHERE tenant_id=$1 AND binding=$2 AND id=$3 AND interaction_id IS NULL`,
			b.tenant, b.id, item.id, interaction.ID)
		if err != nil {
			return err
		}
	}
	if !enabled {
		_, err = tx.ExecContext(ctx, `UPDATE v2_voice.bindings SET drained=true
			WHERE generation=$1 AND tenant_id=$2 AND NOT enabled AND NOT drained AND NOT EXISTS (
			    SELECT FROM v2_voice.calls WHERE tenant_id=$2 AND binding=$1 AND state IN ('parked','bridged')
			)`, b.id, b.tenant)
	}
	return err
}

func (s *Store) prune(ctx context.Context, after string) (string, error) {
	const zero = "00000000-0000-0000-0000-000000000000"
	if after == "" {
		after = zero
	}
	rows, err := s.db.QueryContext(ctx, `SELECT generation,tenant_id,queue_id FROM v2_voice.bindings
		WHERE generation>$1 ORDER BY generation LIMIT 16`, after)
	if err != nil {
		return after, err
	}
	bindings, err := readBindings(rows)
	if err != nil {
		return after, err
	}
	for _, b := range bindings {
		_, err := routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (struct{}, error) {
			// Use bounded subqueries so cleanup cannot take over the tenant lock.
			for _, statement := range []string{
				`DELETE FROM v2_voice.receipts WHERE tenant_id=$1 AND binding=$2 AND event_id IN (
					SELECT event_id FROM v2_voice.receipts WHERE tenant_id=$1 AND binding=$2
					  AND received_at <= clock_timestamp()-interval '24 hours' ORDER BY received_at LIMIT 4096)`,
				`DELETE FROM v2_voice.calls WHERE tenant_id=$1 AND binding=$2 AND id IN (
					SELECT id FROM v2_voice.calls WHERE tenant_id=$1 AND binding=$2 AND state='closed'
					  AND closed_at <= clock_timestamp()-interval '24 hours' ORDER BY closed_at LIMIT 4096)`,
				`DELETE FROM v2_voice.observations AS g WHERE g.tenant_id=$1 AND g.binding=$2 AND g.id IN (
					SELECT id FROM v2_voice.observations AS candidate WHERE candidate.tenant_id=$1 AND candidate.binding=$2
					  AND candidate.retired_at <= clock_timestamp()-interval '24 hours' AND NOT EXISTS (
					    SELECT FROM v2_voice.calls AS c WHERE c.tenant_id=$1 AND c.binding=$2 AND c.observation=candidate.id
					  ) LIMIT 256)`,
			} {
				if _, err := tx.ExecContext(ctx, statement, b.tenant, b.id); err != nil {
					return struct{}{}, err
				}
			}
			return struct{}{}, nil
		})
		if err != nil {
			return after, err
		}
		after = b.id
	}
	if len(bindings) < 16 {
		after = zero
	}
	return after, nil
}
