//go:build connectorlab

package mailbox

import "context"

// LabReply looks up a previous attempt without opening an SMTP connection.
func (s *Store) LabReply(ctx context.Context, tenant, agent, task, request string) (string, string, error) {
	if err := s.enter(ctx); err != nil {
		return "", "", err
	}
	defer s.leave()
	task = s.resolveTask(task)
	if tenant != s.cfg.Tenant || s.assignment(ctx, task, agent) == 0 {
		return "", "", Denied
	}
	r, ok := s.state.Replies[digest(task, agent, request)]
	if !ok {
		return "", "", Denied
	}
	return r.MessageID, r.Status, nil
}
