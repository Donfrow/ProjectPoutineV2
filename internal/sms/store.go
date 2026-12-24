// Package sms stores verified deliveries for the private local SMS fixture.
package sms

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInput        = errors.New("invalid local SMS input")
	ErrNotFound     = errors.New("local SMS resource is unavailable")
	ErrConflict     = errors.New("local SMS input conflicts with an existing record")
	ErrLimit        = errors.New("local SMS limit reached")
	uuidPattern     = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	fixtureIdentity = regexp.MustCompile(`^lab-[a-z0-9][a-z0-9-]{0,47}$`)
	deliveryID      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)
)

const (
	maxBindings     = 100
	maxReceipts     = 1000
	maxStopReceipts = 250
)

type Binding struct {
	ID           string `json:"id"`
	Account      string `json:"account"`
	Destination  string `json:"destination"`
	QueueID      string `json:"queueId"`
	AllowReplies bool   `json:"allowReplies"`
}

type Delivery struct {
	Account     string `json:"account"`
	Destination string `json:"destination"`
	DeliveryID  string `json:"deliveryId"`
	Sender      string `json:"sender"`
	Text        string `json:"text"`
	Control     string `json:"control,omitempty"`
}

type Receipt struct {
	ID string `json:"id"`
}

type Evidence struct {
	Messages []Message `json:"messages"`
	Earlier  bool      `json:"earlier"`
	Sender   string    `json:"sender"`
	Text     string    `json:"text"`
	CanReply bool      `json:"canReply"`
	Replies  []Reply   `json:"replies"`
}

type Message struct {
	ID         string    `json:"id"`
	Text       string    `json:"text"`
	AcceptedAt time.Time `json:"acceptedAt"`
}

type Store struct{ db *sql.DB }

func New(db *sql.DB) *Store { return &Store{db: db} }

func inTenant[T any](ctx context.Context, db *sql.DB, tenant string, locked bool, use func(*sql.Tx) (T, error)) (T, error) {
	var empty T
	if !uuidPattern.MatchString(tenant) {
		return empty, ErrNotFound
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: !locked})
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `SELECT set_config('app.current_tenant', $1, true)`, tenant); err != nil {
		return empty, err
	}
	if locked {
		// The Router uses this exact tenant scope and lock salt.
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended(($1::uuid)::text, 963634))`, tenant); err != nil {
			return empty, err
		}
	}
	value, err := use(tx)
	if err != nil {
		return empty, err
	}
	if err := tx.Commit(); err != nil {
		return empty, err
	}
	return value, nil
}

func (s *Store) Bindings(ctx context.Context, tenant string) ([]Binding, error) {
	return inTenant(ctx, s.db, tenant, false, func(tx *sql.Tx) ([]Binding, error) {
		rows, err := tx.QueryContext(ctx, `SELECT id,account,destination,queue_id,allow_replies FROM v2_sms.bindings
			WHERE tenant_id=$1 ORDER BY account,destination,id LIMIT 100`, tenant)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		bindings := make([]Binding, 0)
		for rows.Next() {
			var binding Binding
			if err := rows.Scan(&binding.ID, &binding.Account, &binding.Destination, &binding.QueueID, &binding.AllowReplies); err != nil {
				return nil, err
			}
			bindings = append(bindings, binding)
		}
		return bindings, rows.Err()
	})
}

func (s *Store) Create(ctx context.Context, tenant, actor, queueID, account, destination string, allowReplies ...bool) (Binding, error) {
	if !fixtureIdentity.MatchString(account) || !fixtureIdentity.MatchString(destination) || len(allowReplies) > 1 {
		return Binding{}, ErrInput
	}
	if !uuidPattern.MatchString(queueID) || !uuidPattern.MatchString(actor) {
		return Binding{}, ErrNotFound
	}
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (Binding, error) {
		var queueExists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_routing.queues AS q
			JOIN v2_identity.tenants AS t ON t.id=q.tenant_id AND t.active WHERE q.tenant_id=$1 AND q.id=$2)`,
			tenant, queueID).Scan(&queueExists); err != nil {
			return Binding{}, err
		}
		if !queueExists {
			return Binding{}, ErrNotFound
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_sms.bindings WHERE tenant_id=$1`, tenant).Scan(&count); err != nil {
			return Binding{}, err
		}
		if count >= maxBindings {
			return Binding{}, ErrLimit
		}
		binding := Binding{Account: account, Destination: destination, QueueID: queueID, AllowReplies: len(allowReplies) == 1 && allowReplies[0]}
		err := tx.QueryRowContext(ctx, `INSERT INTO v2_sms.bindings (tenant_id,queue_id,account,destination,author_id,allow_replies)
			VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT DO NOTHING RETURNING id`, tenant, queueID, account, destination, actor, binding.AllowReplies).Scan(&binding.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return Binding{}, ErrConflict
		}
		if err != nil {
			return Binding{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO v2_sms.binding_directory (id,tenant_id) VALUES ($1,$2)`, binding.ID, tenant); err != nil {
			return Binding{}, err
		}
		return binding, nil
	})
}

func validDelivery(delivery Delivery) bool {
	return fixtureIdentity.MatchString(delivery.Account) && fixtureIdentity.MatchString(delivery.Destination) &&
		fixtureIdentity.MatchString(delivery.Sender) && deliveryID.MatchString(delivery.DeliveryID) && validText(delivery.Text) &&
		(delivery.Control == "" || (delivery.Control == "STOP" && delivery.Text == "STOP"))
}

func validText(text string) bool {
	return len(text) <= 8000 && strings.TrimSpace(text) != "" && !strings.ContainsRune(text, 0) && utf8.ValidString(text) &&
		utf8.RuneCountInString(text) <= 2000
}

// Accept must only be called after the private HTTP ingress verifies the HMAC
// over the exact delivery envelope and opaque binding path.
func (s *Store) Accept(ctx context.Context, bindingUUID string, delivery Delivery) (Receipt, error) {
	if !uuidPattern.MatchString(bindingUUID) {
		return Receipt{}, ErrNotFound
	}
	if !validDelivery(delivery) {
		return Receipt{}, ErrInput
	}
	var tenant sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT v2_sms.binding_tenant($1)::text`, bindingUUID).Scan(&tenant); err != nil {
		return Receipt{}, err
	}
	if !tenant.Valid {
		return Receipt{}, ErrNotFound
	}
	kind, limit := "message", maxReceipts
	if delivery.Control == "STOP" {
		kind, limit = "stop", maxStopReceipts
	}
	var rejected error
	receipt, err := inTenant(ctx, s.db, tenant.String, true, func(tx *sql.Tx) (Receipt, error) {
		var queueID string
		err := tx.QueryRowContext(ctx, `SELECT b.queue_id FROM v2_sms.bindings AS b
			JOIN v2_identity.tenants AS t ON t.id=b.tenant_id AND t.active
			WHERE b.tenant_id=$1 AND b.id=$2 AND b.account=$3 AND b.destination=$4`,
			tenant.String, bindingUUID, delivery.Account, delivery.Destination).Scan(&queueID)
		if errors.Is(err, sql.ErrNoRows) {
			return Receipt{}, ErrNotFound
		}
		if err != nil {
			return Receipt{}, err
		}
		var receipt Receipt
		var previousSender, previousText, previousKind string
		err = tx.QueryRowContext(ctx, `SELECT id,sender,body,kind FROM v2_sms.receipts WHERE tenant_id=$1 AND binding_id=$2 AND delivery_id=$3`,
			tenant.String, bindingUUID, delivery.DeliveryID).Scan(&receipt.ID, &previousSender, &previousText, &previousKind)
		if err == nil {
			if previousSender != delivery.Sender || previousText != delivery.Text || previousKind != kind {
				_, err := tx.ExecContext(ctx, `INSERT INTO v2_sms.receipt_conflicts (tenant_id,receipt_id)
					VALUES ($1,$2) ON CONFLICT DO NOTHING`, tenant.String, receipt.ID)
				if err == nil && kind == "stop" {
					_, err = tx.ExecContext(ctx, `INSERT INTO v2_sms.conflicting_stops(tenant_id,binding_id,sender,receipt_id)
						VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, tenant.String, bindingUUID, delivery.Sender, receipt.ID)
				}
				rejected = ErrConflict
				return Receipt{}, err
			}
			return receipt, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Receipt{}, err
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM v2_sms.receipts WHERE tenant_id=$1 AND kind=$2`, tenant.String, kind).Scan(&count); err != nil {
			return Receipt{}, err
		}
		if count >= limit {
			if kind == "stop" {
				// An unrecordable STOP must still prevent subsequent sends.
				_, err := tx.ExecContext(ctx, `INSERT INTO v2_sms.reply_safety (tenant_id) VALUES ($1) ON CONFLICT DO NOTHING`, tenant.String)
				rejected = ErrLimit
				return Receipt{}, err
			}
			return Receipt{}, ErrLimit
		}
		var root sql.NullString
		if kind == "message" {
			// Check the deterministic Router key even before link commits. A
			// lost enqueue ACK can outlive the interaction itself.
			err = tx.QueryRowContext(ctx, `SELECT r.id FROM v2_sms.receipts r
				LEFT JOIN v2_routing.interactions i ON i.tenant_id=r.tenant_id AND i.external_id='sms:'||r.id::text
				WHERE r.tenant_id=$1 AND r.binding_id=$2 AND r.sender=$3 AND r.kind='message' AND r.thread_root IS NULL
				AND ((r.interaction_id IS NULL AND i.id IS NULL) OR
				     (i.queue_id=r.queue_id AND i.state IN ('pending','offered','active')))
				ORDER BY r.accepted_at DESC,r.id DESC LIMIT 1`, tenant.String, bindingUUID, delivery.Sender).Scan(&root)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return Receipt{}, err
			}
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO v2_sms.receipts (tenant_id,binding_id,queue_id,delivery_id,sender,body,kind,thread_root,next_attempt_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,CASE WHEN $7='stop' OR $8::uuid IS NOT NULL THEN 'infinity'::timestamptz ELSE clock_timestamp() END) RETURNING id`, tenant.String, bindingUUID, queueID, delivery.DeliveryID,
			delivery.Sender, delivery.Text, kind, root).Scan(&receipt.ID)
		if err == nil && kind == "stop" {
			_, err = tx.ExecContext(ctx, `INSERT INTO v2_sms.reply_suppressions (tenant_id,binding_id,sender,receipt_id)
				VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, tenant.String, bindingUUID, delivery.Sender, receipt.ID)
		}
		return receipt, err
	})
	if err == nil && rejected != nil {
		return Receipt{}, rejected
	}
	return receipt, err
}

func (s *Store) ReadAssigned(ctx context.Context, tenant, actor, interaction string) (Evidence, error) {
	if !uuidPattern.MatchString(actor) || !uuidPattern.MatchString(interaction) {
		return Evidence{}, ErrNotFound
	}
	return inTenant(ctx, s.db, tenant, true, func(tx *sql.Tx) (Evidence, error) {
		source, err := assignedSMS(ctx, tx, tenant, actor, interaction)
		if err != nil {
			return Evidence{}, err
		}
		view := Evidence{Sender: source.sender, Text: source.text, CanReply: source.canReply}
		rows, err := tx.QueryContext(ctx, `SELECT id,body,accepted_at FROM v2_sms.receipts
			WHERE tenant_id=$1 AND (id=$2 OR thread_root=$2)
			ORDER BY accepted_at DESC,id DESC LIMIT 51`, tenant, source.id)
		if err != nil {
			return Evidence{}, err
		}
		defer rows.Close()
		for rows.Next() {
			var m Message
			if err := rows.Scan(&m.ID, &m.Text, &m.AcceptedAt); err != nil {
				return Evidence{}, err
			}
			view.Messages = append(view.Messages, m)
		}
		if err := rows.Err(); err != nil {
			return Evidence{}, err
		}
		if len(view.Messages) > 50 {
			view.Earlier = true
			view.Messages = view.Messages[:50]
		}
		slices.Reverse(view.Messages)
		view.Replies, err = assignedReplies(ctx, tx, tenant, actor, interaction)
		return view, err
	})
}
