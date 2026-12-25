package mailbox

import "context"

// LookupReply reads a saved result without opening an SMTP connection. Only
// the original sender, while assigned to this work, can recover its receipt.
func (s *Store) LookupReply(ctx context.Context, tenant, agent, task, request string) (string, string, error) {
	if err := s.enter(ctx); err != nil {
		return "", "", err
	}
	defer s.leave()
	task = s.resolveTask(task)
	if tenant != s.cfg.Tenant || !key.MatchString(request) || task == "" || s.assignment(ctx, task, agent) == 0 {
		return "", "", Denied
	}
	r, ok := s.state.Replies[digest(task, agent, request)]
	if !ok || r.Actor != agent || r.Task != task || r.RequestID != request {
		return "", "", Denied
	}
	return r.MessageID, r.Status, nil
}

func (x snapshot) pendingDelivery(task string) bool {
	for _, r := range x.Replies {
		if r.Task == task && r.Status == "unknown" {
			return true
		}
	}
	return false
}
