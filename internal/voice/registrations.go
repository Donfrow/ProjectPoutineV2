package voice

import (
	"context"
	"database/sql"
	"encoding/json"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
)

// ObserveRegistrations takes its tenant from the binding, never the switch
// payload. Check the observation again inside the tenant write lock.
func (s *Store) ObserveRegistrations(ctx context.Context, snapshot voicewire.Registrations) error {
	if !snapshot.Valid() {
		return routing.ErrConflict
	}
	b, err := s.resolveBinding(ctx, snapshot.Binding)
	if err != nil {
		return err
	}
	rows, err := json.Marshal(snapshot.Rows)
	if err != nil {
		return err
	}
	_, err = routing.InTenant(ctx, s.db, b.tenant, func(tx *sql.Tx) (bool, error) {
		var applied bool
		if err := tx.QueryRowContext(ctx, `SELECT v2_voice.observe_registrations($1,$2,$3,$4,$5)`,
			b.tenant, b.id, snapshot.Observation, snapshot.At, string(rows)).Scan(&applied); err != nil {
			return false, err
		}
		if !applied {
			return false, routing.ErrConflict
		}
		return true, nil
	})
	return err
}
