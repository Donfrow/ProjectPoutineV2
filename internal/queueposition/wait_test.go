package queueposition

import (
	"math"
	"slices"
	"testing"
	"time"
)

func testHandle(id int, completed time.Time, duration time.Duration) HandleSample {
	return HandleSample{TaskID: testID(id), QueueID: testID(2), Channel: "voice", AcceptedAt: completed.Add(-duration), CompletedAt: completed}
}

func waitFixture() (Snapshot, Request) {
	snapshot, request := positionFixture()
	request.IncludeWait = true
	for i := range 10 {
		snapshot.Samples = append(snapshot.Samples, testHandle(100+i, testNow.Add(-time.Minute), 10*time.Second))
	}
	snapshot.Slots = []ServingSlots{{AgentID: testID(90), Channel: "voice", State: Available, Ready: true, Max: 1},
		{AgentID: testID(91), Channel: "voice", State: WrapUp, Ready: true, Max: 1, Free: 1}}
	return snapshot, request
}

func TestWaitThresholdUsesCeilingMicros(t *testing.T) {
	snapshot, request := waitFixture()
	for i := range snapshot.Samples {
		snapshot.Samples[i].AcceptedAt = snapshot.Samples[i].CompletedAt.Add(-120*time.Second - time.Microsecond)
	}
	snapshot.Slots = snapshot.Slots[:1]
	wait := Evaluate(snapshot, request, testNow).Wait
	if wait == nil || wait.Seconds != 60 || wait.Micros != 60000001 {
		t.Fatalf("fractional wait lost: %+v", wait)
	}
}

func TestWaitUsesExactTrimAndIndependentServingEvidence(t *testing.T) {
	snapshot, request := waitFixture()
	at := snapshot.Tasks[0].EnqueuedAt
	snapshot.Tasks = append(snapshot.Tasks, testTask(12, 2, at, 90), testTask(17, 3, at, 91))
	snapshot.Samples[0] = testHandle(100, testNow.Add(-time.Minute), time.Second)
	snapshot.Samples[9] = testHandle(109, testNow.Add(-time.Minute), 3*time.Hour)
	other := testHandle(200, testNow.Add(-time.Minute), time.Minute)
	other.QueueID = testID(3)
	snapshot.Samples = append(snapshot.Samples, other, testHandle(201, testNow.Add(-SampleWindow-time.Microsecond), time.Minute),
		testHandle(202, testNow.Add(-time.Minute), MaxHandleTime+time.Microsecond), testHandle(203, testNow.Add(-time.Minute), 0))
	snapshot.Slots = append(snapshot.Slots, ServingSlots{AgentID: testID(90), Channel: "chat", State: Available, Ready: true, Max: 5, Free: 5},
		ServingSlots{AgentID: testID(99), Channel: "voice", State: Available, Ready: true, Max: 8, Free: 8})
	result := Evaluate(snapshot, request, testNow)
	want := WaitEstimate{Available: true, Seconds: 8, Micros: 7500000, AverageHandleSeconds: 10, Samples: 10, RetainedSamples: 8, Confidence: Low, Basis: LiveSamples}
	if result.State != Pending || result.Position != 3 || result.Wait == nil || *result.Wait != want {
		t.Fatalf("expected 7.5 seconds rounded up from exact eligible slots, got %+v wait=%+v", result, result.Wait)
	}
	slices.Reverse(snapshot.Samples)
	if reordered := Evaluate(snapshot, request, testNow); reordered.Wait == nil || *reordered.Wait != want {
		t.Fatalf("sample projection order changed estimated wait: %+v", reordered.Wait)
	}
}

func TestWaitWithholdsIndependentlyOfValidPosition(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Snapshot)
		want   WaitReason
	}{
		{"no samples despite a free serving slot", func(s *Snapshot) { s.Samples = nil }, InsufficientSamples},
		{"four samples", func(s *Snapshot) { s.Samples = s.Samples[:4] }, InsufficientSamples},
		{"no ready serving slots", func(s *Snapshot) { s.Slots[0].Ready = false; s.Slots[1].State = NotServing }, NoServingAgents},
		{"free exceeds max", func(s *Snapshot) { s.Slots[0].Free = 2 }, InvalidWaitEvidence},
		{"duplicate slots", func(s *Snapshot) { s.Slots = append(s.Slots, s.Slots[0]) }, InvalidWaitEvidence},
		{"aggregate slot overflow", func(s *Snapshot) { s.Slots[0].Max = math.MaxInt64 }, InvalidWaitEvidence},
		{"rational denominator overflow", func(s *Snapshot) {
			s.Slots[0].Max, s.Slots[1].Free = math.MaxInt64-1, 0
		}, InvalidWaitEvidence},
		{"duplicate samples", func(s *Snapshot) { s.Samples = append(s.Samples, s.Samples[0]) }, InvalidWaitEvidence},
		{"future completed sample", func(s *Snapshot) { s.Samples[0].CompletedAt = testNow.Add(time.Microsecond) }, InvalidWaitEvidence},
		{"slot cap", func(s *Snapshot) { s.Slots = make([]ServingSlots, MaxSlots+1) }, InvalidWaitEvidence},
		{"sample cap", func(s *Snapshot) { s.Samples = make([]HandleSample, MaxSamples+1) }, InvalidWaitEvidence},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snapshot, request := waitFixture()
			tc.change(&snapshot)
			result := Evaluate(snapshot, request, testNow)
			if result.State != Pending || result.Position != 1 || result.Wait == nil || result.Wait.Available || result.Wait.Reason != tc.want {
				t.Fatalf("position should survive unavailable wait evidence, got %+v wait=%+v", result, result.Wait)
			}
		})
	}
	snapshot, request := waitFixture()
	snapshot.Samples = snapshot.Samples[:MinLiveSamples]
	if result := Evaluate(snapshot, request, testNow); result.Wait == nil || !result.Wait.Available || result.Wait.Seconds != 0 || result.Wait.Confidence != Low {
		t.Fatalf("expected known zero only with free eligible capacity and enough actual samples: %+v", result.Wait)
	}
}

func TestWaitUsesNewest200AndMicrosecondMeanBeforeRounding(t *testing.T) {
	snapshot, request := waitFixture()
	snapshot.Samples = nil
	snapshot.Slots = []ServingSlots{{AgentID: testID(90), Channel: "voice", State: Available, Ready: true, Max: 1}}
	for i := range 60 {
		snapshot.Samples = append(snapshot.Samples, testHandle(500+i, testNow.Add(-2*time.Minute), time.Minute))
	}
	for i := range MaxLiveSamples {
		snapshot.Samples = append(snapshot.Samples, testHandle(600+i, testNow.Add(-time.Minute), 999999*time.Microsecond))
	}
	result := Evaluate(snapshot, request, testNow)
	if result.Wait == nil || !result.Wait.Available || result.Wait.Seconds != 0 || result.Wait.AverageHandleSeconds != 1 ||
		result.Wait.Samples != MaxLiveSamples || result.Wait.RetainedSamples != 160 || result.Wait.Confidence != High {
		t.Fatalf("expected sub-half-second wait without rounding the mean first, got %+v", result.Wait)
	}
}

func TestWaitConfidenceAndSampleBoundaries(t *testing.T) {
	for _, tc := range []struct {
		actual, retained int
		confidence       Confidence
	}{{5, 5, Low}, {11, 9, Low}, {12, 10, Medium}, {35, 29, Medium}, {36, 30, High}} {
		snapshot, request := waitFixture()
		snapshot.Samples = nil
		for i := range tc.actual {
			snapshot.Samples = append(snapshot.Samples, testHandle(100+i, testNow.Add(-SampleWindow), MaxHandleTime))
		}
		result := Evaluate(snapshot, request, testNow)
		if result.Wait == nil || !result.Wait.Available || result.Wait.Samples != tc.actual || result.Wait.RetainedSamples != tc.retained ||
			result.Wait.Confidence != tc.confidence || result.Wait.AverageHandleSeconds != int64(MaxHandleTime/time.Second) {
			t.Fatalf("unexpected result at retained sample count %d: %+v", tc.retained, result.Wait)
		}
	}
}
