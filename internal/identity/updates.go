package identity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

// ErrTicket deliberately does not distinguish replay, expiry and wrong audience.
var ErrTicket = errors.New("workspace ticket unavailable")

func (s *Store) IssueUpdate(ctx context.Context, session Session, token, voiceID string) (string, error) {
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	ticket := base64.RawURLEncoding.EncodeToString(nonce[:])
	if err := s.updateTicket(ctx, session, token, voiceID, ticket, true); err != nil {
		return "", err
	}
	return ticket, nil
}

func (s *Store) RedeemUpdate(ctx context.Context, session Session, token, voiceID, ticket string) error {
	if len(ticket) != 43 {
		return ErrTicket
	}
	if nonce, err := base64.RawURLEncoding.Strict().DecodeString(ticket); err != nil || len(nonce) != 32 {
		return ErrTicket
	}
	return s.updateTicket(ctx, session, token, voiceID, ticket, false)
}

func (s *Store) updateTicket(ctx context.Context, session Session, token, voiceID, ticket string, issue bool) error {
	tenant, fingerprint, ok := sessionKey(token)
	if s.principalOnly || !ok || tenant != session.TenantID ||
		(session.Role != "agent" && session.Role != "supervisor") ||
		(voiceID != "" && (session.Role != "agent" || !idPattern.MatchString(voiceID))) {
		return ErrTicket
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setTenant(ctx, tx, tenant); err != nil {
		return err
	}
	digest := sha256.Sum256([]byte(ticket))
	var accepted bool
	err = tx.QueryRowContext(ctx, `SELECT v2_identity.workspace_ticket($1,$2,$3,$4,nullif($5,'')::uuid,$6)`,
		issue, fingerprint[:], session.UserID, session.Role, voiceID, digest[:]).Scan(&accepted)
	if err != nil {
		return err
	}
	if !accepted {
		return ErrTicket
	}
	// Commit the consume before contacting the owner. A failed snapshot
	// request must obtain a new ticket on the next refresh.
	return tx.Commit()
}
