package routing

import (
	"context"
	"database/sql"
	"regexp"
)

var mailTask = regexp.MustCompile("^[0-9a-f]{64}$")

// EnqueueMailbox reserves a private namespace for committed mailbox intents.
// The message and its subject stay with the evidence owner.
func (s *Store) EnqueueMailbox(ctx context.Context, tenant, queue, task string) (Interaction, error) {
	if !uuidPattern.MatchString(queue) || !mailTask.MatchString(task) {
		return Interaction{}, ErrNotFound
	}
	return InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (Interaction, error) {
		return enqueue(ctx, tx, tenant, queue, "mailbox:"+task, "Local email", nil, false, false, "standard")
	})
}

// MailboxWork resolves both lifecycle and assignment from the current Router
// record. Missing state cannot grant access or imply terminal closure.
func (s *Store) MailboxWork(ctx context.Context, tenant, queue, task string) (Interaction, string, error) {
	if !uuidPattern.MatchString(queue) || !mailTask.MatchString(task) {
		return Interaction{}, "", ErrNotFound
	}
	var agent string
	item, err := InTenant(ctx, s.db, tenant, func(tx *sql.Tx) (Interaction, error) {
		var v Interaction
		err := tx.QueryRowContext(ctx, `SELECT id,state,revision,COALESCE(assigned_agent_id::text,'')
   FROM v2_routing.interactions WHERE tenant_id=$1 AND queue_id=$2 AND external_id=$3 AND work_kind='standard' AND subject='Local email'`, tenant, queue, "mailbox:"+task).Scan(&v.ID, &v.State, &v.Revision, &agent)
		return v, err
	})
	return item, agent, err
}
