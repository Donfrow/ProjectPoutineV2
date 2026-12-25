package routing_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"testing"

	"projectpoutinev2/internal/routing"
)

// Use the isolated recovery lab before either autonomous router starts.
func testDispatchPriority(t *testing.T, owner, work *sql.DB, matcher routing.CandidateMatcher) {
	t.Helper()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string, args ...any) { t.Helper(); _, err := owner.ExecContext(ctx, q, args...); must(err) }
	var tenant, queue, first, second string
	must(owner.QueryRowContext(ctx, "SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid()").Scan(&tenant, &queue, &first, &second))
	exec("INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES ($1,'priority-qa','Priority',decode('00','hex'))", tenant)
	defer exec("UPDATE v2_identity.tenants SET active=false WHERE id=$1", tenant)
	admin := routing.CampaignActor{Tenant: tenant, User: queue, Session: sha256.Sum256([]byte(queue))}
	exec("INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES($1,$2,'owner@example.invalid','Owner','admin',decode('00','hex'),decode('00','hex'))", tenant, admin.User)
	exec("INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,clock_timestamp()+interval '5 minutes')", tenant, admin.User, admin.Session[:])
	exec("INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'Priority')", tenant, queue)
	store := routing.NewSessionRouter(work, matcher)
	for _, id := range []string{first, second} {
		exec("INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES($1,$2,$3,'QA','agent',decode('00','hex'),decode('00','hex'))", tenant, id, id+"@example.invalid")
		exec("INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id) VALUES ($1,$2,$3)", tenant, queue, id)
		exec("INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,sha256($2::uuid::text::bytea),clock_timestamp()+interval '5 minutes')", tenant, id)
		_, err := store.SetPresence(ctx, tenant, id, sha256.Sum256([]byte(id)), true)
		must(err)
	}
	edit := func(rev int64, id string, rank int, enabled, reserve bool, skills ...string) error {
		skill, delay := "french", 3600
		_, err := store.ChangePriority(ctx, admin, queue, routing.PriorityChange{
			Revision: rev, RequiredSkill: &skill, OverflowSeconds: &delay, Member: &routing.MemberPriority{
				AgentID: id, Skills: skills, Priority: &rank, Slot: &enabled, Reserve: &reserve,
			},
		})
		return err
	}
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- edit(1, first, 5, true, false, "french") }()
	}
	a, b := <-results, <-results
	if a != nil {
		a, b = b, a
	}
	if a != nil || !errors.Is(b, routing.ErrConflict) {
		t.Fatalf("competing updates: %v %v", a, b)
	}
	must(edit(2, second, 0, true, false, "english", "french"))
	order, err := store.Enqueue(ctx, tenant, queue, "first", "Synthetic")
	must(err)
	count, err := store.Dispatch(ctx, tenant)
	must(err)
	snap, err := store.Agent(ctx, tenant, second)
	must(err)
	if count != 1 || snap.Work == nil || snap.Work.ID != order.ID {
		t.Fatal("dispatch ignored priority")
	}
	if err = edit(3, second, 0, false, false, "french"); !errors.Is(err, routing.ErrPendingOffer) {
		t.Fatalf("disabled an offered slot: %v", err)
	}
	must(edit(3, second, 0, true, false, "french")) // unrelated skill may be removed
	must(edit(4, first, 5, true, false, "english"))
	next, err := store.Enqueue(ctx, tenant, queue, "next", "Synthetic")
	must(err)
	count, err = store.Dispatch(ctx, tenant)
	must(err)
	if count != 0 {
		t.Fatal("issued an unskilled or duplicate offer")
	}
	must(edit(5, first, 5, true, true, "french"))
	for _, router := range []*routing.Store{store, routing.New(work)} {
		snap, err = router.Next(ctx, tenant, first)
		must(err)
		if snap.Work != nil {
			t.Fatal("reserve received an early offer")
		}
	}
	exec("UPDATE v2_routing.interactions SET enqueued_at=now()-interval '2 hours' WHERE tenant_id=$1 AND id=$2", tenant, next.ID)
	snap, err = store.Next(ctx, tenant, first)
	must(err)
	if snap.Work == nil || snap.Work.ID != next.ID {
		t.Fatal("missing aged overflow offer")
	}
	t.Log("ACD-1/2/3/6 concurrent policy edits, live offers, priority, slot capacity, skills and reserve aging passed")
}
