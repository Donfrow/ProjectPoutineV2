package routing

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"
)

func TestCallbackDeferralSweepAdvancesPastFullFailedPage(t *testing.T) {
	page := callbackDeferralSweepTestKeys(MaxCallbackDeferralSweepPage + 1)
	transient := errors.New("simulated row lock timeout")
	scan := func(ctx context.Context, cursor CallbackDeferralCursor, limit int) ([]CallbackDeferralCursor, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > callbackDeferralScanBudget {
			t.Fatal("scan did not receive a separate bounded context")
		}
		var result []CallbackDeferralCursor
		for _, key := range page {
			if key.compare(cursor) > 0 && len(result) < limit {
				result = append(result, key)
			}
		}
		return result, nil
	}
	resume := func(ctx context.Context, key CallbackDeferralCursor) (string, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > callbackDeferralRowBudget {
			t.Fatal("row did not receive a separate bounded context")
		}
		if key == page[len(page)-1] {
			return "stored", nil
		}
		return "", transient
	}
	first, err := sweepCallbackDeferrals(t.Context(), CallbackDeferralCursor{}, MaxCallbackDeferralSweepPage, scan, resume)
	if err != nil || !first.More || first.Scanned != MaxCallbackDeferralSweepPage ||
		first.Cursor != page[MaxCallbackDeferralSweepPage-1] || len(first.Failures) != MaxCallbackDeferralSweepPage {
		t.Fatalf("all-failed page did not report bounded progress: %+v, %v", first, err)
	}
	for i, failure := range first.Failures {
		if failure.Cursor != page[i] || !errors.Is(failure.Err, transient) {
			t.Fatalf("failed member %d lost its exact cursor", i)
		}
	}
	tail, err := sweepCallbackDeferrals(t.Context(), first.Cursor, MaxCallbackDeferralSweepPage, scan, resume)
	if err != nil || tail.More || tail.Scanned != 1 || tail.Stored != 1 || tail.Cursor != page[len(page)-1] {
		t.Fatalf("later eligible row was starved by failed members: %+v, %v", tail, err)
	}
}

func TestCallbackDeferralSweepReportsOnlyAttemptedMembers(t *testing.T) {
	page := callbackDeferralSweepTestKeys(4)
	scan := func(context.Context, CallbackDeferralCursor, int) ([]CallbackDeferralCursor, error) { return page, nil }
	t.Run("isolated row error then later outcomes", func(t *testing.T) {
		calls := 0
		got, err := sweepCallbackDeferrals(t.Context(), CallbackDeferralCursor{}, 5, scan, func(_ context.Context, _ CallbackDeferralCursor) (string, error) {
			defer func() { calls++ }()
			return []string{"failed", "stored", "replayed", "denied"}[calls], []error{context.DeadlineExceeded, nil, nil, nil}[calls]
		})
		if err != nil || calls != 4 || got.Scanned != 4 || got.Stored != 1 || got.Replayed != 1 || got.Skipped != 1 ||
			got.More || len(got.Failures) != 1 || got.Failures[0].Cursor != page[0] {
			t.Fatalf("row error discarded sibling progress: %+v, %v", got, err)
		}
	})
	t.Run("cancelled sweep leaves later keys unattempted", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		calls := 0
		got, err := sweepCallbackDeferrals(ctx, CallbackDeferralCursor{}, 5, scan, func(_ context.Context, _ CallbackDeferralCursor) (string, error) {
			calls++
			cancel()
			return "", context.Canceled
		})
		if !errors.Is(err, context.Canceled) || !got.More || calls != 1 || got.Scanned != 1 || got.Cursor != page[0] {
			t.Fatalf("sweep cursor included unattempted keys: %+v, %v", got, err)
		}
	})
}

func TestCallbackDeferralSweepRejectsInvalidPageBeforeMutation(t *testing.T) {
	keys := callbackDeferralSweepTestKeys(3)
	initial, overflow := keys[0], keys[0]
	initial.Revision, overflow.Revision = 1, math.MaxInt64
	for _, test := range []struct {
		name  string
		after CallbackDeferralCursor
		limit int
		page  []CallbackDeferralCursor
	}{
		{name: "invalid limit", limit: MaxCallbackDeferralSweepPage + 1},
		{name: "partial cursor", after: CallbackDeferralCursor{TenantID: keys[0].TenantID}, limit: 2},
		{name: "initial revision cursor", after: initial, limit: 2},
		{name: "overflowing revision cursor", after: overflow, limit: 2},
		{name: "duplicate cursor", limit: 2, page: []CallbackDeferralCursor{keys[0], keys[0]}},
		{name: "out of order", limit: 2, page: []CallbackDeferralCursor{keys[1], keys[0]}},
		{name: "past previous page", after: keys[1], limit: 1, page: keys[:1]},
		{name: "page exceeds cap", limit: 2, page: keys},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := sweepCallbackDeferrals(t.Context(), test.after, test.limit,
				func(context.Context, CallbackDeferralCursor, int) ([]CallbackDeferralCursor, error) {
					return test.page, nil
				},
				func(context.Context, CallbackDeferralCursor) (string, error) {
					t.Fatal("invalid page reached mutator")
					return "", nil
				})
			if err == nil || got.Scanned != 0 || got.Cursor != test.after {
				t.Fatalf("invalid sweep advanced the cursor: %+v, %v", got, err)
			}
		})
	}
}

func callbackDeferralSweepTestKeys(count int) []CallbackDeferralCursor {
	due := time.Now().UTC().Truncate(time.Microsecond)
	keys := make([]CallbackDeferralCursor, count)
	for i := range keys {
		keys[i] = CallbackDeferralCursor{
			DueAt: due, TenantID: "d20d2189-01ed-4369-9f9f-8a015179fcfa",
			InteractionID: fmt.Sprintf("6ad50172-14d9-40f3-9397-%012x", i+1), Revision: 2,
		}
	}
	return keys
}
