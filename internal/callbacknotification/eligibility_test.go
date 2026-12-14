package callbacknotification

import (
	"fmt"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)

func id(n int) string { return fmt.Sprintf("%08x-0000-0000-0000-000000000001", n) }

func notificationFixture(trigger Trigger, threshold int) (WaitingSnapshot, Metrics, Rule) {
	scope := Scope{TenantID: id(1), QueueID: id(2), TaskID: id(3), ConversionID: id(4)}
	window := EvidenceWindow{AsOf: testNow.Add(-time.Second), ExpiresAt: testNow.Add(10 * time.Second)}
	waiting := WaitingSnapshot{Scope: scope, Window: window, State: Waiting, Version: 7, Complete: true, Actual: true}
	metrics := Metrics{Scope: scope, Window: window, WaitingVersion: waiting.Version, Actual: true, Position: 1, WaitAvailable: true}
	rule := Rule{ID: id(5), Trigger: trigger, Version: 4, WorkflowID: id(6), WorkflowRevision: 3, OriginalThreshold: threshold, CurrentThreshold: threshold,
		Watermark: Watermark{Scope: scope, RuleID: id(5), Trigger: trigger, PolicyVersion: 4, OriginalThreshold: threshold, EffectiveThreshold: threshold},
		Workflow: Workflow{TenantID: scope.TenantID, ID: id(6), Channel: "digital", Role: "callbackAlert", Revision: 3, Approved: true,
			ScheduleID: id(7), ScheduleRevision: 2},
		Hours: Hours{TenantID: scope.TenantID, ScheduleID: id(7), Revision: 2, Window: window, Open: true, Complete: true,
			OpenedAt: testNow.Add(-time.Hour), ClosesAt: testNow.Add(time.Hour)}}
	return waiting, metrics, rule
}

func TestEligibilityUsesSeparateExactUnitsAndStableOrdering(t *testing.T) {
	waiting, metrics, position := notificationFixture(Position, 10_000)
	_, _, wait := notificationFixture(EstimatedWait, 1440)
	wait.ID, wait.Watermark.RuleID = id(8), id(8)
	metrics.Position, metrics.WaitMicros = 10_000, int64(1440*time.Minute/time.Microsecond)
	result := Eligible(waiting, metrics, []Rule{wait, position}, nil, testNow)
	if len(result) != 2 || result[0].Fence.Trigger != Position || result[1].Fence.Trigger != EstimatedWait ||
		result[0].ID == result[1].ID || result[0].Fence.WaitingVersion != waiting.Version || !result[0].ValidUntil.Equal(waiting.Window.ExpiresAt) {
		t.Fatalf("exact independent threshold candidates not retained: %+v", result)
	}
	metrics.WaitMicros++
	if got := Eligible(waiting, metrics, []Rule{wait, position}, nil, testNow); len(got) != 1 || got[0].ID != result[0].ID {
		t.Fatal("wait over the exact threshold affected the independent position intent")
	}
	metrics.Position, metrics.WaitMicros = 0, 0
	if got := Eligible(waiting, metrics, []Rule{position, wait}, nil, testNow); len(got) != 1 || got[0].ID != result[1].ID {
		t.Fatal("zero estimated wait and invalid zero position were mishandled")
	}
	metrics.Position, metrics.WaitAvailable = 1, false
	if got := Eligible(waiting, metrics, []Rule{position, wait}, nil, testNow); len(got) != 1 || got[0].ID != result[0].ID {
		t.Fatal("an unavailable estimate suppressed the valid position intent")
	}
}

func TestEligibilityUsesOwnerLowWaterAcrossEdits(t *testing.T) {
	waiting, metrics, rule := notificationFixture(Position, 9)
	rule.Watermark.EffectiveThreshold = 4
	metrics.Position = 5
	if got := Eligible(waiting, metrics, []Rule{rule}, nil, testNow); len(got) != 0 {
		t.Fatal("raising an unfired lower threshold reminted a candidate")
	}
	metrics.Position = 4
	first := Eligible(waiting, metrics, []Rule{rule}, nil, testNow)
	if len(first) != 1 || first[0].Fence.Threshold != 4 {
		t.Fatal("policy owner low-water was not used as the exact candidate threshold")
	}
	rule.Version, rule.Watermark.PolicyVersion = 5, 5
	rule.WorkflowRevision, rule.Workflow.Revision = 8, 8
	rule.CurrentThreshold = 10
	edited := Eligible(waiting, metrics, []Rule{rule}, nil, testNow)
	if len(edited) != 1 || edited[0].ID != first[0].ID || edited[0].Fence == first[0].Fence {
		t.Fatal("editing changed the spend key or left stale authorization versions")
	}
	rule.Watermark.FiredThreshold = 4
	if got := Eligible(waiting, metrics, []Rule{rule}, nil, testNow); len(got) != 0 {
		t.Fatal("an already fired threshold was eligible after an edit")
	}
	rule.Watermark.EffectiveThreshold = 3
	metrics.Position = 3
	if got := Eligible(waiting, metrics, []Rule{rule}, nil, testNow); len(got) != 1 || got[0].ID == first[0].ID {
		t.Fatal("a genuine lower effective threshold did not create a distinct candidate")
	}
}

func TestOnlyVerifiedCustomerCallLaterMayAdvanceEpisode(t *testing.T) {
	waiting, metrics, rule := notificationFixture(Position, 9)
	rule.Watermark.EffectiveThreshold, rule.Watermark.FiredThreshold = 4, 4
	waiting.CustomerEpisode, waiting.CustomerResumeID = 1, id(9)
	resume := Resume{Scope: waiting.Scope, ID: waiting.CustomerResumeID, Source: CustomerCallLater, FromEpisode: 0, ToEpisode: 1,
		WaitingVersion: waiting.Version, CommittedAt: waiting.Window.AsOf, Verified: true}
	for _, source := range []ResumeSource{"platform_fault", "booked", "callback_unreachable"} {
		changed := resume
		changed.Source = source
		if got := Eligible(waiting, metrics, []Rule{rule}, &changed, testNow); len(got) != 0 {
			t.Fatalf("%s promoted a customer episode", source)
		}
	}
	for _, verified := range []bool{false, true} {
		changed := resume
		changed.Verified = verified
		changed.ID = id(10)
		if got := Eligible(waiting, metrics, []Rule{rule}, &changed, testNow); len(got) != 0 {
			t.Fatal("mismatched resume token promoted a customer episode")
		}
	}
	reset := Eligible(waiting, metrics, []Rule{rule}, &resume, testNow)
	if len(reset) != 1 || reset[0].Fence.Threshold != 9 || reset[0].Fence.Episode != 1 || reset[0].Fence.CustomerResumeID != resume.ID {
		t.Fatalf("verified customer Call Later did not restore the original threshold: %+v", reset)
	}
	rule.ContinueAfterPause = true
	continued := Eligible(waiting, metrics, []Rule{rule}, &resume, testNow)
	if len(continued) != 1 || continued[0].Fence.Threshold != 4 {
		t.Fatalf("verified customer Call Later did not carry the effective threshold: %+v", continued)
	}
	rule.Watermark.Episode, rule.Watermark.ResumeID = 1, resume.ID
	if got := Eligible(waiting, metrics, []Rule{rule}, &resume, testNow); len(got) != 0 {
		t.Fatal("the original resume token reset an already rearmed and fired episode")
	}
	waiting.CustomerEpisode = 3
	if got := Eligible(waiting, metrics, []Rule{rule}, &resume, testNow); len(got) != 0 {
		t.Fatal("a stale resume token skipped a customer episode")
	}
}

func TestEligibilityRejectsUnconfirmedFactsAndExclusiveFreshness(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*WaitingSnapshot, *Metrics, *Rule)
	}{
		{"hypothetical metrics", func(_ *WaitingSnapshot, m *Metrics, _ *Rule) { m.Actual = false }},
		{"partial waiting", func(s *WaitingSnapshot, _ *Metrics, _ *Rule) { s.Complete = false }},
		{"booked still deferred", func(s *WaitingSnapshot, _ *Metrics, _ *Rule) { s.State = "booked" }},
		{"different queue or conversion", func(_ *WaitingSnapshot, m *Metrics, _ *Rule) { m.Scope.ConversionID = id(10) }},
		{"different waiting version", func(_ *WaitingSnapshot, m *Metrics, _ *Rule) { m.WaitingVersion++ }},
		{"different projection", func(_ *WaitingSnapshot, m *Metrics, _ *Rule) { m.Window.AsOf = m.Window.AsOf.Add(-time.Microsecond) }},
		{"expired metric", func(_ *WaitingSnapshot, m *Metrics, _ *Rule) { m.Window.ExpiresAt = testNow }},
		{"stale projection", func(s *WaitingSnapshot, m *Metrics, _ *Rule) {
			s.Window.AsOf = testNow.Add(-MaxEvidenceAge)
			m.Window.AsOf = s.Window.AsOf
		}},
		{"wrong workflow channel", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.Workflow.Channel = "voice" }},
		{"wrong workflow role", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.Workflow.Role = "standard" }},
		{"wrong workflow tenant", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.Workflow.TenantID = id(10) }},
		{"unpinned revision", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.Workflow.Revision++ }},
		{"wrong schedule revision", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.Hours.Revision++ }},
		{"untrusted hours", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.Hours.Complete = false }},
		{"stale hours", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.Hours.Window.AsOf = testNow.Add(-MaxEvidenceAge) }},
		{"at close", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.Hours.ClosesAt = testNow }},
		{"at close minus lead", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) {
			r.MinutesBeforeClose = 1
			r.Hours.ClosesAt = testNow.Add(time.Minute)
		}},
		{"out of bounds threshold", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.CurrentThreshold = 10001 }},
		{"stale policy water", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.Watermark.PolicyVersion-- }},
		{"contradictory effective water", func(_ *WaitingSnapshot, _ *Metrics, r *Rule) { r.CurrentThreshold-- }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			waiting, metrics, rule := notificationFixture(Position, 7)
			tc.change(&waiting, &metrics, &rule)
			if got := Eligible(waiting, metrics, []Rule{rule}, nil, testNow); len(got) != 0 {
				t.Fatalf("invalid authority produced an intent %+v", got)
			}
		})
	}
	waiting, metrics, rule := notificationFixture(Position, 7)
	rule.MinutesBeforeClose, rule.Hours.ClosesAt = 1, testNow.Add(time.Minute+time.Microsecond)
	if got := Eligible(waiting, metrics, []Rule{rule}, nil, testNow); len(got) != 1 || !got[0].ValidUntil.Equal(testNow.Add(time.Microsecond)) {
		t.Fatalf("one microsecond before the exact close cutoff was not preserved: %+v", got)
	}
	if got := Eligible(waiting, metrics, []Rule{rule, rule}, nil, testNow); len(got) != 0 {
		t.Fatal("duplicate notification rule was accepted")
	}
}
