package routing

import "testing"

func TestPriorityValidation(t *testing.T) {
	if !validRoutingSkills([]string{"spanish", "returns-2"}) || !validRoutingSkills([]string{}) {
		t.Fatal("valid skill set rejected")
	}
	for _, skills := range [][]string{nil, {""}, {"Sales"}, {"sales", "sales"}, {"a b"}, {"a", "b", "c", "d", "e", "f", "g", "h", "i"}} {
		if validRoutingSkills(skills) {
			t.Fatalf("invalid skills %q", skills)
		}
	}
}

// ACD-1, ACD-3. Delayed overflow must not allow an ineligible member
// to claim a new task, or a multi-queue agent to get more than one slot.
func TestPriorityLanes(t *testing.T) {
	snap := CandidateSnapshot{
		Tasks:  []PendingCandidate{{ID: "old", QueueID: "q", Revision: "1"}, {ID: "new", QueueID: "q:primary", Revision: "1"}},
		Agents: []ReadyCandidate{{ID: "a", QueueIDs: []string{"q", "q:primary"}}, {ID: "b", QueueIDs: []string{"q"}}, {ID: "a", QueueIDs: []string{"elsewhere"}}},
	}
	pick := func(a, b string) []Candidate {
		return []Candidate{{ID: "old", AgentID: a, Revision: "1"}, {ID: "new", AgentID: b, Revision: "1"}}
	}
	good, err := validateCandidates(snap, pick("b", "a"))
	if err != nil || good[1].queue != "q" {
		t.Fatal("eligible primary denied or virtual lane leaked", err)
	}
	if _, err := validateCandidates(snap, pick("a", "b")); err == nil {
		t.Fatal("reserve matched early")
	}
	if _, err := validateCandidates(snap, pick("a", "a")); err == nil {
		t.Fatal("same slot matched twice")
	}
}
