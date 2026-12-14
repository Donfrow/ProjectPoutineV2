//go:build callbackstationqa

package routing

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

// CallbackDeferralFixture uses the same authenticated no-answer consume path
// as the station qualification. The owner connection is only for assertions
// and lab provisioning. Offers go through RouterDB under the real routing role.
type CallbackDeferralFixture struct {
	Owner, RouterDB                 *sql.DB
	Tenant, Agent, Queue            string
	Task, Source, Ordinary          string
	OriginalRank, DeferredAt, DueAt time.Time
	DeferredRevision                int64
	checkOriginalReplay             func(*testing.T)
}

func SeedCallbackDeferralFixture(t *testing.T, ctx context.Context) CallbackDeferralFixture {
	t.Helper()
	_, owner, router := openCallbackStationPostgres(t)
	lanes, seed := newCallbackNoAnswerConsumeFixtures(t, ctx, owner, router)
	fixture := seed(t, 1, 2, true, false)
	fixture.grantConsumeFor(t, 2*time.Minute)
	applied := fixture.apply(t, lanes.applier, "callback_deferred", "stored", time.Minute)
	fixture.assertConsumeState(t, applied, 1, 2)
	return CallbackDeferralFixture{
		Owner: owner, RouterDB: router.db, Tenant: fixture.tenant, Agent: fixture.agent, Queue: fixture.queue,
		Task: fixture.callback, Source: fixture.source, Ordinary: fixture.ordinary,
		OriginalRank: fixture.queued, DeferredAt: applied.appliedAt, DueAt: applied.due.Time,
		DeferredRevision: applied.revision,
		checkOriginalReplay: func(t *testing.T) {
			t.Helper()
			fixture.sameConsume(t, applied, fixture.apply(t, lanes.applier, "callback_deferred", "replayed", time.Minute))
		},
	}
}

func (fixture CallbackDeferralFixture) CheckOriginalReplay(t *testing.T) {
	t.Helper()
	fixture.checkOriginalReplay(t)
}
