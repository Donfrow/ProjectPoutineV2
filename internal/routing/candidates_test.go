package routing

import (
	"errors"
	"testing"
)

func TestValidateCandidatesRejectsUnsafeBatch(t *testing.T) {
	snapshot := CandidateSnapshot{
		Tasks: []PendingCandidate{
			{ID: "blocked", QueueID: "no-members", Revision: "1"},
			{ID: "first", QueueID: "primary", Revision: "9007199254740993"},
			{ID: "second", QueueID: "secondary", Revision: "2"},
		},
		Agents: []ReadyCandidate{
			{ID: "longest-idle", QueueIDs: []string{"primary", "secondary"}},
			{ID: "other", QueueIDs: []string{"secondary"}},
		},
	}
	first := Candidate{ID: "first", AgentID: "longest-idle", Revision: "9007199254740993"}
	second := Candidate{ID: "second", AgentID: "other", Revision: "2"}
	offers, err := validateCandidates(snapshot, []Candidate{first, second})
	if err != nil || len(offers) != 2 || offers[0].revision != 9007199254740993 {
		t.Fatalf("valid fall-through past blocked head returned %v, %v", offers, err)
	}
	cases := map[string][]Candidate{
		"no result":          nil,
		"out of order":       {second, first},
		"duplicate task":     {first, first},
		"duplicate capacity": {first, {ID: "second", AgentID: "longest-idle", Revision: "2"}},
		"wrong queue":        {{ID: "first", AgentID: "other", Revision: "9007199254740993"}},
		"stale revision":     {{ID: "first", AgentID: "longest-idle", Revision: "9007199254740992"}},
		"foreign task":       {{ID: "foreign", AgentID: "other", Revision: "2"}},
	}
	for name, prepared := range cases {
		t.Run(name, func(t *testing.T) {
			offers, err := validateCandidates(snapshot, prepared)
			if !errors.Is(err, ErrMatcherUnavailable) || offers != nil {
				t.Fatalf("unsafe preparation returned %v, %v", offers, err)
			}
		})
	}
}
