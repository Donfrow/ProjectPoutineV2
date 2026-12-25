package redismatch

import (
	"encoding/json"
	"fmt"
	"testing"

	"projectpoutinev2/internal/routing"
)

// CAP-1, D-8. Include both primary and overflow lanes for every channel,
// the full membership limit and the longest positive SQL bigint revision.
func TestChannelLaneBudget(t *testing.T) {
	var snapshot routing.CandidateSnapshot
	const id = "55bd697e-079b-4dd3-9a47-1c4e8a997bd1"
	var lanes []string
	for n := range 2000 {
		lane := fmt.Sprintf("%s:%d", id, n)
		snapshot.Tasks = append(snapshot.Tasks, routing.PendingCandidate{ID: id, QueueID: lane, Revision: "9223372036854775807"})
		if n >= 1986 {
			lanes = append(lanes, lane)
		}
	}
	for range 4096 {
		snapshot.Agents = append(snapshot.Agents, routing.ReadyCandidate{ID: id, QueueIDs: lanes})
	}
	input, err := marshalSnapshot(snapshot)
	if err != nil || len(input) > 768<<10 {
		t.Fatalf("maximum snapshot exceeds admission budget: %d %v", len(input), err)
	}
	var compact routing.CandidateSnapshot
	if err := json.Unmarshal(input, &compact); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for n, task := range compact.Tasks {
		if seen[task.QueueID] || task.QueueID == snapshot.Tasks[n].QueueID {
			t.Fatal("alias collision or mutation")
		}
		seen[task.QueueID] = true
	}
	for n, lane := range compact.Agents[0].QueueIDs {
		if lane != compact.Tasks[1986+n].QueueID || lane == lanes[n] {
			t.Fatal("membership does not match its requested lane")
		}
	}
	t.Logf("maximum Redis snapshot: %d bytes", len(input))
}
