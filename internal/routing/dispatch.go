package routing

import (
	"context"
	"database/sql"
	"errors"
)

// NewSessionRouter is the production path for both autonomous and requested
// matching. A persisted availability flag alone cannot receive new work.
func NewSessionRouter(db *sql.DB, matcher CandidateMatcher) *Store {
	return &Store{db: db, matcher: matcher, requiresMatcher: true, requireSession: true}
}

func checkRoutingTenant(ctx context.Context, tx *sql.Tx) error {
	var active bool
	if err := tx.QueryRowContext(ctx, "SELECT v2_identity.routing_active()").Scan(&active); err != nil {
		return err
	}
	if !active {
		return ErrNotFound
	}
	return nil
}

// Dispatch reconciles one bounded batch. A busy tenant is retried by the
// next sweep. Neither wake delivery nor the replica's memory owns any work.
func (s *Store) Dispatch(ctx context.Context, tenant string) (int, error) {
	if !s.requireSession {
		return 0, ErrMatcherUnavailable
	}
	var unavailable bool
	count, err := tenantTransaction(ctx, s.db, tenant, true, func(tx *sql.Tx) (int, error) {
		if err := checkRoutingTenant(ctx, tx); err != nil {
			if errors.Is(err, ErrNotFound) {
				return 0, nil // suspended since discovery
			}
			return 0, err
		}
		if err := expireOffers(ctx, tx, tenant); err != nil {
			return 0, err
		}
		n, blocked, err := s.matchOffers(ctx, tx, tenant)
		unavailable = blocked
		return n, err
	})
	if err == nil && unavailable {
		return 0, ErrMatcherUnavailable
	}
	return count, err
}

// Only a failed preparation may commit prior expiry work without offers.
// A write failure rolls back the whole batch, including outbox records.
func (s *Store) matchOffers(ctx context.Context, tx *sql.Tx, tenant string) (int, bool, error) {
	offers, err := s.prepareCandidates(ctx, tx, tenant)
	if errors.Is(err, ErrMatcherUnavailable) {
		return 0, true, nil
	}
	if err != nil {
		return 0, false, err
	}
	n := 0
	var retryQueue map[string]bool
	for _, offer := range offers {
		if retryQueue[offer.queue] {
			continue
		}
		if s.requireSession {
			var current bool
			if err := tx.QueryRowContext(ctx, "SELECT v2_identity.routing_session($1,true)", offer.agent).Scan(&current); err != nil {
				return 0, false, err
			}
			if !current {
				// Logout raced Redis. Preserve FIFO within this queue and
				// continue unrelated queues before the next fresh snapshot.
				if retryQueue == nil {
					retryQueue = make(map[string]bool)
				}
				retryQueue[offer.queue] = true
				continue
			}
		}
		ok, err := commitCandidate(ctx, tx, tenant, offer)
		if err != nil {
			return 0, false, err
		}
		if ok {
			n++
		}
	}
	return n, false, nil
}
