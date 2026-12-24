package interactiontools

import (
	"time"
)

// Completion comes only from the trusted resolver after the final leg.
// Layers are pinned effective Enqueue, queue, campaign, then tenant settings.
type Completion struct {
	Revision, Disconnect, Disposition, Channel, Origin              string
	Final, Deferred, Bridged, Consent, AgentReleased, CallerPresent bool
	Layers                                                          [4]Layer
	// DurableSurvey delays post-call planning until ratings are frozen.
	DurableSurvey bool
}
type Workflow struct{ ID, Version string }
type Layer struct {
	Near, Far, Survey []Workflow
	Wrap              map[string][]Workflow
}
type Run struct {
	Workflow                           Workflow
	Trigger, Layer, Operation, Outcome string
}
type Plan struct {
	Revision, Task, Leg, Generation string
	Sequence                        uint64
	Runs                            []Run
	Survey                          string
	Deadline                        time.Time
	ReleaseDeadline                 time.Time
	Answers                         map[string]string
	Reason                          string
	Finalized                       bool
}

func (p *Plan) selectRuns(a Access, c Completion, trigger string) error {
	for i, l := range c.Layers {
		var list []Workflow
		switch trigger {
		case "near_end":
			list = l.Near
		case "far_end":
			list = l.Far
		case "wrap":
			list = l.Wrap[c.Disposition]
		case "survey":
			list = l.Survey
		}
		if len(list) == 0 {
			continue
		}
		if len(list) > 32 {
			return ErrDenied
		}
		seen := map[string]string{}
		for _, w := range list {
			if !key.MatchString(w.ID) || !key.MatchString(w.Version) {
				return ErrDenied
			}
			if ver, ok := seen[w.ID]; ok {
				if ver != w.Version {
					return ErrConflict
				}
				continue
			}
			seen[w.ID] = w.Version
			operation := stable(a.Tenant, a.Interaction, p.Revision, trigger, w.ID, w.Version)
			layer := [4]string{"enqueue", "queue", "campaign", "tenant"}[i]
			p.Runs = append(p.Runs, Run{w, trigger, layer, operation, "pending"})
		}
		break
	}
	return nil
}

// Complete stores one final interaction plan. A held survey precedes other
// post-work. No outbound call or external workflow is launched by this owner.
func (o *Owner) Complete(a Access) (Plan, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.complete(a, "")
}

func (o *Owner) complete(a Access, stop string) (Plan, error) {
	f, s, err := o.load(a)
	c := f.Completion
	if err != nil || f.Role != "service:workflow" || f.State != "Completed" || !c.Final || c.Deferred || !key.MatchString(c.Revision) {
		return Plan{}, ErrDenied
	}
	if s.Final != nil {
		if s.Final.Revision != c.Revision || s.Final.Task != a.Task || s.Final.Leg != a.Leg || s.Final.Generation != a.Generation {
			return Plan{}, ErrConflict
		}
		if err := o.reconcile(a, &s, c, stop); err != nil {
			return Plan{}, err
		}
		return *s.Final, nil
	}
	p := Plan{Revision: c.Revision, Task: a.Task, Leg: a.Leg, Generation: a.Generation, Sequence: uint64(len(s.History)), Survey: "ineligible"}
	if c.eligible() {
		if err := p.selectRuns(a, c, "survey"); err != nil {
			return Plan{}, err
		}
		if len(p.Runs) > 0 {
			p.Survey = "held"
			p.Deadline = o.now().UTC().Add(10 * time.Minute)
			if c.DurableSurvey {
				p.ReleaseDeadline = p.Deadline.Add(5 * time.Minute)
				p.Answers = make(map[string]string)
			}
		}
	}
	count := len(p.Runs)
	if c.Disconnect == "near_end" || c.Disconnect == "far_end" {
		if err := p.selectRuns(a, c, c.Disconnect); err != nil {
			return Plan{}, err
		}
	}
	if c.Disposition != "" {
		if err := p.selectRuns(a, c, "wrap"); err != nil {
			return Plan{}, err
		}
	}
	s.Final = &p
	if !p.ReleaseDeadline.IsZero() {
		s.AfterSurvey = p.Runs[count:]
		p.Runs = p.Runs[:count:count]
	} else {
		p.Finalized = p.Survey != "held"
	}
	if stop != "" {
		if !c.DurableSurvey || stop == "timeout" || !c.agentEndedInbound() {
			return Plan{}, ErrConflict
		}
		s.settle(stop)
	}
	clear(s.Banners)
	if o.save(a, s) != nil {
		return Plan{}, ErrDenied
	}
	return p, nil
}

func (c Completion) eligible() bool {
	return c.agentEndedInbound() && c.Consent && c.CallerPresent
}

func (c Completion) agentEndedInbound() bool {
	return c.Channel == "voice" && c.Origin == "inbound" && c.Disconnect == "near_end" && c.Bridged && c.AgentReleased
}

func (p *Plan) endSurvey(reason string) {
	p.Survey = reason
	for i, r := range p.Runs {
		if r.Trigger == "survey" && (r.Outcome == "pending" || r.Outcome == "claimed") {
			p.Runs[i].Outcome = reason
		}
	}
}

// Admitted work may be observed after restart but is never automatically
// dispatched again. Its original operation must be reconciled via Finish.
func (o *Owner) finalSnapshot(a Access) (snapshot, error) {
	f, s, err := o.load(a)
	p := s.Final
	c := f.Completion
	if err != nil || f.Role != "service:workflow" || f.State != "Completed" || !c.Final || c.Deferred || p == nil || p.Revision != c.Revision || p.Task != a.Task || p.Leg != a.Leg || p.Generation != a.Generation {
		return snapshot{}, ErrDenied
	}
	if err := o.reconcile(a, &s, c, ""); err != nil {
		return snapshot{}, err
	}
	return s, nil
}

// ClaimNext is the sole authority to start one selected workflow.
func (o *Owner) ClaimNext(a Access) (Run, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	s, err := o.finalSnapshot(a)
	if err != nil {
		return Run{}, err
	}
	for i, r := range s.Final.Runs {
		if r.Outcome == "claimed" {
			return Run{}, ErrConflict
		}
		if r.Outcome != "pending" {
			continue
		}
		r.Outcome = "claimed"
		s.Final.Runs[i] = r
		if o.save(a, s) != nil {
			return Run{}, ErrDenied
		}
		return r, nil
	}
	return Run{}, ErrDenied
}

// Finish records one ordered local workflow outcome. Replaying the same
// outcome is safe; a failed run does not block subsequent runs.
func (o *Owner) Finish(a Access, operation, outcome string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	s, err := o.finalSnapshot(a)
	if err != nil || outcome != "complete" && outcome != "failed" {
		return ErrDenied
	}
	p := s.Final
	for i, r := range p.Runs {
		if r.Operation == operation {
			if r.Outcome == outcome {
				return nil
			}
			if r.Outcome != "claimed" {
				return ErrConflict
			}
			p.Runs[i].Outcome = outcome
			if r.Trigger == "survey" {
				if outcome == "failed" && !p.ReleaseDeadline.IsZero() {
					s.settle("failed")
				} else if i+1 == len(p.Runs) || p.Runs[i+1].Trigger != "survey" {
					s.settle("complete")
				}
			}
			return o.save(a, s)
		}
		if r.Outcome == "pending" || r.Outcome == "claimed" {
			return ErrConflict
		}
	}
	return ErrDenied
}
