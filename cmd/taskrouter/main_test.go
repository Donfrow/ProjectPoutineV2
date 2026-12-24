package main

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"projectpoutinev2/internal/routing"
)

func TestScanContinuesAfterFailureAndWraps(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	pages, calls := 0, 0
	scan(ctx, func(_ context.Context, after any) ([]string, error) {
		pages++
		switch pages {
		case 1:
			if after != nil {
				t.Fatal("unexpected initial cursor")
			}
			ids := make([]string, 128)
			for i := range ids {
				ids[i] = strconv.Itoa(i)
			}
			return ids, nil
		case 2, 3:
			if after != "127" {
				t.Fatal("lost cursor")
			}
			if pages == 2 {
				return nil, errors.New("transient")
			}
			return []string{"128"}, nil
		default:
			if after != nil {
				t.Fatal("cursor did not wrap")
			}
			stop()
			return nil, nil
		}
	}, func(c context.Context, id string) (int, error) {
		if _, ok := c.Deadline(); !ok || id != strconv.Itoa(calls) {
			t.Fatal("unexpected attempt")
		}
		calls++
		if calls == 1 {
			return 0, errors.New("matcher unavailable")
		}
		return 0, nil
	}, nil, time.Millisecond)
	if calls != 129 || pages != 4 {
		t.Fatalf("attempts=%d pages=%d", calls, pages)
	}
}

func TestWakeBeforePeriodicSweep(t *testing.T) {
	ctx, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	hints := make(chan struct{}, 1)
	hints <- struct{}{}
	calls := 0
	scan(ctx, func(context.Context, any) ([]string, error) { return []string{"a"}, nil }, func(context.Context, string) (int, error) {
		calls++
		if calls == 2 {
			stop()
		}
		return 0, nil
	}, hints, time.Hour)
	if calls != 2 {
		t.Fatal(calls)
	}
}

type probeMatcher []routing.Candidate

func (m probeMatcher) Prepare(_ context.Context, tenant string, s routing.CandidateSnapshot, limit int) ([]routing.Candidate, error) {
	if len(tenant) != 36 || len(s.Tasks) != 1 || len(s.Agents) != 1 || limit != 1 {
		return nil, errors.New("invalid probe")
	}
	return m, nil
}
func TestReadinessRequiresRedisSelection(t *testing.T) {
	if probe(t.Context(), probeMatcher{}) || !probe(t.Context(), probeMatcher{{ID: "probe", AgentID: "probe", Revision: "1"}}) {
		t.Fatal("unexpected readiness")
	}
}
