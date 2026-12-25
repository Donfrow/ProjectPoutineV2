package main

import (
	"fmt"
	"projectpoutinev2/internal/routing"
	"testing"
)

// INT-2, INT-4, REF-5. Resolve once and keep the decision through retries,
// destination edits, removal and process changes.
func testCampaigns(t *testing.T, f coreFixture) {
	t.Helper()
	ctx := t.Context()
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := f.db.ExecContext(ctx, q, args...)
		coreCheck(t, err)
	}
	const base = "admin/campaigns"
	f.call(f.member, base, "", 403, nil)
	var snapshot routing.CampaignList
	f.call(f.admin, base, "", 200, &snapshot)
	if !snapshot.Owner || !snapshot.CanCreate || snapshot.Limit != 100 {
		t.Fatal("wrong campaign privileges or limit")
	}
	var next routing.Queue
	f.call(f.admin, "admin/queues", `{"name":"Follow-up"}`, 201, &next)
	save := func(id, queue string, revision int64) string {
		return fmt.Sprintf(`{"id":"%s","queueId":"%s","revision":%d,"name":"Support","tag":"priority"}`, id, queue, revision)
	}
	f.call(f.foreign, base+"/save", save("", next.ID, 0), 404, nil)
	f.call(f.member, base+"/save", save("", next.ID, 0), 403, nil)
	exec("INSERT INTO v2_identity.campaign_limits(tenant_id,max_count) VALUES($1,0)", f.tenant)
	f.call(f.admin, base+"/save", save("", next.ID, 0), 409, nil)
	exec("DELETE FROM v2_identity.campaign_limits WHERE tenant_id=$1", f.tenant)
	var c routing.Campaign
	f.call(f.admin, base+"/save", save("", next.ID, 0), 200, &c)
	if c.Revision != 1 || c.ID == "" {
		t.Fatal("missing campaign revision")
	}
	if _, err := f.db.ExecContext(ctx, "DELETE FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2", f.tenant, next.ID); err == nil {
		t.Fatal("active destination removed")
	}
	intake := func(external string, rev int64) string {
		return fmt.Sprintf(`{"campaignId":"%s","revision":%d,"externalId":"%s","subject":"Synthetic"}`, c.ID, rev, external)
	}
	f.call(f.foreign, base+"/intake", intake("repeat", 1), 404, nil)
	f.call(f.admin, base+"/save", save(c.ID, f.queue, 1), 200, &c)
	if c.Revision != 2 {
		t.Fatal("missing edit revision")
	}
	exec("DELETE FROM v2_routing.queues WHERE tenant_id=$1 AND id=$2", f.tenant, next.ID)
	f.call(f.admin, base+"/save", save(c.ID, next.ID, 2), 404, nil)
	f.call(f.admin, base+"/save", save(c.ID, f.queue, 1), 409, nil)
	f.call(f.admin, base+"/intake", intake("repeat", 1), 409, nil)
	var first routing.CampaignReceipt
	f.call(f.admin, base+"/intake", intake("repeat", 2), 200, &first)
	if first.CampaignRevision != 2 || first.QueueID != f.queue || first.ID == "" {
		t.Fatal("wrong pinned destination")
	}
	f.call(f.admin, "admin/queues", `{"name":"Replacement"}`, 201, &next)
	f.call(f.admin, base+"/save", save(c.ID, next.ID, 2), 200, &c)
	testRetry := func() {
		t.Helper()
		var replay routing.CampaignReceipt
		f.call(f.admin, base+"/intake", intake("repeat", 2), 200, &replay)
		if first.ID != replay.ID || first.EventID != replay.EventID || replay.CampaignRevision != 2 || replay.QueueID != f.queue {
			t.Fatal("intake identity changed")
		}
	}
	testRetry()
	remove := fmt.Sprintf(`{"id":"%s","revision":3}`, c.ID)
	f.call(f.foreign, base+"/remove", remove, 404, nil)
	t.Run("campaign intake replay during retirement", func(t *testing.T) {
		for i := 0; i < 3; i++ {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				if i == 0 {
					f.call(f.admin, base+"/remove", remove, 200, nil)
					return
				}
				testRetry()
			})
		}
	})
	testRetry()
	f.call(f.admin, base+"/intake", intake("new", 3), 404, nil)
	var n int
	coreCheck(t, f.db.QueryRowContext(ctx, "SELECT count(*) FROM v2_routing.campaign_receipts WHERE tenant_id=$1 AND campaign_id=$2", f.tenant, c.ID).Scan(&n))
	if n != 1 {
		t.Fatal("duplicate campaign intake")
	}
	t.Log("INT-2/4, REF-5 campaign limits, tenant fence, pinned intake, queue change, safe removal and ongoing replay passed")
}
