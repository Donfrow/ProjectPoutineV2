package main

import "time"

const qaReceiveClockTolerance = 2 * time.Millisecond

// Only the fixture's recipient consumer owns the permit and its SIP state.
type qaRecipientPermit struct {
	attempt, callID      string
	armedAt, cutoff, due time.Time
	beforeAdmission      func(qaCallbackArrival)
	authorize            func(qaCallbackSIPRequest, qaCallbackArrival) string
	authorityUsed        bool
	decisions            []qaRecipientDecision
	accepted             bool
}

type qaRecipientDecision struct {
	arrival qaCallbackArrival
	at      time.Time
	reason  string
}

func qaNewRecipientPermit(attempt, callID string, armedAt, deadline time.Time) *qaRecipientPermit {
	cutoff := time.UnixMicro(deadline.UnixMicro())
	return &qaRecipientPermit{
		attempt: attempt, callID: callID, armedAt: armedAt, cutoff: cutoff,
		due: armedAt.Add(cutoff.Sub(armedAt.Round(0))),
	}
}

func (p *qaRecipientPermit) stableClock(sample time.Time) bool {
	wallElapsed := sample.Round(0).Sub(p.armedAt.Round(0))
	monoElapsed := sample.Sub(p.armedAt)
	return !sample.IsZero() && monoElapsed >= 0 && (wallElapsed-monoElapsed).Abs() <= qaReceiveClockTolerance
}

func (p *qaRecipientPermit) beforeCutoff(sample time.Time) bool {
	return sample.Before(p.due) && sample.Before(p.cutoff)
}

func (p *qaRecipientPermit) admit(request qaCallbackSIPRequest, arrival qaCallbackArrival) bool {
	if p.beforeAdmission != nil {
		p.beforeAdmission(arrival)
	}
	// The clock sample authorizes the logical transition after all request and
	// socket checks. This consumer serializes admission, cache and dialog state.
	now := time.Now()
	decision := qaRecipientDecision{arrival: arrival, at: now}
	switch {
	case request.attempt != p.attempt || request.callID != p.callID:
		decision.reason = "wrong-permit"
	case p.accepted:
		decision.reason = "permit-used"
	case !p.stableClock(arrival.readAt) || !p.stableClock(now) ||
		arrival.at.Before(p.armedAt) || arrival.at.After(arrival.readAt) || arrival.readAt.After(now):
		decision.reason = "invalid-clock"
	case !arrival.at.Before(p.cutoff):
		decision.reason = "late-arrival"
	case !p.beforeCutoff(now):
		decision.reason = "late-admission"
	case p.authorize != nil:
		if p.authorityUsed {
			decision.reason = "native-admission-fenced"
			break
		}
		p.authorityUsed = true
		decision.reason = p.authorize(request, arrival)
		decision.at = time.Now()
		if decision.reason == "accepted" && (!p.stableClock(decision.at) || !p.beforeCutoff(decision.at)) {
			decision.reason = "native-admission-result-too-late"
		}
	default:
		decision.reason = "accepted"
	}
	p.accepted = p.accepted || decision.reason == "accepted"
	p.decisions = append(p.decisions, decision)
	return decision.reason == "accepted"
}
