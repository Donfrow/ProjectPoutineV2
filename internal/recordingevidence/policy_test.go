package recordingevidence_test

import (
	"testing"
	"time"

	"projectpoutinev2/internal/recordingevidence"
)

const (
	tenant      = "00000000-0000-4000-8000-000000000001"
	otherTenant = "00000000-0000-4000-8000-000000000002"
	task        = "00000000-0000-4000-8000-000000000003"
	leg         = "00000000-0000-4000-8000-000000000004"
	segment     = "00000000-0000-4000-8000-000000000005"
	original    = "00000000-0000-4000-8000-000000000006"
	transferred = "00000000-0000-4000-8000-000000000007"
	agent       = "00000000-0000-4000-8000-000000000008"
	reviewer    = "00000000-0000-4000-8000-000000000009"
	first       = "00000000-0000-4000-8000-000000000010"
	second      = "00000000-0000-4000-8000-000000000011"
	acceptance  = "00000000-0000-4000-8000-000000000012"
	other       = "00000000-0000-4000-8000-000000000013"
	version     = "00000000-0000-4000-8000-000000000014"
)

func recordingFixture(role recordingevidence.Role) (recordingevidence.Request, recordingevidence.Facts, time.Time) {
	now := time.Date(2025, time.May, 3, 12, 0, 0, 0, time.UTC)
	scope := recordingevidence.Scope{TenantID: tenant, TaskID: task, LegID: leg, SegmentID: segment, MediaVersionID: version}
	window := recordingevidence.Window{NotBefore: now.Add(-time.Hour), ExpiresAt: now.Add(time.Hour)}
	observed := recordingevidence.Observation{CheckedAt: now.Add(-time.Second), ValidUntil: now.Add(10 * time.Second)}
	user, sessionID := agent, first
	if role != recordingevidence.Agent {
		user, sessionID = reviewer, second
	}
	return recordingevidence.Request{Scope: scope, SessionID: sessionID}, recordingevidence.Facts{
		Session: recordingevidence.Session{TenantID: tenant, UserID: user, ID: sessionID, Role: role, UserActive: true, Window: window, Observation: observed},
		Segment: recordingevidence.Segment{Scope: scope, OriginalQueueID: original, AgentID: agent, AcceptedSessionID: first,
			AcceptanceID: acceptance, AcceptedAt: now.Add(-20 * time.Minute), StartedAt: now.Add(-19 * time.Minute), EndedAt: now.Add(-5 * time.Minute)},
		Consent: recordingevidence.Consent{Scope: scope, Synthetic: true, Granted: true, GrantedAt: now.Add(-19 * time.Minute), Observation: observed},
		Media: recordingevidence.Media{Scope: scope, Synthetic: true, Private: true, Finalized: true, Bound: true,
			FinalizedAt: now.Add(-4 * time.Minute), RetainedUntil: now.Add(24 * time.Hour), Observation: observed},
		Assignment: recordingevidence.AgentAssignment{TenantID: tenant, TaskID: task, LegID: leg, QueueID: original,
			AgentID: agent, SessionID: first, AcceptanceID: acceptance, Current: true, Accepted: true, Observation: observed},
		QueueGrant: recordingevidence.QueueGrant{TenantID: tenant, UserID: user, QueueID: original, Role: role, Window: window, Observation: observed},
		Listen:     recordingevidence.ListenGrant{TenantID: tenant, UserID: user, Allowed: true, Window: window, Observation: observed},
	}, now
}

func TestAuthorizeExactRecordingAuditIdentity(t *testing.T) {
	for _, role := range []recordingevidence.Role{recordingevidence.Agent, recordingevidence.Supervisor, recordingevidence.Quality} {
		t.Run(string(role), func(t *testing.T) {
			req, facts, now := recordingFixture(role)
			if role != recordingevidence.Agent {
				// Historic queue visibility survives loss of the original assignment.
				facts.Assignment = recordingevidence.AgentAssignment{}
			}
			got, err := recordingevidence.Authorize(req, facts, now)
			want := recordingevidence.AuditIdentity{Scope: req.Scope, OriginalQueueID: original, UserID: facts.Session.UserID,
				SessionID: req.SessionID, Role: role, At: now}
			if err != nil || got != want {
				t.Fatalf("authorize returned %+v, %v; want %+v", got, err, want)
			}
			if again, err := recordingevidence.Authorize(req, facts, now); err != nil || again != got {
				t.Fatal("identical facts and clock did not give the identical audit identity")
			}
		})
	}
}

func TestAuthorizeDeniesUnsupportedRolesAndWrongScope(t *testing.T) {
	for _, role := range []recordingevidence.Role{"admin", "reporting", "operator", "service", "public", "prompt", "", "Quality"} {
		t.Run("role="+string(role), func(t *testing.T) {
			req, facts, now := recordingFixture(role)
			assertDenied(t, req, facts, now)
		})
	}
	cases := []struct {
		name   string
		change func(*recordingevidence.Request, *recordingevidence.Facts)
	}{
		{"other tenant", func(req *recordingevidence.Request, _ *recordingevidence.Facts) { req.TenantID = otherTenant }},
		{"other task", func(req *recordingevidence.Request, _ *recordingevidence.Facts) { req.TaskID = other }},
		{"other leg", func(req *recordingevidence.Request, _ *recordingevidence.Facts) { req.LegID = other }},
		{"other segment", func(req *recordingevidence.Request, _ *recordingevidence.Facts) { req.SegmentID = other }},
		{"other media version", func(req *recordingevidence.Request, _ *recordingevidence.Facts) { req.MediaVersionID = other }},
		{"wrong session", func(req *recordingevidence.Request, _ *recordingevidence.Facts) { req.SessionID = first }},
		{"wrong media leg", func(_ *recordingevidence.Request, facts *recordingevidence.Facts) { facts.Media.LegID = other }},
		{"wrong finalized version", func(_ *recordingevidence.Request, facts *recordingevidence.Facts) { facts.Media.MediaVersionID = other }},
		{"wrong consent segment", func(_ *recordingevidence.Request, facts *recordingevidence.Facts) { facts.Consent.SegmentID = other }},
		{"wrong role grant", func(_ *recordingevidence.Request, facts *recordingevidence.Facts) {
			facts.QueueGrant.Role = recordingevidence.Supervisor
		}},
		{"wrong queue subject", func(_ *recordingevidence.Request, facts *recordingevidence.Facts) { facts.QueueGrant.UserID = agent }},
		{"wrong listen tenant", func(_ *recordingevidence.Request, facts *recordingevidence.Facts) {
			facts.Listen.TenantID = otherTenant
		}},
		{"wrong listen subject", func(_ *recordingevidence.Request, facts *recordingevidence.Facts) { facts.Listen.UserID = other }},
		{"no listen permission", func(_ *recordingevidence.Request, facts *recordingevidence.Facts) { facts.Listen.Allowed = false }},
		{"no queue visibility", func(_ *recordingevidence.Request, facts *recordingevidence.Facts) {
			facts.QueueGrant = recordingevidence.QueueGrant{}
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			req, facts, now := recordingFixture(recordingevidence.Quality)
			test.change(&req, &facts)
			assertDenied(t, req, facts, now)
		})
	}
}

func TestAuthorizeTransferPreservesOriginalSegmentScope(t *testing.T) {
	req, facts, now := recordingFixture(recordingevidence.Agent)
	facts.Assignment.LegID = other
	facts.Assignment.QueueID = transferred
	assertDenied(t, req, facts, now)

	req, facts, now = recordingFixture(recordingevidence.Agent)
	req.SessionID = second
	facts.Session.ID = second
	facts.Assignment.SessionID = second
	assertDenied(t, req, facts, now)

	req, facts, now = recordingFixture(recordingevidence.Agent)
	facts.Assignment.AcceptanceID = other
	assertDenied(t, req, facts, now)

	for _, role := range []recordingevidence.Role{recordingevidence.Supervisor, recordingevidence.Quality} {
		req, facts, now = recordingFixture(role)
		facts.Assignment.LegID = other
		facts.Assignment.QueueID = transferred
		if result, err := recordingevidence.Authorize(req, facts, now); err != nil || result.OriginalQueueID != original {
			t.Fatalf("original segment queue grant was lost on transfer, role %s: %v", role, err)
		}
		facts.QueueGrant.QueueID = transferred
		assertDenied(t, req, facts, now)
	}
}

func TestAuthorizeRechecksSessionConsentAndRetention(t *testing.T) {
	cases := []struct {
		name   string
		change func(*recordingevidence.Facts, time.Time)
	}{
		{"deactivated user", func(f *recordingevidence.Facts, _ time.Time) { f.Session.UserActive = false }},
		{"revoked session", func(f *recordingevidence.Facts, now time.Time) { f.Session.Window.RevokedAt = now }},
		{"expired session", func(f *recordingevidence.Facts, now time.Time) { f.Session.Window.ExpiresAt = now }},
		{"future session", func(f *recordingevidence.Facts, now time.Time) { f.Session.Window.NotBefore = now.Add(time.Second) }},
		{"revoked queue grant", func(f *recordingevidence.Facts, now time.Time) { f.QueueGrant.Window.RevokedAt = now }},
		{"expired queue grant", func(f *recordingevidence.Facts, now time.Time) { f.QueueGrant.Window.ExpiresAt = now }},
		{"revoked listen grant", func(f *recordingevidence.Facts, now time.Time) { f.Listen.Window.RevokedAt = now }},
		{"expired listen grant", func(f *recordingevidence.Facts, now time.Time) { f.Listen.Window.ExpiresAt = now }},
		{"stale identity", func(f *recordingevidence.Facts, now time.Time) { f.Session.Observation.ValidUntil = now }},
		{"stale quality queue", func(f *recordingevidence.Facts, now time.Time) { f.QueueGrant.Observation.ValidUntil = now }},
		{"stale listen permission", func(f *recordingevidence.Facts, now time.Time) { f.Listen.Observation.ValidUntil = now }},
		{"stale consent", func(f *recordingevidence.Facts, now time.Time) { f.Consent.Observation.ValidUntil = now }},
		{"stale finalization", func(f *recordingevidence.Facts, now time.Time) { f.Media.Observation.ValidUntil = now }},
		{"unbounded observation", func(f *recordingevidence.Facts, now time.Time) { f.Media.Observation.ValidUntil = now.Add(time.Minute) }},
		{"consent missing", func(f *recordingevidence.Facts, _ time.Time) { f.Consent.Granted = false }},
		{"consent revoked", func(f *recordingevidence.Facts, now time.Time) { f.Consent.RevokedAt = now }},
		{"consent after recording start", func(f *recordingevidence.Facts, now time.Time) { f.Consent.GrantedAt = now }},
		{"consent for real media", func(f *recordingevidence.Facts, _ time.Time) { f.Consent.Synthetic = false }},
		{"non-synthetic media", func(f *recordingevidence.Facts, _ time.Time) { f.Media.Synthetic = false }},
		{"non-private media", func(f *recordingevidence.Facts, _ time.Time) { f.Media.Private = false }},
		{"unbound media", func(f *recordingevidence.Facts, _ time.Time) { f.Media.Bound = false }},
		{"archived media", func(f *recordingevidence.Facts, _ time.Time) { f.Media.Archived = true }},
		{"purge pending", func(f *recordingevidence.Facts, _ time.Time) { f.Media.PurgePending = true }},
		{"tombstoned media", func(f *recordingevidence.Facts, _ time.Time) { f.Media.Tombstoned = true }},
		{"unfinalized media", func(f *recordingevidence.Facts, _ time.Time) { f.Media.Finalized = false }},
		{"finalized before segment end", func(f *recordingevidence.Facts, _ time.Time) { f.Media.FinalizedAt = f.Segment.StartedAt }},
		{"future finalization", func(f *recordingevidence.Facts, now time.Time) { f.Media.FinalizedAt = now.Add(time.Second) }},
		{"expired media", func(f *recordingevidence.Facts, now time.Time) { f.Media.RetainedUntil = now }},
		{"purged media", func(f *recordingevidence.Facts, now time.Time) { f.Media.PurgedAt = now }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			req, facts, now := recordingFixture(recordingevidence.Quality)
			if _, err := recordingevidence.Authorize(req, facts, now); err != nil {
				t.Fatal(err)
			}
			test.change(&facts, now)
			assertDenied(t, req, facts, now)
		})
	}
}

func TestAuthorizeRequiresAcceptedCurrentAssignmentAndValidIdentity(t *testing.T) {
	req, facts, now := recordingFixture(recordingevidence.Agent)
	facts.Assignment.Accepted = false
	assertDenied(t, req, facts, now)
	facts.Assignment.Accepted, facts.Assignment.Current = true, false
	assertDenied(t, req, facts, now)
	facts.Assignment.Current = true
	facts.Assignment.Observation.ValidUntil = now
	assertDenied(t, req, facts, now)

	req, facts, now = recordingFixture(recordingevidence.Agent)
	req.Scope.SegmentID = "00000000-0000-0000-0000-000000000000"
	facts.Segment.Scope = req.Scope
	facts.Consent.Scope = req.Scope
	facts.Media.Scope = req.Scope
	assertDenied(t, req, facts, now)

	req, facts, _ = recordingFixture(recordingevidence.Agent)
	assertDenied(t, req, facts, time.Time{})
}

func assertDenied(t *testing.T, req recordingevidence.Request, facts recordingevidence.Facts, now time.Time) {
	t.Helper()
	if got, err := recordingevidence.Authorize(req, facts, now); err != recordingevidence.ErrUnavailable || got != (recordingevidence.AuditIdentity{}) {
		t.Fatalf("want opaque denial with no audit identity, got %+v, %v", got, err)
	}
}
