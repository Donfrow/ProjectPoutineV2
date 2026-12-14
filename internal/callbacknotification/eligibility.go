// Package callbacknotification selects pre-notification intents from trusted
// waiting, policy, and schedule facts. It does not run a workflow or record a fire.
package callbacknotification

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"time"
)

const MaxEvidenceAge = 30 * time.Second

type Trigger string

const (
	Position      Trigger = "position"
	EstimatedWait Trigger = "estimated_wait"
)

type State string

const Waiting State = "waiting"

type Scope struct {
	TenantID, QueueID, TaskID, ConversionID string
}

type EvidenceWindow struct {
	AsOf, ExpiresAt time.Time
}

type WaitingSnapshot struct {
	Scope            Scope
	Window           EvidenceWindow
	State            State
	Version          int64
	CustomerEpisode  uint64
	CustomerResumeID string
	Complete, Actual bool
}

type Metrics struct {
	Scope          Scope
	Window         EvidenceWindow
	WaitingVersion int64
	Actual         bool
	Position       int
	WaitAvailable  bool
	WaitMicros     int64 // The unrounded trusted estimate.
}

type Workflow struct {
	TenantID, ID, Channel, Role string
	Revision                    int64
	Approved                    bool
	ScheduleID                  string
	ScheduleRevision            int64
}

type Hours struct {
	TenantID, ScheduleID string
	Revision             int64
	Window               EvidenceWindow
	Open, Complete       bool
	OpenedAt, ClosesAt   time.Time
}

// Watermark is owned by the trusted rule projection. FiredThreshold records
// the lowest fired threshold of this episode, or zero when none has fired.
type Watermark struct {
	Scope              Scope
	RuleID             string
	Trigger            Trigger
	PolicyVersion      int64
	Episode            uint64
	ResumeID           string
	OriginalThreshold  int
	EffectiveThreshold int
	FiredThreshold     int
}

type Rule struct {
	ID, WorkflowID            string
	Trigger                   Trigger
	Version, WorkflowRevision int64
	OriginalThreshold         int
	CurrentThreshold          int
	ContinueAfterPause        bool
	MinutesBeforeClose        int
	Watermark                 Watermark
	Workflow                  Workflow
	Hours                     Hours
}

type ResumeSource string

const CustomerCallLater ResumeSource = "customer_call_later"

// Resume records an actual committed transition. Episode increments caused
// by booked work, platform faults, or no-answer are never interpreted as Call Later.
type Resume struct {
	Scope                  Scope
	ID                     string
	Source                 ResumeSource
	FromEpisode, ToEpisode uint64
	WaitingVersion         int64
	CommittedAt            time.Time
	Verified               bool
}

// Key is stable across config and workflow revision edits. A durable consumer
// can spend this key once. More recent versions in Fence convey authorization.
type Key struct {
	TenantID, ConversionID, RuleID string
	Trigger                        Trigger
	Episode                        uint64
	Threshold                      int
}

type Fence struct {
	Key
	Scope                                                           Scope
	RuleVersion, WaitingVersion, WorkflowRevision, ScheduleRevision int64
	WorkflowID, ScheduleID, CustomerResumeID                        string
}

type Intent struct {
	ID         string
	Fence      Fence
	ValidUntil time.Time
}

// Eligible returns candidates only. All parameters, including now, come from
// authoritative projections or the caller's trusted clock.
func Eligible(waiting WaitingSnapshot, metrics Metrics, rules []Rule, resume *Resume, now time.Time) []Intent {
	if !validTime(now) || !waiting.Scope.valid() || !waiting.Complete || !waiting.Actual || waiting.State != Waiting ||
		waiting.Version < 1 || !validResumeIdentity(waiting.CustomerEpisode, waiting.CustomerResumeID) || !waiting.Window.current(now) ||
		!metrics.Actual || metrics.Scope != waiting.Scope || metrics.WaitingVersion != waiting.Version ||
		!metrics.Window.AsOf.Equal(waiting.Window.AsOf) || !metrics.Window.current(now) || len(rules) == 0 || len(rules) > 2 {
		return nil
	}
	if len(rules) == 2 && (rules[0].ID == rules[1].ID || rules[0].Trigger == rules[1].Trigger) {
		return nil
	}
	var intents []Intent
	for _, rule := range rules {
		intent, ok := rule.intent(waiting, metrics, resume, now)
		if ok {
			intents = append(intents, intent)
		}
	}
	if len(intents) == 2 && intents[0].Fence.Trigger != Position {
		slices.Reverse(intents)
	}
	return intents
}

func (rule Rule) intent(waiting WaitingSnapshot, metrics Metrics, resume *Resume, now time.Time) (Intent, bool) {
	var empty Intent
	if !validID(rule.ID) || rule.Version < 1 || !rule.Trigger.validThreshold(rule.OriginalThreshold) ||
		!rule.Trigger.validThreshold(rule.CurrentThreshold) || !rule.freshWorkflowHours(waiting.Scope.TenantID, now) {
		return empty, false
	}
	threshold, ok := rule.effective(waiting, resume)
	if !ok || !rule.eligibleMetric(metrics, threshold) {
		return empty, false
	}
	closeCutoff := rule.Hours.ClosesAt.Add(-time.Duration(rule.MinutesBeforeClose) * time.Minute)
	validUntil := minTime(closeCutoff, rule.Hours.Window.through(), waiting.Window.through(), metrics.Window.through())
	if !now.Before(validUntil) {
		return empty, false
	}
	key := Key{TenantID: waiting.Scope.TenantID, ConversionID: waiting.Scope.ConversionID,
		RuleID: rule.ID, Trigger: rule.Trigger, Episode: waiting.CustomerEpisode, Threshold: threshold}
	body, _ := json.Marshal(key)
	digest := sha256.Sum256(append([]byte("callback-pre-notification-v1\n"), body...))
	return Intent{ID: hex.EncodeToString(digest[:]), Fence: Fence{Key: key, Scope: waiting.Scope, RuleVersion: rule.Version, WaitingVersion: waiting.Version,
		WorkflowID: rule.WorkflowID, WorkflowRevision: rule.WorkflowRevision, ScheduleID: rule.Workflow.ScheduleID,
		ScheduleRevision: rule.Workflow.ScheduleRevision, CustomerResumeID: waiting.CustomerResumeID}, ValidUntil: validUntil}, true
}

func (rule Rule) freshWorkflowHours(tenant string, now time.Time) bool {
	workflow, hours := rule.Workflow, rule.Hours
	return validID(rule.WorkflowID) && rule.WorkflowRevision > 0 && workflow.Approved && workflow.TenantID == tenant &&
		workflow.ID == rule.WorkflowID && workflow.Revision == rule.WorkflowRevision && workflow.Channel == "digital" && workflow.Role == "callbackAlert" &&
		validID(workflow.ScheduleID) && workflow.ScheduleRevision > 0 && hours.TenantID == tenant && hours.ScheduleID == workflow.ScheduleID &&
		hours.Revision == workflow.ScheduleRevision && hours.Complete && hours.Open && hours.Window.current(now) && validTime(hours.OpenedAt) &&
		validTime(hours.ClosesAt) && !hours.Window.AsOf.Before(hours.OpenedAt) && hours.Window.AsOf.Before(hours.ClosesAt) &&
		!now.Before(hours.OpenedAt) && now.Before(hours.ClosesAt) && rule.MinutesBeforeClose >= 0 && rule.MinutesBeforeClose <= 1440
}

func (rule Rule) effective(waiting WaitingSnapshot, resume *Resume) (int, bool) {
	water := rule.Watermark
	if water.Scope != waiting.Scope || water.RuleID != rule.ID || water.Trigger != rule.Trigger || water.PolicyVersion != rule.Version ||
		water.OriginalThreshold != rule.OriginalThreshold ||
		!validResumeIdentity(water.Episode, water.ResumeID) || !rule.Trigger.validThreshold(water.EffectiveThreshold) ||
		water.EffectiveThreshold > rule.OriginalThreshold || (water.FiredThreshold != 0 &&
		(!rule.Trigger.validThreshold(water.FiredThreshold) || water.FiredThreshold > rule.OriginalThreshold || water.FiredThreshold < water.EffectiveThreshold)) {
		return 0, false
	}
	threshold := water.EffectiveThreshold
	if water.Episode == waiting.CustomerEpisode {
		return threshold, water.ResumeID == waiting.CustomerResumeID && threshold <= rule.CurrentThreshold &&
			(water.FiredThreshold == 0 || threshold < water.FiredThreshold)
	}
	if !resume.matches(waiting, water.Episode) {
		return 0, false
	}
	if !rule.ContinueAfterPause {
		threshold = rule.OriginalThreshold
	}
	return threshold, threshold <= rule.CurrentThreshold
}

func (resume *Resume) matches(waiting WaitingSnapshot, previous uint64) bool {
	return resume != nil && resume.Verified && resume.Scope == waiting.Scope && resume.Source == CustomerCallLater &&
		resume.ID == waiting.CustomerResumeID && validID(resume.ID) && resume.FromEpisode == previous &&
		waiting.CustomerEpisode > previous && waiting.CustomerEpisode-previous == 1 && resume.ToEpisode == waiting.CustomerEpisode &&
		resume.WaitingVersion > 0 && resume.WaitingVersion <= waiting.Version && validTime(resume.CommittedAt) && !resume.CommittedAt.After(waiting.Window.AsOf)
}

func (rule Rule) eligibleMetric(metrics Metrics, threshold int) bool {
	switch rule.Trigger {
	case Position:
		return metrics.Position > 0 && metrics.Position <= threshold
	case EstimatedWait:
		return metrics.WaitAvailable && metrics.WaitMicros >= 0 && metrics.WaitMicros <= int64(threshold)*int64(time.Minute/time.Microsecond)
	default:
		return false
	}
}

func (trigger Trigger) validThreshold(value int) bool {
	return value > 0 && ((trigger == Position && value <= 10_000) || (trigger == EstimatedWait && value <= 1440))
}

func (scope Scope) valid() bool {
	return validID(scope.TenantID) && validID(scope.QueueID) && validID(scope.TaskID) && validID(scope.ConversionID)
}

func validResumeIdentity(episode uint64, id string) bool {
	return (episode == 0 && id == "") || (episode > 0 && validID(id))
}

func (window EvidenceWindow) current(now time.Time) bool {
	return validTime(window.AsOf) && validTime(window.ExpiresAt) && !window.AsOf.After(now) && now.Before(window.through())
}

func (window EvidenceWindow) through() time.Time {
	return minTime(window.ExpiresAt, window.AsOf.Add(MaxEvidenceAge))
}

func minTime(first time.Time, rest ...time.Time) time.Time {
	for _, candidate := range rest {
		if candidate.Before(first) {
			first = candidate
		}
	}
	return first
}

var canonicalUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func validID(id string) bool {
	return len(id) == 36 && id != "00000000-0000-0000-0000-000000000000" && canonicalUUID.MatchString(id)
}

func validTime(value time.Time) bool {
	return value.Location() == time.UTC && value.UnixMicro() > 0 && value.Year() <= 9999 && value.Nanosecond()%1000 == 0
}
