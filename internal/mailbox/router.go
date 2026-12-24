package mailbox

import "context"

// resolveTask runs with the store gate held. The Agent workspace uses Router
// interaction IDs. Only the mailbox's durable link may translate them.
func (s *Store) resolveTask(id string) string {
	if s.cfg.Router == nil {
		return id
	}
	for task, work := range s.state.Routed {
		if work == id {
			return task
		}
	}
	return ""
}

// DispatchOne commits the Router link only after enqueue. A lost response
// retries the same deterministic external ID without creating a second task.
func (s *Store) DispatchOne(ctx context.Context) (string, error) {
	if err := s.enter(ctx); err != nil {
		return "", err
	}
	defer s.leave()
	if s.cfg.Router == nil {
		return "", Disabled
	}
	for _, intent := range s.state.Outbox {
		if intent.Kind != "route" || s.state.Routed[intent.Task] != "" {
			continue
		}
		item, err := s.cfg.Router.EnqueueMailbox(ctx, s.cfg.Tenant, s.cfg.Queue, intent.Task)
		if err != nil {
			return "", err
		}
		x := s.copy()
		if x.Routed == nil {
			x.Routed = make(map[string]string)
		}
		x.Routed[intent.Task] = item.ID
		if err := s.commit(x); err != nil {
			return "", err
		}
		return item.ID, nil
	}
	return "", nil
}

func (s *Store) assignment(ctx context.Context, task, agent string) int64 {
	if s.cfg.Router == nil {
		if s.cfg.Assigned(task, agent) {
			return 1
		}
		return 0
	}
	work, owner, e := s.cfg.Router.MailboxWork(ctx, s.cfg.Tenant, s.cfg.Queue, task)
	if e != nil || owner != agent || agent == "" || work.ID != s.state.Routed[task] || (work.State != "active" && work.State != "wrap_up") {
		return 0
	}
	return work.Revision
}
