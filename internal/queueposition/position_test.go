package queueposition

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC)

func testID(n int) string { return fmt.Sprintf("%08x-0000-0000-0000-000000000001", n) }

func testTask(id, queue int, at time.Time, agents ...int) Task {
	eligible := make([]string, len(agents))
	for i, agent := range agents {
		eligible[i] = testID(agent)
	}
	return Task{ID: testID(id), QueueID: testID(queue), Channel: "voice", Kind: Live, State: Pending, EnqueuedAt: at, EligibleAgents: eligible}
}

func callbackTask(task Task, source int) Task {
	task.Kind, task.CallbackSourceID = Callback, testID(source)
	return task
}

func positionFixture() (Snapshot, Request) {
	snapshot := Snapshot{TenantID: testID(1), AsOf: testNow, Complete: true, Tasks: []Task{testTask(30, 2, testNow.Add(-time.Minute), 90, 91)}}
	return snapshot, Request{TenantID: testID(1), QueueID: testID(2), TaskID: testID(30)}
}

func TestPositionUsesRouterRankAndSingleIntersection(t *testing.T) {
	snapshot, request := positionFixture()
	at := snapshot.Tasks[0].EnqueuedAt
	snapshot.Tasks[0] = callbackTask(snapshot.Tasks[0], 40)
	deferred := func(id int, cutoff time.Time) Task {
		task := callbackTask(testTask(id, 2, at.Add(-time.Microsecond), 90), 70)
		task.State, task.DeferredUntil = Deferred, cutoff
		return task
	}
	reserved := testTask(15, 2, at.Add(-time.Microsecond), 90)
	reserved.State = Reserved
	snapshot.Tasks = append(snapshot.Tasks,
		testTask(10, 3, at, 90, 91),                                   // Other queue competes once via shared eligibility.
		callbackTask(testTask(11, 2, at, 90), 50),                     // Lower task ID loses to the source rank.
		callbackTask(testTask(12, 2, at, 91), 40),                     // Same source rank, earlier final task ID.
		callbackTask(testTask(31, 2, at, 90), 40),                     // Same source rank, later final task ID.
		testTask(18, 2, at.Add(-time.Microsecond), 92),                // Earlier without eligible intersection.
		testTask(19, 2, at.Add(time.Microsecond), 90),                 // Later by exactly one PostgreSQL microsecond.
		deferred(20, testNow.Add(-time.Second)),                       // The overdue portion remains competitive.
		deferred(21, testNow.Add(DeferredLookAhead)),                  // Inclusive upper bound.
		deferred(22, testNow.Add(DeferredLookAhead+time.Microsecond)), // Outside the bound.
		reserved,
	)
	if result := Evaluate(snapshot, request, testNow); result.State != Pending || result.Position != 5 || result.Wait != nil {
		t.Fatalf("expected four distinct earlier competitors, got %+v", result)
	}
	slices.Reverse(snapshot.Tasks)
	if result := Evaluate(snapshot, request, testNow); result.Position != 5 {
		t.Fatalf("projection row order changed position: %+v", result)
	}
}

func TestPositionFailsClosedAndOnlyConfirmedPendingIsNumeric(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Snapshot, *Request)
		want   State
	}{
		{"reserved", func(s *Snapshot, _ *Request) { s.Tasks[0].State = Reserved }, Reserved},
		{"deferred", func(s *Snapshot, _ *Request) {
			s.Tasks[0] = callbackTask(s.Tasks[0], 40)
			s.Tasks[0].State, s.Tasks[0].DeferredUntil = Deferred, testNow.Add(time.Second)
		}, Deferred},
		{"not waiting", func(s *Snapshot, _ *Request) { s.Tasks[0].State = NotWaiting }, NotWaiting},
		{"no eligible", func(s *Snapshot, _ *Request) { s.Tasks[0].EligibleAgents = []string{} }, NoEligibleAgents},
		{"missing eligibility", func(s *Snapshot, _ *Request) { s.Tasks[0].EligibleAgents = nil }, NotReady},
		{"future snapshot", func(s *Snapshot, _ *Request) { s.AsOf = testNow.Add(time.Microsecond) }, NotReady},
		{"stale snapshot", func(s *Snapshot, _ *Request) { s.AsOf = testNow.Add(-MaxSnapshotAge - time.Microsecond) }, NotReady},
		{"partial snapshot", func(s *Snapshot, _ *Request) { s.Complete = false }, NotReady},
		{"known missing", func(s *Snapshot, _ *Request) { s.Tasks = []Task{} }, NotReady},
		{"wrong tenant", func(_ *Snapshot, q *Request) { q.TenantID = testID(99) }, NotReady},
		{"wrong queue", func(_ *Snapshot, q *Request) { q.QueueID = testID(3) }, NotReady},
		{"duplicate task", func(s *Snapshot, _ *Request) { s.Tasks = append(s.Tasks, s.Tasks[0]) }, NotReady},
		{"duplicate eligible ID", func(s *Snapshot, _ *Request) { s.Tasks[0].EligibleAgents = []string{testID(90), testID(90)} }, NotReady},
		{"unordered eligible IDs", func(s *Snapshot, _ *Request) { slices.Reverse(s.Tasks[0].EligibleAgents) }, NotReady},
		{"missing callback source rank", func(s *Snapshot, _ *Request) { s.Tasks[0].Kind = Callback }, NotReady},
		{"missing deferred due time", func(s *Snapshot, _ *Request) {
			s.Tasks[0] = callbackTask(s.Tasks[0], 40)
			s.Tasks[0].State = Deferred
		}, NotReady},
		{"non-microsecond rank", func(s *Snapshot, _ *Request) { s.Tasks[0].EnqueuedAt = s.Tasks[0].EnqueuedAt.Add(time.Nanosecond) }, NotReady},
		{"too many task rows", func(s *Snapshot, _ *Request) { s.Tasks = make([]Task, MaxTasks+1) }, NotReady},
		{"too many eligible references", func(s *Snapshot, _ *Request) { s.Tasks[0].EligibleAgents = make([]string, MaxEligibleReferences+1) }, NotReady},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, request := positionFixture()
			request.IncludeWait = true
			tc.change(&snapshot, &request)
			result := Evaluate(snapshot, request, testNow)
			if result.State != tc.want || result.Position != 0 || result.Wait != nil || (tc.want == NotReady && !result.SnapshotAt.IsZero()) {
				t.Fatalf("unexpected result from %s: %+v", tc.name, result)
			}
		})
	}
	snapshot, request := positionFixture()
	snapshot.AsOf = testNow.Add(-MaxSnapshotAge)
	if result := Evaluate(snapshot, request, testNow); result.State != Pending || result.Position != 1 {
		t.Fatalf("exact inclusive freshness boundary was rejected: %+v", result)
	}
}
