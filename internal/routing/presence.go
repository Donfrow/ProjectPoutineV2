package routing

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Presence struct {
	Generation string    `json:"generation"`
	ExpiresAt  time.Time `json:"expiresAt"`
}

type snapshotSessionKey struct{}

// WithAgentSession restricts availability in all snapshot-bearing responses
// to the requesting session. The authenticated caller supplies the fingerprint.
func WithAgentSession(ctx context.Context, fingerprint [32]byte) context.Context {
	return context.WithValue(ctx, snapshotSessionKey{}, fingerprint)
}

func lease(ctx context.Context, tx *sql.Tx, agent string, session [32]byte, action, generation string) (Presence, error) {
	var p Presence
	var expiry sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT coalesce(generation::text,''),expires_at FROM v2_identity.routing_presence($1,$2,$3,nullif($4,'')::uuid)`, agent, session[:], action, generation).Scan(&p.Generation, &expiry)
	if errors.Is(err, sql.ErrNoRows) {
		if action == "read" {
			return Presence{}, nil
		}
		return Presence{}, ErrConflict
	}
	p.ExpiresAt = expiry.Time.UTC()
	return p, err
}

func (s *Store) SetPresence(ctx context.Context, tenant, agent string, session [32]byte, available bool) (AgentSnapshot, error) {
	if !s.requireSession {
		return s.SetAvailable(ctx, tenant, agent, available)
	}
	if !uuidPattern.MatchString(agent) {
		return AgentSnapshot{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (AgentSnapshot, error) {
		if err := expireOffers(ctx, tx, tenant); err != nil {
			return AgentSnapshot{}, err
		}
		action := "release"
		var live bool
		if available {
			action = "acquire"
			if err := tx.QueryRowContext(ctx, "SELECT v2_identity.routing_session($1,false)", agent).Scan(&live); err != nil {
				return AgentSnapshot{}, err
			}
		}
		p, err := lease(ctx, tx, agent, session, action, "")
		if err != nil {
			return AgentSnapshot{}, err
		}
		snap, err := s.setAvailable(ctx, tx, tenant, agent, available, !live)
		if available && err == nil {
			snap.Presence = &p
		}
		return snap, err
	})
}

func (s *Store) Presence(ctx context.Context, tenant, agent string, session [32]byte) (Presence, error) {
	return s.currentPresence(ctx, tenant, agent, session, "read", "")
}

func (s *Store) Heartbeat(ctx context.Context, tenant, agent string, session [32]byte, generation string) (Presence, error) {
	if !uuidPattern.MatchString(generation) {
		return Presence{}, ErrConflict
	}
	return s.currentPresence(ctx, tenant, agent, session, "renew", generation)
}

func (s *Store) currentPresence(ctx context.Context, tenant, agent string, session [32]byte, action, generation string) (Presence, error) {
	if !s.requireSession || !uuidPattern.MatchString(agent) {
		return Presence{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (Presence, error) {
		var available bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_routing.agent_state WHERE tenant_id=$1 AND agent_id=$2 AND available)`, tenant, agent).Scan(&available); err != nil {
			return Presence{}, err
		}
		if !available {
			if action == "read" {
				return Presence{}, nil
			}
			return Presence{}, ErrConflict
		}
		return lease(ctx, tx, agent, session, action, generation)
	})
}
