// Package queueposition calculates position from a trusted Router projection.
// It neither looks up tasks nor creates offers.
package queueposition

import (
	"cmp"
	"regexp"
	"time"
)

const (
	MaxTasks              = 20_000
	MaxEligibleReferences = 200_000
	MaxSnapshotAge        = 30 * time.Second
	DeferredLookAhead     = 5 * time.Minute
)

type State string

const (
	Pending          State = "pending"
	Reserved         State = "reserved"
	Deferred         State = "deferred"
	NoEligibleAgents State = "no_eligible_agents"
	NotWaiting       State = "not_waiting"
	NotReady         State = "not_ready"
)

type TaskKind string

const (
	Live      TaskKind = "live"
	Callback  TaskKind = "callback"
	Voicemail TaskKind = "voicemail"
)

type Task struct {
	ID, QueueID, Channel string
	Kind                 TaskKind
	State                State
	EnqueuedAt           time.Time
	CallbackSourceID     string
	DeferredUntil        time.Time
	// The projection supplies sorted, distinct canonical UUIDs. An explicit
	// empty slice means the eligible set is known and empty.
	EligibleAgents []string
}

type Snapshot struct {
	TenantID string
	AsOf     time.Time
	Complete bool
	Tasks    []Task
	Slots    []ServingSlots
	Samples  []HandleSample
}

type Request struct {
	TenantID, QueueID, TaskID string
	IncludeWait               bool
}

type Result struct {
	State      State
	Position   int
	SnapshotAt time.Time
	Wait       *WaitEstimate
}

// Evaluate answers only for a confirmed task in the requested tenant and
// queue. An incomplete, stale, missing, or malformed projection yields NotReady.
func Evaluate(snapshot Snapshot, request Request, now time.Time) Result {
	unavailable := Result{State: NotReady}
	if !validInstant(now) || !validInstant(snapshot.AsOf) || !snapshot.Complete || snapshot.AsOf.After(now) ||
		snapshot.AsOf.Before(now.Add(-MaxSnapshotAge)) || snapshot.Tasks == nil || len(snapshot.Tasks) > MaxTasks ||
		!validID(request.TenantID) || snapshot.TenantID != request.TenantID || !validID(request.QueueID) || !validID(request.TaskID) {
		return unavailable
	}
	seen := make(map[string]struct{}, len(snapshot.Tasks))
	eligibleReferences := 0
	var target *Task
	for index := range snapshot.Tasks {
		task := &snapshot.Tasks[index]
		if len(task.EligibleAgents) > MaxEligibleReferences-eligibleReferences || !task.valid(snapshot.AsOf) {
			return unavailable
		}
		eligibleReferences += len(task.EligibleAgents)
		if _, duplicate := seen[task.ID]; duplicate {
			return unavailable
		}
		seen[task.ID] = struct{}{}
		if task.ID == request.TaskID && task.QueueID == request.QueueID {
			target = task
		}
	}
	if target == nil {
		return unavailable
	}
	result := Result{State: target.State, SnapshotAt: snapshot.AsOf}
	if target.State != Pending {
		return result
	}
	if len(target.EligibleAgents) == 0 {
		result.State = NoEligibleAgents
		return result
	}
	result.Position = 1
	eligible := make(map[string]struct{}, len(target.EligibleAgents))
	for _, agent := range target.EligibleAgents {
		eligible[agent] = struct{}{}
	}
	dueCutoff := now.Add(DeferredLookAhead)
	for i := range snapshot.Tasks {
		candidate := &snapshot.Tasks[i]
		if (candidate.State == Pending || (candidate.State == Deferred && !candidate.DeferredUntil.After(dueCutoff))) &&
			compareRank(candidate, target) < 0 && intersects(candidate.EligibleAgents, eligible) {
			result.Position++
		}
	}
	if request.IncludeWait {
		wait := estimateWait(snapshot, target, eligible, result.Position)
		result.Wait = &wait
	}
	return result
}

func (task *Task) valid(asOf time.Time) bool {
	if !validID(task.ID) || !validID(task.QueueID) || !validChannel(task.Channel) ||
		!validInstant(task.EnqueuedAt) || task.EnqueuedAt.After(asOf) || task.EligibleAgents == nil {
		return false
	}
	switch task.Kind {
	case Callback:
		if !validID(task.CallbackSourceID) || task.CallbackSourceID == task.ID {
			return false
		}
	case Live, Voicemail:
		if task.CallbackSourceID != "" {
			return false
		}
	default:
		return false
	}
	switch task.State {
	case Pending, Reserved, NotWaiting:
		if !task.DeferredUntil.IsZero() {
			return false
		}
	case Deferred:
		if task.Kind != Callback || !validInstant(task.DeferredUntil) || task.DeferredUntil.Before(task.EnqueuedAt) {
			return false
		}
	default:
		return false
	}
	prev := ""
	for _, id := range task.EligibleAgents {
		if !validID(id) || id <= prev {
			return false
		}
		prev = id
	}
	return true
}

// Match PostgreSQL's (enqueued_at, coalesce(callback_source_id,id), id).
func compareRank(a, b *Task) int {
	if order := a.EnqueuedAt.Compare(b.EnqueuedAt); order != 0 {
		return order
	}
	if order := cmp.Compare(rankID(a), rankID(b)); order != 0 {
		return order
	}
	return cmp.Compare(a.ID, b.ID)
}

func rankID(task *Task) string {
	if task.CallbackSourceID != "" {
		return task.CallbackSourceID
	}
	return task.ID
}

func intersects(agents []string, eligible map[string]struct{}) bool {
	for _, agent := range agents {
		if _, match := eligible[agent]; match {
			return true
		}
	}
	return false
}

var canonicalUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var canonicalChannel = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func validID(id string) bool {
	return len(id) == 36 && id != "00000000-0000-0000-0000-000000000000" && canonicalUUID.MatchString(id)
}

func validChannel(channel string) bool {
	return len(channel) <= 32 && canonicalChannel.MatchString(channel)
}

func validInstant(instant time.Time) bool {
	return instant.Location() == time.UTC && instant.UnixMicro() > 0 && instant.Year() <= 9999 && instant.Nanosecond()%1000 == 0
}
