package routing_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/queueposition"
	"projectpoutinev2/internal/routing"
)

// CAP-1/2, ACD-2/3/6. Exercise the actual Redis matcher, SQL fallback and
// allocation trigger on the same two memberships before starting the daemon.
func testChannelCapacity(t *testing.T, owner, work *sql.DB, router *routing.Store, admin routing.CampaignActor) {
	t.Helper()
	ctx, tenant := t.Context(), admin.Tenant
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	expect := func(err error, code string) {
		t.Helper()
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != code {
			t.Fatalf("expected SQLSTATE %s, got %v", code, err)
		}
	}
	var agent string
	must(owner.QueryRowContext(ctx, `INSERT INTO v2_identity.users(tenant_id,email,display_name,role,salt,password_hash)
 VALUES($1,'channels@example.invalid','Channels','agent',decode('00','hex'),decode('00','hex')) RETURNING id`, tenant).Scan(&agent))
	session := sha256.Sum256([]byte(agent))
	_, err := owner.ExecContext(ctx, "INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '5 minutes')", tenant, agent, session[:])
	must(err)
	_, err = router.SetPresence(ctx, tenant, agent, session, true)
	must(err)
	queue := func(name string) string {
		t.Helper()
		q, err := router.CreateQueue(ctx, tenant, name)
		must(err)
		must(router.AddMember(ctx, tenant, q.ID, agent))
		return q.ID
	}
	a, b := queue("First channel queue"), queue("Second channel queue")
	// The two different queues start at the same agent-wide revision.
	edit := func(q string, smsMax int, ready bool) routing.PriorityChange {
		t.Helper()
		p, err := router.QueuePriority(ctx, admin, q)
		must(err)
		m := &p.Members[0]
		*m.DigitalMax = 3
		m.ChannelLimits["chat"] = routing.ChannelLimit{Ready: new(false), Max: 1}
		m.ChannelLimits["sms"] = routing.ChannelLimit{Ready: &ready, Max: smsMax}
		m.ChannelLimits["whatsapp"] = routing.ChannelLimit{Ready: new(true), Max: 1}
		return routing.PriorityChange{Revision: p.Revision, RequiredSkill: &p.RequiredSkill, OverflowSeconds: &p.OverflowSeconds, Member: m}
	}
	left, right := edit(a, 1, true), edit(b, 1, true)
	results := make(chan error, 2)
	for q, in := range map[string]routing.PriorityChange{a: left, b: right} {
		go func() {
			_, err := router.ChangePriority(ctx, admin, q, in)
			results <- err
		}()
	}
	x, y := <-results, <-results
	if x != nil {
		x, y = y, x
	}
	if x != nil || !errors.Is(y, routing.ErrConflict) {
		t.Fatalf("competing channel edits: %v %v", x, y)
	}

	head, err := router.Enqueue(ctx, tenant, a, "chat:paused", "Synthetic")
	must(err)
	sms, err := router.Enqueue(ctx, tenant, a, "sms:first", "Synthetic")
	must(err)
	later, err := router.Enqueue(ctx, tenant, b, "sms:second", "Synthetic")
	must(err)
	offered, err := router.Dispatch(ctx, tenant)
	must(err)
	snap, err := router.Agent(ctx, tenant, agent)
	must(err)
	if offered != 1 || snap.Work == nil || snap.Work.ID != sms.ID || snap.ChannelOccupied["sms"] != 1 {
		t.Fatal("Redis did not skip a paused chat for the first SMS")
	}
	offered, err = router.Dispatch(ctx, tenant)
	must(err)
	if offered != 0 {
		t.Fatal("new work bypassed a paused channel or full cross-queue SMS limit")
	}
	_, err = owner.ExecContext(ctx, "UPDATE v2_routing.interactions SET external_id='mailbox:changed' WHERE tenant_id=$1 AND id=$2", tenant, sms.ID)
	expect(err, "23514")
	const direct = `INSERT INTO v2_routing.interactions(tenant_id,queue_id,assigned_agent_id,external_id,subject,state)
 VALUES ($1,$2,$3,$4||':'||gen_random_uuid()::text,'Synthetic','active')`
	for _, ch := range []string{"sms", "chat"} {
		_, err = owner.ExecContext(ctx, direct, tenant, b, agent, ch)
		expect(err, "23505")
	}
	// A later email can be picked up manually despite both blocked heads.
	_, err = router.EnqueueMailbox(ctx, tenant, b, strings.Repeat("a", 64))
	must(err)
	snap, err = routing.New(work).Next(ctx, tenant, agent)
	must(err)
	if len(snap.Assignments) != 2 || snap.ChannelOccupied["sms"] != 1 || snap.ChannelOccupied["email"] != 1 {
		t.Fatal("SQL matching disagreed with Redis or failed to fill the email slot")
	}

	// QPW-2/10. Pausing a channel does not change who competes. Five SMS
	// samples give 60s AHT. The slower emails must not leak into this average.
	_, err = owner.ExecContext(ctx, `WITH samples AS (
 INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,assigned_agent_id,state,revision)
 SELECT $1,$2,prefix||n,'Synthetic',$3,'completed',4 FROM generate_series(1,5)n CROSS JOIN (VALUES('sms:sample'),('mailbox:sample')) p(prefix)
 RETURNING tenant_id,id,assigned_agent_id,external_id)
 INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,agent_id,occurred_at)
 SELECT tenant_id,id,r,k,assigned_agent_id,now()-CASE WHEN r=4 THEN interval '1 minute' WHEN external_id LIKE 'sms:%' THEN interval '2 minutes' ELSE interval '8 minutes' END
 FROM samples CROSS JOIN (VALUES(2,'offer.accepted'),(4,'interaction.completed')) v(r,k)`, tenant, b, agent)
	must(err)
	position, err := router.AgentPosition(ctx, tenant, agent, head.ID, session)
	must(err)
	if position.State != queueposition.Pending || position.Position != 1 || position.Wait == nil || position.Wait.Reason != queueposition.NoServingAgents {
		t.Fatalf("invalid paused position: %+v wait=%+v", position, position.Wait)
	}
	checkWait := func(seconds int64) {
		t.Helper()
		p, err := router.AgentPosition(ctx, tenant, agent, later.ID, session)
		must(err)
		if p.Position != 2 || p.Wait == nil || !p.Wait.Available || p.Wait.Samples != 5 || p.Wait.AverageHandleSeconds != 60 || p.Wait.Seconds != seconds {
			t.Fatalf("expected wait %ds at position two, got %+v wait=%+v", seconds, p, p.Wait)
		}
	}
	checkWait(90) // S=1, F=0 due to the SMS limit.
	_, err = router.ChangePriority(ctx, admin, b, edit(b, 4, true))
	must(err)
	checkWait(10) // S=3, F=1 because the SMS and email each occupy one slot.
	_, err = router.ChangePriority(ctx, admin, a, edit(a, 1, false))
	must(err)
	revision := snap.Work.Revision
	for _, action := range []string{"accept", "wrap", "complete"} {
		snap, err = router.Transition(ctx, tenant, agent, sms.ID, action, revision)
		must(err)
		if (snap.ChannelOccupied["sms"] == 1) != (action != "complete") || snap.ChannelOccupied["email"] != 1 {
			t.Fatalf("paused SMS occupancy changed incorrectly during %s", action)
		}
		revision++
	}
	// A direct assignment waiting for a channel pause must see the committed
	// revision when it takes the row lock, even with two free shared slots.
	pause, err := owner.BeginTx(ctx, nil)
	must(err)
	defer pause.Rollback()
	var writer int
	must(pause.QueryRowContext(ctx, `UPDATE v2_routing.agent_state
 SET channel_limits=jsonb_set(channel_limits,'{customapi,ready}','false'), capacity_revision=capacity_revision+1
 WHERE tenant_id=$1 AND agent_id=$2 RETURNING pg_backend_pid()`, tenant, agent).Scan(&writer))
	go func() {
		_, err := owner.ExecContext(ctx, direct, tenant, b, agent, "customapi")
		results <- err
	}()
	until := time.Now().Add(3 * time.Second)
	for {
		var waiting bool
		must(pause.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_locks
 WHERE NOT granted AND $1=ANY(pg_blocking_pids(pid)))`, writer).Scan(&waiting))
		if waiting {
			break
		}
		if time.Now().After(until) {
			t.Fatal("assignment did not wait for the concurrent channel edit")
		}
		time.Sleep(10 * time.Millisecond)
	}
	must(pause.Commit())
	expect(<-results, "23505")
	// Two free shared slots but just one WhatsApp slot across both queues.
	for _, q := range []string{a, b} {
		go func() {
			_, err := owner.ExecContext(ctx, direct, tenant, q, agent, "whatsapp")
			results <- err
		}()
	}
	x, y = <-results, <-results
	if x != nil {
		x, y = y, x
	}
	must(x)
	expect(y, "23505")
	_, err = router.ChangePriority(ctx, admin, a, edit(a, 1, true))
	must(err)
	offered, err = router.Dispatch(ctx, tenant)
	must(err)
	snap, err = router.Agent(ctx, tenant, agent)
	must(err)
	if offered != 1 || len(snap.Assignments) != 3 || snap.ChannelOccupied["sms"] != 1 || snap.ChannelOccupied["whatsapp"] != 1 || snap.ChannelOccupied["email"] != 1 {
		t.Fatal("restoring SMS did not fill exactly the final shared slot")
	}
	t.Log("CAP-1/2 ACD-2/3/6 QPW-2/10 channel races, blocked heads, scoped waits and preserved offers passed")
}
