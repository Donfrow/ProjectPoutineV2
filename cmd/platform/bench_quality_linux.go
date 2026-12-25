//go:build connectorlab && workbench

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/quality"
	rec "projectpoutinev2/internal/recordingevidence"
)

// Synthetic cases have separate immutable handling identities, a fixed
// original agent and explicit per-case grants to independent reviewers.
var benchReviewLock sync.Mutex

type benchReviewGrant struct {
	Reviewer, Queue string
	Calibrate       bool
}

func readBenchReviewGrant(path string, reviewer, queue string) (benchReviewGrant, bool) {
	raw, err := os.ReadFile(filepath.Join(labRoot, path))
	var grant benchReviewGrant
	if err != nil || reviewer == "" || queue == "" {
		return grant, false
	}
	if string(raw) == reviewer+"/"+queue {
		// The previous fixture's grant never included calibration rights.
		return benchReviewGrant{Reviewer: reviewer, Queue: queue}, true
	}
	ok := json.Unmarshal(raw, &grant) == nil && grant.Reviewer == reviewer && grant.Queue == queue
	return grant, ok
}

func caseUUID(seed string) string {
	b := sha256.Sum256([]byte(seed))
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func benchQuality(app *application, r *http.Request, s identity.Session, t labTenant, args []string) (any, error) {
	denied := rec.ErrUnavailable
	if len(args) < 2 || len(args) > 4 || args[1] == "" || t.ID != s.TenantID || t.Agent == "" || t.Quality == "" {
		return nil, denied
	}
	benchReviewLock.Lock()
	defer benchReviewLock.Unlock()
	current, err := app.identity.Session(r.Context(), tokenFrom(r))
	if err != nil || current != s {
		return nil, denied
	}
	action := args[0]
	seed := t.ID + "/" + args[1] + "/"
	scope := rec.Scope{TenantID: t.ID, TaskID: caseUUID(seed + "task"), LegID: caseUUID(seed + "leg"), SegmentID: caseUUID(seed + "segment"), MediaVersionID: caseUUID(seed + "version")}
	root := filepath.Join(labRoot, "quality", scope.TaskID)
	grantPath := filepath.Join("quality", scope.TaskID, "reviewer")
	target := t.Quality
	if s.UserID == t.QualityPeer || s.Role == "admin" && (action == "grant-peer" || action == "revoke-peer") {
		if t.QualityPeer == "" || t.QualityPeer == t.Quality {
			return nil, denied
		}
		target, grantPath = t.QualityPeer, grantPath+"-peer"
	}
	dir := filepath.Join(root, "media")
	owner, err := rec.NewOwner(dir, time.Now)
	if err != nil {
		return nil, denied
	}
	defer owner.Close()
	now := time.Now().UTC()
	obs := rec.Observation{CheckedAt: now, ValidUntil: now.Add(10 * time.Second)}
	// A repeatable one-second synthetic PCMU signal, never customer audio.
	sample := bytes.Repeat([]byte{0xff, 0xb0, 0xa0, 0xb0, 0x7f, 0x30, 0x20, 0x30}, 1000)
	if s.Role == "admin" && len(args) == 2 {
		switch action {
		case "create":
			seg := rec.Segment{Scope: scope, OriginalQueueID: t.Queue, AgentID: t.Agent, AcceptedSessionID: caseUUID(seed + "accepted"), AcceptanceID: caseUUID(seed + "acceptance"), AcceptedAt: now.Add(-3 * time.Second), StartedAt: now.Add(-2 * time.Second), EndedAt: now.Add(-time.Second)}
			consent := rec.Consent{Scope: scope, Synthetic: true, Granted: true, GrantedAt: seg.StartedAt, Observation: obs}
			if owner.Register(seg, consent, now.Add(24*time.Hour)) != nil || owner.Finalize(scope, sample) != nil {
				return nil, denied
			}
		case "grant", "grant-peer", "grant-calibration", "revoke-calibration":
			prior, exists := readBenchReviewGrant(grantPath, target, t.Queue)
			if (action == "grant-calibration" || action == "revoke-calibration") && !exists {
				return nil, denied
			}
			if action == "revoke-calibration" {
				prior.Calibrate = false
			} else {
				staff, e := app.identity.Staff(r.Context(), s.TenantID)
				if e != nil || !slices.ContainsFunc(staff, func(p identity.Staff) bool { return p.Role == "quality" && p.ID == target }) {
					return nil, denied
				}
				record, e := benchQualityRecord(root, scope, t)
				if e != nil || (action != "grant" && (record.Media.Tombstoned || !record.Consent.Granted || !record.Consent.RevokedAt.IsZero() || !record.Media.RetainedUntil.After(now) || len(record.Audio) == 0)) {
					return nil, denied
				}
				prior = benchReviewGrant{Reviewer: target, Queue: t.Queue, Calibrate: action == "grant-calibration" || exists && prior.Calibrate}
			}
			if fixtureSave(grantPath, prior) != nil {
				return nil, denied
			}
		case "revoke", "revoke-peer":
			if err = os.Remove(filepath.Join(labRoot, grantPath)); err != nil && !os.IsNotExist(err) {
				return nil, denied
			}
		case "purge":
			if err = owner.Purge(scope); err != nil {
				return nil, denied
			}
		case "withdraw-consent":
			if err = owner.RevokeConsent(scope); err != nil {
				return nil, denied
			}
		case "audit":
			return benchQualityAudit(root, scope, t)
		default:
			return nil, denied
		}
		return map[string]any{"action": action, "ok": true}, nil
	}
	reviewer := s.Role == "quality" && s.UserID == target
	if !reviewer && !(s.Role == "agent" && s.UserID == t.Agent) {
		return nil, denied
	}
	req := rec.Request{Scope: scope, SessionID: caseUUID("review-session/" + tokenFrom(r))}
	window := rec.Window{NotBefore: now, ExpiresAt: obs.ValidUntil}
	facts := rec.Facts{Session: rec.Session{TenantID: t.ID, UserID: s.UserID, ID: req.SessionID, Role: rec.Role(s.Role), UserActive: true, Window: window, Observation: obs}, Segment: rec.Segment{Scope: scope}}
	rights := quality.ReviewRights{ViewOwn: true, Dispute: true}
	if reviewer {
		grant, ok := readBenchReviewGrant(grantPath, s.UserID, t.Queue)
		if !ok {
			return nil, denied
		}
		facts.QueueGrant = rec.QueueGrant{TenantID: t.ID, UserID: s.UserID, QueueID: t.Queue, Role: rec.Quality, Window: window, Observation: obs}
		facts.Listen = rec.ListenGrant{TenantID: t.ID, UserID: s.UserID, Allowed: true, Window: window, Observation: obs}
		rights = quality.ReviewRights{Score: true}
		if s.UserID == t.Quality {
			rights = quality.ReviewRights{Publish: true, Score: true, Share: true, Resolve: true, Coach: true, Calibrate: grant.Calibrate}
		}
	}
	owner.SetAccess(facts)
	if action == "listen" && len(args) == 2 {
		audio, e := owner.Play(req)
		if e != nil || !bytes.Equal(audio, sample) {
			return nil, denied
		}
		return map[string]any{"verified": true, "samples": len(audio)}, nil
	}
	reviews, err := quality.NewRecordingReviews(owner, filepath.Join(root, "reviews"))
	if err != nil {
		return nil, denied
	}
	reviews.Grant(req, rights)
	// The client cannot select an evaluator. Agent feedback always addresses
	// the original shared review, never the peer's independent score.
	cmd := quality.ReviewCommand{CardID: caseUUID(seed + "form"), EvaluatorID: target, Action: action}
	var rev int64
	if len(args) >= 3 {
		rev, err = strconv.ParseInt(args[2], 10, 64)
		if err != nil || rev < 0 {
			return nil, denied
		}
	}
	switch action {
	case "calibrate":
		if len(args) != 3 || !rights.Calibrate {
			return nil, denied
		}
		out, e := reviews.Calibrate(req, cmd.CardID, rev)
		if e != nil {
			return nil, denied
		}
		return map[string]any{"version": out.Version, "submissions": out.Submissions, "minimum": out.Minimum, "maximum": out.Maximum, "disagreements": out.Disagreements}, nil
	case "publish", "start":
		if len(args) != 3 {
			return nil, denied
		}
		cmd.Version = rev
		if action == "publish" {
			cmd.Questions = []quality.Question{{ID: "tone", Text: fmt.Sprintf("Version %d. Was the synthetic signal present?", rev+1), Weight: 1}}
		}
	case "view":
		if len(args) != 2 {
			return nil, denied
		}
	case "share", "withdraw", "acknowledge":
		if len(args) != 3 {
			return nil, denied
		}
		cmd.Expected = rev
	case "dispute", "uphold", "accept", "coach", "follow-up":
		if len(args) != 4 {
			return nil, denied
		}
		cmd.Note = args[3]
		cmd.Expected = rev
	case "submit", "save":
		if len(args) != 4 || (args[3] != "yes" && args[3] != "no") {
			return nil, denied
		}
		cmd.Answers = map[string]bool{"tone": args[3] == "yes"}
		cmd.Expected = rev
	default:
		return nil, denied
	}
	out, err := reviews.Apply(req, cmd)
	if err != nil {
		return nil, denied
	}
	return map[string]any{"version": out.Form.Number, "revision": out.Revision, "score": out.Score, "shared": out.Shared, "submitted": out.Submitted, "appeal": out.Dispute, "coaching": out.Coaching.State, "plan": out.Coaching.Plan, "followUp": out.Coaching.FollowUp}, nil
}

type benchRecording struct {
	Segment rec.Segment
	Media   rec.Media
	Consent rec.Consent
	Listens []rec.AuditIdentity
	Audio   []byte
}

func benchQualityRecord(root string, scope rec.Scope, t labTenant) (benchRecording, error) {
	data, _ := json.Marshal(scope)
	raw, err := os.ReadFile(filepath.Join(root, "media", fmt.Sprintf("%x.json", sha256.Sum256(data))))
	var record benchRecording
	if err != nil || json.Unmarshal(raw, &record) != nil || record.Segment.Scope != scope || record.Media.Scope != scope ||
		record.Consent.Scope != scope || record.Segment.AgentID != t.Agent || record.Segment.OriginalQueueID != t.Queue ||
		!record.Media.Synthetic || !record.Media.Finalized || record.Media.Tombstoned && len(record.Audio) != 0 {
		return benchRecording{}, rec.ErrUnavailable
	}
	return record, nil
}

// Restrict the operator projection to counts, scope and actor verification.
// Never return raw media, session IDs, scores, appeal notes or caller data.
func benchQualityAudit(root string, scope rec.Scope, t labTenant) (any, error) {
	record, err := benchQualityRecord(root, scope, t)
	if err != nil {
		return nil, rec.ErrUnavailable
	}
	for _, a := range record.Listens {
		if a.Scope != scope || a.UserID == "" || (a.UserID != t.Quality && a.UserID != t.QualityPeer) || a.Role != rec.Quality || a.OriginalQueueID != t.Queue || a.SessionID == "" || a.At.IsZero() {
			return nil, rec.ErrUnavailable
		}
	}
	var history struct {
		Events []struct {
			Scope                                   rec.Scope
			ActorID, SessionID, Action, EvaluatorID string
			At                                      time.Time
		}
	}
	raw, err := os.ReadFile(filepath.Join(root, "reviews", t.ID+".json"))
	if !os.IsNotExist(err) && (err != nil || json.Unmarshal(raw, &history) != nil) {
		return nil, rec.ErrUnavailable
	}
	for _, e := range history.Events {
		expected, evaluator := t.Quality, t.Quality
		switch e.Action {
		case "dispute", "withdraw", "acknowledge":
			expected = t.Agent
		case "start", "save", "submit":
			if t.QualityPeer != "" && e.ActorID == t.QualityPeer {
				expected, evaluator = t.QualityPeer, t.QualityPeer
			}
		case "publish", "calibrate":
			evaluator = ""
		case "share", "uphold", "accept", "coach", "follow-up":
		default:
			return nil, rec.ErrUnavailable
		}
		if e.Scope != scope || e.ActorID != expected || e.EvaluatorID != evaluator || e.SessionID == "" || e.At.IsZero() {
			return nil, rec.ErrUnavailable
		}
	}
	return map[string]any{"listens": len(record.Listens), "events": len(history.Events), "purged": record.Media.Tombstoned}, nil
}
