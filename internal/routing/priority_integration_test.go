package routing_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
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

	// Both agents have one open offer. Give the second an additional queue
	// so the queue fence and agent-wide capacity fence can be tested apart.
	other, err := store.CreateQueue(ctx, tenant, "Other")
	must(err)
	must(store.AddMember(ctx, tenant, other.ID, second))
	capacity := func(q string, want int, revision int64) error {
		p, err := store.QueuePriority(ctx, admin, q)
		if err != nil {
			return err
		}
		for _, member := range p.Members {
			if member.AgentID == second {
				member.DigitalMax, member.CapacityRevision = &want, &revision
				_, err = store.ChangePriority(ctx, admin, q, routing.PriorityChange{
					Revision: p.Revision, RequiredSkill: &p.RequiredSkill, OverflowSeconds: &p.OverflowSeconds, Member: &member,
				})
				return err
			}
		}
		return routing.ErrNotFound
	}
	must(capacity(other.ID, 2, 1))
	if err := capacity(queue, 3, 1); !errors.Is(err, routing.ErrConflict) {
		t.Fatalf("cross-queue stale capacity write: %v", err)
	}
	expectState := func(err error, code string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != code {
			t.Fatalf("expected SQLSTATE %s, got %v", code, err)
		}
	}
	const direct = `INSERT INTO v2_routing.interactions(tenant_id,queue_id,assigned_agent_id,external_id,subject,state)
	 VALUES ($1,$2,$3,gen_random_uuid()::text,'QA','active')`
	exec(`WITH binding AS (
	 INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,disabled_at) VALUES ($1,$2,gen_random_uuid(),now()) RETURNING *
	), observation AS (
	 INSERT INTO v2_voice.observations(tenant_id,queue_id,binding,id,opened_at)
	 SELECT tenant_id,queue_id,generation,gen_random_uuid(),now() FROM binding RETURNING *
	) INSERT INTO v2_voice.calls(tenant_id,queue_id,binding,id,observation,state,deadline,core_uuid,caller_leg)
	 SELECT tenant_id,queue_id,binding,gen_random_uuid(),id,'parked',now()+interval '1 minute',gen_random_uuid(),gen_random_uuid()
	 FROM observation`, tenant, other.ID)
	const voice = `INSERT INTO v2_routing.interactions(tenant_id,queue_id,assigned_agent_id,external_id,subject,state,voice_deadline,voice_can_answer)
	 SELECT tenant_id,queue_id,$3,'voice:'||id::text,'Local voice call','active',deadline,true
	 FROM v2_voice.calls WHERE tenant_id=$1 AND queue_id=$2`
	// A free slot must not allow an unrelated caller's row through RLS.
	_, err = routing.InTenant(ctx, work, queue, func(tx *sql.Tx) (sql.Result, error) {
		return tx.ExecContext(ctx, direct, tenant, other.ID, second)
	})
	expectState(err, "42501")
	_, err = owner.ExecContext(ctx, voice, tenant, other.ID, second)
	expectState(err, "23505")
	var extra routing.Interaction
	for _, id := range []string{"other-first", "other-second", "other-third"} {
		item, err := store.Enqueue(ctx, tenant, other.ID, id, "QA")
		must(err)
		if id == "other-first" {
			extra = item
		}
	}
	count, err = store.Dispatch(ctx, tenant)
	must(err)
	snap, err = routing.New(work).Next(ctx, tenant, second)
	must(err)
	if count != 1 || len(snap.Assignments) != 2 || snap.DigitalMax != 2 ||
		snap.Assignments[0].Work.ID != order.ID || snap.Assignments[1].Work.ID != extra.ID {
		t.Fatal("Redis and SQL matching disagreed on the two-slot boundary")
	}
	_, err = owner.ExecContext(ctx, direct, tenant, other.ID, second)
	expectState(err, "23505")
	must(capacity(queue, 1, 2))
	revision := snap.Assignments[1].Work.Revision
	_, err = store.Transition(ctx, tenant, second, extra.ID, "accept", revision+1)
	if !errors.Is(err, routing.ErrConflict) {
		t.Fatalf("stale selected work revision: %v", err)
	}
	for _, action := range []string{"accept", "wrap", "complete"} {
		snap, err = store.Transition(ctx, tenant, second, extra.ID, action, revision)
		must(err)
		revision++
		if snap.DigitalMax != 1 || snap.Work == nil || snap.Work.ID != order.ID || snap.Work.State != "offered" ||
			action != "complete" && len(snap.Assignments) != 2 {
			t.Fatal("lower limit changed existing assignments")
		}
	}
	count, err = store.Dispatch(ctx, tenant)
	must(err)
	if count != 0 {
		t.Fatal("lower capacity admitted extra work")
	}
	must(capacity(other.ID, 2, 3))
	for _, router := range []*routing.Store{store, routing.New(work)} {
		go func() { _, err := router.Next(ctx, tenant, second); results <- err }()
	}
	must(<-results)
	must(<-results)
	snap, err = store.Agent(ctx, tenant, second)
	must(err)
	if len(snap.Assignments) != 2 {
		t.Fatal("concurrent requests failed to fill exactly one free slot")
	}
	exec("UPDATE v2_routing.interactions SET offer_expires_at=now()-interval '1 second' WHERE tenant_id=$1 AND id=$2", tenant, order.ID)
	snap, err = store.Agent(ctx, tenant, second)
	must(err)
	if len(snap.Assignments) != 1 || snap.Work.ID == order.ID || snap.Available {
		t.Fatal("expiry did not preserve the unrelated assignment")
	}
	// Concurrent direct inserts do not share a Go transaction. The DB must
	// still admit only the remaining three slots, with no slot reuse.
	must(capacity(queue, 4, 4))
	writes := make(chan error, 4)
	for range 4 {
		go func() { _, e := owner.ExecContext(ctx, direct, tenant, other.ID, second); writes <- e }()
	}
	denied := 0
	for range 4 {
		if e := <-writes; e != nil {
			expectState(e, "23505")
			denied++
		}
	}
	snap, err = store.Agent(ctx, tenant, second)
	must(err)
	if denied != 1 || len(snap.Assignments) != 4 {
		t.Fatal("direct concurrent admissions exceeded or underfilled the four-slot limit")
	}
	exec("UPDATE v2_routing.interactions SET state='completed',offer_expires_at=NULL WHERE tenant_id=$1 AND assigned_agent_id=$2 AND state IN ('active','offered')", tenant, second)
	tx, err := owner.BeginTx(ctx, nil)
	must(err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, voice, tenant, other.ID, second)
	must(err)
	var restored bool
	must(tx.QueryRowContext(ctx, "SELECT nullif(current_setting('app.current_tenant',true),'') IS NULL").Scan(&restored))
	if !restored {
		t.Fatal("elevated insert left tenant scope set")
	}
	_, err = tx.ExecContext(ctx, direct, tenant, other.ID, second)
	expectState(err, "23505")
	must(tx.Rollback())
	t.Log("CAP-1/2 agent-wide slots, admission fencing, expiry, concurrency and safe reduction passed")

	// CAP-1. The database must reject incomplete or malformed maps even when
	// a writer bypasses the API. Include missing fields and explicit nulls.
	for _, expression := range []string{
		"'{}'::jsonb", "'null'::jsonb", "channel_limits - 'chat'",
		"channel_limits || jsonb_build_object('other',channel_limits->'sms')",
		"channel_limits #- '{sms,ready}'", "channel_limits #- '{chat,max}'",
		"jsonb_set(channel_limits,'{email,ready}','null')",
		"jsonb_set(channel_limits,'{email,ready}','1')",
		"jsonb_set(channel_limits,'{email,max}','null')",
		"jsonb_set(channel_limits,'{email,max}','1.5')",
		"jsonb_set(channel_limits,'{email,max}','5')",
		"jsonb_set(channel_limits,'{email,max}','0')",
		"jsonb_set(channel_limits,'{email,max}','\"2\"')",
		"jsonb_set(channel_limits,'{chat,active}','1')",
	} {
		_, err = owner.ExecContext(ctx, "UPDATE v2_routing.agent_state SET channel_limits="+expression+" WHERE tenant_id=$1 AND agent_id=$2", tenant, second)
		expectState(err, "23514")
	}
	testChannelCapacity(t, owner, work, store, admin)
}
