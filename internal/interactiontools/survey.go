package interactiontools

import "encoding/json"

// settle freezes ratings and publishes post-call work in the same snapshot.
// Pinned definitions survive a restart or a configuration change. Operation
// identities bind downstream retries to exactly this frozen set of answers.
func (s *snapshot) settle(reason string) {
	p := s.Final
	if reason == "complete" {
		p.Survey = "released"
	} else {
		p.endSurvey("ended")
	}
	p.Reason = reason
	p.Finalized = true
	if len(s.AfterSurvey) > 0 {
		encoded, _ := json.Marshal(p.Answers)
		for _, run := range s.AfterSurvey {
			run.Operation = stable(run.Operation, p.Leg, p.Generation, string(encoded), reason)
			p.Runs = append(p.Runs, run)
		}
		s.AfterSurvey = nil
	}
}

// Every read, claim, write and finish checks the persisted deadline. The
// caller's media watchdog must also enforce ReleaseDeadline during an outage.
func (o *Owner) reconcile(a Access, s *snapshot, c Completion, stop string) error {
	p := s.Final
	if p.Survey != "held" {
		if stop != "" && p.Reason != stop {
			return ErrConflict
		}
		return nil
	}
	if stop != "" && p.ReleaseDeadline.IsZero() {
		return ErrDenied
	}
	reason := stop
	switch {
	case !o.now().Before(p.Deadline):
		reason = "timeout"
	case !c.CallerPresent:
		reason = "abandoned"
	case !c.eligible():
		reason = "ineligible"
	case stop == "timeout":
		return ErrConflict
	}
	if reason == "" {
		return nil
	}
	s.settle(reason)
	return o.save(a, *s)
}

// EndSurvey also records a terminal outcome for an end that arrives before
// the start. Only the trusted final-leg workflow owner can cancel the hold.
func (o *Owner) EndSurvey(a Access, reason string) error {
	switch reason {
	case "abandoned", "failed", "uncertain", "timeout":
	default:
		return ErrDenied
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	_, err := o.complete(a, reason)
	return err
}

// Answer accepts only a single synthetic 1–5 rating per question. A replay
// of the same rating is harmless while its survey is claimed. Never store
// unbounded text, raw media or protected digits in this local snapshot.
func (o *Owner) Answer(a Access, operation, question, value string) error {
	if !key.MatchString(question) || len(value) != 1 || value[0] < '1' || value[0] > '5' {
		return ErrDenied
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	s, err := o.finalSnapshot(a)
	if err != nil {
		return err
	}
	p := s.Final
	if p.Survey != "held" || p.ReleaseDeadline.IsZero() || p.Answers == nil {
		return ErrConflict
	}
	for _, run := range p.Runs {
		if run.Trigger != "survey" || run.Operation != operation || run.Outcome != "claimed" {
			continue
		}
		if old, ok := p.Answers[question]; ok {
			if old != value {
				return ErrConflict
			}
			return nil
		}
		if len(p.Answers) >= 32 {
			return ErrDenied
		}
		p.Answers[question] = value
		return o.save(a, s)
	}
	return ErrConflict
}
