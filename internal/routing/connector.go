package routing

import (
	"context"
	"database/sql"
)

func (s *Store) ConnectorQueue(ctx context.Context, tenant, queue string) bool {
	if s == nil || !uuidPattern.MatchString(queue) {
		return false
	}
	ok, err := InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (bool, error) {
		var found bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2)`, tenant, queue).Scan(&found)
		return found, err
	})
	return err == nil && ok
}

// ConnectorWork binds a private, content-free routing identity to its queue.
// A read never creates work. The advisory lock in InTenant serializes a replay
// against enqueue and assignment writes, including after a lost commit reply.
func (s *Store) ConnectorWork(ctx context.Context, tenant, queue, channel, task string, create bool) (Interaction, string, error) {
	subject := map[string]string{"whatsapp": "Local WhatsApp", "customapi": "Local Custom API"}[channel]
	if s == nil || subject == "" || !uuidPattern.MatchString(queue) || !mailTask.MatchString(task) {
		return Interaction{}, "", ErrNotFound
	}
	external := channel + ":" + task
	var agent string
	item, err := InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (Interaction, error) {
		if create {
			return enqueue(ctx, tx, tenant, queue, external, subject, nil, false, false, "standard")
		}
		var v Interaction
		err := tx.QueryRowContext(ctx, `SELECT id,state,revision,coalesce(assigned_agent_id::text,'')
   FROM v2_routing.interactions WHERE tenant_id=$1 AND queue_id=$2 AND external_id=$3 AND subject=$4 AND work_kind='standard'`, tenant, queue, external, subject).Scan(&v.ID, &v.State, &v.Revision, &agent)
		return v, err
	})
	return item, agent, err
}

func (s *Store) ConnectorAssigned(ctx context.Context, tenant, queue, channel, task, interaction, agent string) bool {
	if !uuidPattern.MatchString(agent) || !uuidPattern.MatchString(interaction) {
		return false
	}
	work, owner, err := s.ConnectorWork(ctx, tenant, queue, channel, task, false)
	return err == nil && owner == agent && work.ID == interaction && (work.State == "active" || work.State == "wrap_up")
}
