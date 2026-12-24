package routing

import (
	"context"
	"database/sql"
	"time"
)

type CallbackBooking struct {
	RequestID string    `json:"requestId"`
	QueueID   string    `json:"queueId"`
	BookedFor time.Time `json:"bookedFor"`
	State     string    `json:"state"`
}

type BookingPage struct {
	Items []CallbackBooking `json:"items"`
	More  bool              `json:"more"`
}

// Keep the administrative list separate from agent Call Later deferrals.
// An immutable (booked_for, id) cursor keeps ties stable across cancellations.
func (s *Store) CallbackBookings(ctx context.Context, tenant, queue, after string) (BookingPage, error) {
	if !uuidPattern.MatchString(queue) || after != "" && !uuidPattern.MatchString(after) {
		return BookingPage{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (BookingPage, error) {
		var allowed bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2)`, tenant, queue).Scan(&allowed); err != nil {
			return BookingPage{}, err
		}
		if !allowed {
			return BookingPage{}, ErrNotFound
		}
		rows, err := tx.QueryContext(ctx, `SELECT q.id,q.booked_for,
 CASE WHEN q.booking_cancelled_at IS NOT NULL THEN 'cancelled'
 WHEN q.booking_admitted_at IS NOT NULL THEN 'admitted'
 WHEN q.booked_for<=statement_timestamp() THEN 'due'
 ELSE 'scheduled' END
 FROM v2_voice.callback_requests q
 WHERE q.tenant_id=$1 AND q.queue_id=$2 AND q.booked_for IS NOT NULL
 AND ($3::uuid IS NULL OR (q.booked_for,q.id)>(SELECT p.booked_for,p.id FROM v2_voice.callback_requests p
 WHERE p.tenant_id=$1 AND p.queue_id=$2 AND p.id=$3 AND p.booked_for IS NOT NULL))
 ORDER BY q.booked_for,q.id LIMIT 51`, tenant, queue, nullableBookingCursor(after))
		if err != nil {
			return BookingPage{}, err
		}
		defer rows.Close()
		page := BookingPage{Items: []CallbackBooking{}}
		for rows.Next() {
			if len(page.Items) == 50 {
				page.More = true
				break
			}
			item := CallbackBooking{QueueID: queue}
			if err := rows.Scan(&item.RequestID, &item.BookedFor, &item.State); err != nil {
				return BookingPage{}, err
			}
			item.BookedFor = item.BookedFor.UTC()
			page.Items = append(page.Items, item)
		}
		return page, rows.Err()
	})
}
func nullableBookingCursor(id string) any {
	if id == "" {
		return nil
	}
	return id
}
