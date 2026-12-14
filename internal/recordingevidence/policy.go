// Package recordingevidence authorizes prospective audit requests for synthetic
// recording segments from trusted session, routing and evidence-owner facts.
package recordingevidence

import (
	"errors"
	"regexp"
	"time"
)

// ErrUnavailable covers missing, malformed, expired and unauthorized evidence.
var ErrUnavailable = errors.New("recording evidence is unavailable")

type Role string

const (
	Agent      Role = "agent"
	Supervisor Role = "supervisor"
	Quality    Role = "quality"
)

type Scope struct {
	TenantID, TaskID, LegID, SegmentID, MediaVersionID string
}

// Request identifies the exact segment under a non-secret authenticated session ID.
type Request struct {
	Scope
	SessionID string
}

// Window is the authoritative validity interval of a current session or grant.
type Window struct {
	NotBefore, ExpiresAt, RevokedAt time.Time
}

const MaxObservationAge = 30 * time.Second

// Observation bounds how long a verifier may rely on facts read from an owner.
type Observation struct {
	CheckedAt, ValidUntil time.Time
}

type Session struct {
	TenantID, UserID, ID string
	Role                 Role
	UserActive           bool
	Window               Window
	Observation          Observation
}

// Segment describes the immutable accepted handling leg and original queue.
type Segment struct {
	Scope
	OriginalQueueID, AgentID, AcceptedSessionID, AcceptanceID string
	AcceptedAt, StartedAt, EndedAt                            time.Time
}

type Consent struct {
	Scope
	Synthetic, Granted   bool
	GrantedAt, RevokedAt time.Time
	Observation          Observation
}

// Media contains owner-controlled availability facts only.
type Media struct {
	Scope
	Synthetic, Private, Finalized, Bound bool
	Archived, PurgePending, Tombstoned   bool
	FinalizedAt, RetainedUntil, PurgedAt time.Time
	Observation                          Observation
}

// AgentAssignment is the Router's current accepted assignment, independent of
// the historical Segment. AcceptanceID identifies the original acceptance.
type AgentAssignment struct {
	TenantID, TaskID, LegID, QueueID string
	AgentID, SessionID, AcceptanceID string
	Current, Accepted                bool
	Observation                      Observation
}

// QueueGrant is explicit visibility for one user, role and queue.
type QueueGrant struct {
	TenantID, UserID, QueueID string
	Role                      Role
	Window                    Window
	Observation               Observation
}

// ListenGrant records the Quality user's separate recording permission.
type ListenGrant struct {
	TenantID, UserID string
	Allowed          bool
	Window           Window
	Observation      Observation
}

// Facts must describe one current authoritative read. Request fields alone
// confer no authority.
type Facts struct {
	Session    Session
	Segment    Segment
	Consent    Consent
	Media      Media
	Assignment AgentAssignment
	QueueGrant QueueGrant
	Listen     ListenGrant
}

// AuditIdentity describes a prospective recording listen audit. The evidence
// owner must reauthorize each use and commit the audit before delivering media.
type AuditIdentity struct {
	Scope
	OriginalQueueID, UserID, SessionID string
	Role                               Role
	At                                 time.Time
}

// Authorize evaluates one synthetic recording listen request. The caller
// supplies the trusted current time and obtains these facts from their owners.
func Authorize(request Request, facts Facts, now time.Time) (AuditIdentity, error) {
	if !validTime(now) || !request.Scope.valid() || !facts.matches(request, now) || !facts.allowed(now) {
		return AuditIdentity{}, ErrUnavailable
	}
	return AuditIdentity{Scope: request.Scope, OriginalQueueID: facts.Segment.OriginalQueueID,
		UserID: facts.Session.UserID, SessionID: facts.Session.ID, Role: facts.Session.Role, At: now.UTC()}, nil
}

func (facts Facts) matches(request Request, now time.Time) bool {
	segment := facts.Segment
	return segment.Scope == request.Scope && segment.valid() && facts.Session.matches(request, now) &&
		facts.Consent.covers(segment, now) && facts.Media.available(segment, now)
}

func (s Session) matches(request Request, now time.Time) bool {
	return validID(s.ID) && validID(s.UserID) && s.UserActive && s.ID == request.SessionID && s.TenantID == request.TenantID &&
		s.Window.current(now) && s.Observation.current(now)
}

func (c Consent) covers(segment Segment, now time.Time) bool {
	return c.Scope == segment.Scope && c.Synthetic && c.Granted && c.RevokedAt.IsZero() && c.Observation.current(now) &&
		validTime(c.GrantedAt) && !c.GrantedAt.After(segment.StartedAt) && !c.GrantedAt.After(c.Observation.CheckedAt)
}

func (m Media) available(segment Segment, now time.Time) bool {
	return m.Scope == segment.Scope && m.Synthetic && m.Private && m.Finalized && m.Bound &&
		!m.Archived && !m.PurgePending && !m.Tombstoned && m.PurgedAt.IsZero() && m.Observation.current(now) &&
		validTime(m.FinalizedAt) && !m.FinalizedAt.Before(segment.EndedAt) && !m.FinalizedAt.After(m.Observation.CheckedAt) &&
		validTime(m.RetainedUntil) && now.Before(m.RetainedUntil)
}

func (facts Facts) allowed(now time.Time) bool {
	session, segment := facts.Session, facts.Segment
	switch session.Role {
	case Agent:
		assignment := facts.Assignment
		return assignment.Current && assignment.Accepted && assignment.Observation.current(now) &&
			!segment.AcceptedAt.After(assignment.Observation.CheckedAt) &&
			assignment.TenantID == segment.TenantID && assignment.TaskID == segment.TaskID && assignment.LegID == segment.LegID &&
			assignment.QueueID == segment.OriginalQueueID && assignment.AcceptanceID == segment.AcceptanceID &&
			assignment.AgentID == segment.AgentID && assignment.AgentID == session.UserID &&
			assignment.SessionID == segment.AcceptedSessionID && assignment.SessionID == session.ID
	case Supervisor:
		return facts.QueueGrant.covers(session, segment.OriginalQueueID, now)
	case Quality:
		return facts.QueueGrant.covers(session, segment.OriginalQueueID, now) && facts.Listen.Allowed &&
			facts.Listen.TenantID == session.TenantID && facts.Listen.UserID == session.UserID &&
			facts.Listen.Window.current(now) && facts.Listen.Observation.current(now)
	default:
		return false
	}
}

func (g QueueGrant) covers(session Session, queue string, now time.Time) bool {
	return g.TenantID == session.TenantID && g.UserID == session.UserID && g.Role == session.Role && g.QueueID == queue &&
		g.Window.current(now) && g.Observation.current(now)
}

func (w Window) current(now time.Time) bool {
	return validTime(w.NotBefore) && validTime(w.ExpiresAt) && w.RevokedAt.IsZero() && !now.Before(w.NotBefore) && now.Before(w.ExpiresAt)
}

func (o Observation) current(now time.Time) bool {
	return validTime(o.CheckedAt) && validTime(o.ValidUntil) && !now.Before(o.CheckedAt) && now.Before(o.ValidUntil) &&
		o.ValidUntil.Sub(o.CheckedAt) <= MaxObservationAge
}

func (s Scope) valid() bool {
	return validID(s.TenantID) && validID(s.TaskID) && validID(s.LegID) && validID(s.SegmentID) && validID(s.MediaVersionID)
}

func (s Segment) valid() bool {
	return validID(s.OriginalQueueID) && validID(s.AgentID) && validID(s.AcceptedSessionID) && validID(s.AcceptanceID) &&
		validTime(s.AcceptedAt) && validTime(s.StartedAt) && validTime(s.EndedAt) &&
		!s.StartedAt.Before(s.AcceptedAt) && s.StartedAt.Before(s.EndedAt)
}

var canonicalID = regexp.MustCompile(`^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

func validID(id string) bool {
	return len(id) == 36 && id != "00000000-0000-0000-0000-000000000000" && canonicalID.MatchString(id)
}

func validTime(at time.Time) bool {
	return !at.IsZero() && at.Unix() >= 0 && at.UTC().Year() <= 9999
}
