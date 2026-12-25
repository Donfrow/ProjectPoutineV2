package routing_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/redis/go-redis/v9"
	"projectpoutinev2/internal/redismatch"
	"projectpoutinev2/internal/routing"
)

type logoutMatcher struct {
	routing.CandidateMatcher
	logout func()
}

func (m logoutMatcher) Prepare(ctx context.Context, tenant string, snapshot routing.CandidateSnapshot, limit int) ([]routing.Candidate, error) {
	batch, err := m.CandidateMatcher.Prepare(ctx, tenant, snapshot, limit)
	m.logout()
	return batch, err
}

// TestTaskRouterRecovery runs only inside Test-TaskRouter.cjs's loopback-only lab.
func TestTaskRouterRecovery(t *testing.T) {
	password := os.Getenv("V2_TASKROUTER_QA")
	if password == "" {
		t.Skip("run node deploy/local/Test-TaskRouter.cjs")
	}
	if len(password) != 64 || os.Getenv("POSTGRES_DB") != "ppv2_taskrouter_qa" {
		t.Fatal("requires disposable taskrouter QA database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(user string) *sql.DB {
		db, err := sql.Open("pgx", "host=/var/run/postgresql dbname=ppv2_taskrouter_qa user="+user+" sslmode=disable")
		must(err)
		t.Cleanup(func() { db.Close() })
		return db
	}
	owner, work := open("postgres"), open("v2_routing")
	run := func(query string, args ...any) {
		t.Helper()
		_, err := owner.ExecContext(ctx, query, args...)
		must(err)
	}
	var tenant, agent, second, queue, blocked string
	must(owner.QueryRowContext(ctx, `SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid()`).Scan(&tenant, &agent, &second, &queue, &blocked))
	run(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES ($1,'router-qa','QA',decode('00','hex'))`, tenant)
	run(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'Open'),($1,$3,'Blocked')`, tenant, queue, blocked)
	addAgent := func(id string, available bool) {
		run(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
VALUES($1,$2,$3,'QA','agent',decode('00','hex'),decode('00','hex'))`, tenant, id, id+"@example.invalid")
		run(`INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id) VALUES ($1,$2,$3)`, tenant, queue, id)
		run(`INSERT INTO v2_routing.agent_state(tenant_id,agent_id,available) VALUES($1,$2,$3)`, tenant, id, available)
		run(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
VALUES($1,$2,sha256($2::uuid::text::bytea),clock_timestamp()+interval '5 minutes')`, tenant, id)
	}
	addAgent(agent, true)
	addAgent(second, false)
	const addr = "127.0.0.1:6379"
	matcher := redismatch.New(addr, password)
	defer matcher.Close()
	testChannelFanout(t, matcher, tenant)
	store := routing.NewSessionRouter(work, matcher)
	acquire := func(id string) routing.Presence {
		t.Helper()
		snap, err := store.SetPresence(ctx, tenant, id, sha256.Sum256([]byte(id)), true)
		must(err)
		if snap.Presence == nil || snap.Presence.Generation == "" {
			t.Fatal("missing presence")
		}
		return *snap.Presence
	}
	expire := func(id string) {
		run("UPDATE v2_identity.agent_presence SET expires_at=clock_timestamp()-interval '1 second' WHERE tenant_id=$1 AND user_id=$2", tenant, id)
	}
	admin := redis.NewClient(&redis.Options{Addr: addr, Password: password})
	defer admin.Close()
	wait := func(check func() bool, reason string) {
		t.Helper()
		until := time.Now().Add(8 * time.Second)
		for time.Now().Before(until) {
			if check() {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal(reason)
	}
	ready := func(port string, status int) {
		t.Helper()
		client := http.Client{Timeout: time.Second}
		wait(func() bool {
			r, err := client.Get("http://127.0.0.1:" + port + "/readyz")
			if err != nil {
				return false
			}
			r.Body.Close()
			return r.StatusCode == status
		}, "unexpected readiness on port "+port)
	}
	start := func(port string) func() {
		t.Helper()
		cmd := exec.CommandContext(ctx, "/tmp/taskrouter")
		cmd.Env = []string{"ROUTING_DB=postgres://v2_routing:" + password + "@127.0.0.1/ppv2_taskrouter_qa?sslmode=disable",
			"MATCH_REDIS_ADDR=" + addr, "MATCH_REDIS_PASSWORD=" + password, "ROUTER_HEALTH_ADDR=127.0.0.1:" + port}
		cmd.Stderr = os.Stderr
		must(cmd.Start())
		stop := func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}
		t.Cleanup(stop)
		ready(port, 204)
		return stop
	}
	enqueue := func(q, external string) string {
		t.Helper()
		item, err := store.Enqueue(ctx, tenant, q, external, "Synthetic task")
		must(err)
		return item.ID
	}
	state := func(id string) string {
		t.Helper()
		var value string
		must(owner.QueryRowContext(ctx, `SELECT state||':'||coalesce(assigned_agent_id::text,'')||':'||revision::text FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, tenant, id).Scan(&value))
		return value
	}
	expect := func(id, want string) {
		t.Helper()
		if got := state(id); got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
	testDispatchPriority(t, owner, work, matcher)
	head := enqueue(blocked, "blocked")
	first := enqueue(queue, "first")
	if enqueue(queue, "first") != first {
		t.Fatal("duplicate intake")
	}
	next := enqueue(queue, "next")
	// A session alone cannot receive work, even with persisted availability.
	_, err := store.Next(ctx, tenant, agent)
	must(err)
	expect(first, "pending::1")
	session := sha256.Sum256([]byte(agent))
	lease := acquire(agent)
	renewed, err := store.Heartbeat(ctx, tenant, agent, session, lease.Generation)
	must(err)
	if renewed.Generation != lease.Generation || !renewed.ExpiresAt.After(lease.ExpiresAt) {
		t.Fatal("invalid renewal")
	}
	other := sha256.Sum256([]byte("other"))
	run(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,clock_timestamp()+interval '1 minute')`, tenant, agent, other[:])
	for _, available := range []bool{false, true} {
		if _, err := store.SetPresence(ctx, tenant, agent, other, available); !errors.Is(err, routing.ErrConflict) {
			t.Fatal("other session changed live availability", err)
		}
	}
	if _, err := store.Heartbeat(ctx, tenant, agent, other, lease.Generation); !errors.Is(err, routing.ErrConflict) {
		t.Fatal("wrong session renewed", err)
	}
	expiryRace := routing.NewSessionRouter(work, logoutMatcher{matcher, func() { expire(agent) }})
	_, err = expiryRace.Next(ctx, tenant, agent)
	must(err)
	expect(first, "pending::1")
	if _, err = store.Heartbeat(ctx, tenant, agent, session, lease.Generation); !errors.Is(err, routing.ErrConflict) {
		t.Fatal("expired lease renewed", err)
	}
	fresh := acquire(agent)
	if _, err = store.Heartbeat(ctx, tenant, agent, session, lease.Generation); !errors.Is(err, routing.ErrConflict) {
		t.Fatal("stale generation renewed", err)
	}
	// Revoke the selected agent after the real Redis response but before
	// PostgreSQL admission. The stale proposal cannot take a queue slot.
	racing := routing.NewSessionRouter(work, logoutMatcher{matcher, func() {
		run("DELETE FROM v2_identity.sessions WHERE tenant_id=$1 AND user_id=$2 AND token_hash=$3", tenant, agent, session[:])
	}})
	n, err := racing.Dispatch(ctx, tenant)
	must(err)
	if n != 0 {
		t.Fatal("revoked agent received work")
	}
	if _, err = store.Heartbeat(ctx, tenant, agent, session, fresh.Generation); !errors.Is(err, routing.ErrConflict) {
		t.Fatal("revoked session renewed", err)
	}
	if p, err := store.Presence(ctx, tenant, agent, other); err != nil || p.Generation != "" {
		t.Fatal("second login inherited revoked presence", err)
	}
	expect(first, "pending::1")
	run(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
VALUES($1,$2,sha256($2::uuid::text::bytea),clock_timestamp()+interval '5 minutes')`, tenant, agent)
	acquire(agent)
	// Hold the outbox insertion after the offer update. Kill the router at
	// that exact boundary and verify neither half of the transaction survives.
	barrier, err := owner.BeginTx(ctx, nil)
	must(err)
	defer barrier.Rollback()
	_, err = barrier.ExecContext(ctx, "LOCK TABLE v2_routing.outbox IN ACCESS EXCLUSIVE MODE")
	must(err)
	crash := start("18081")
	wait(func() bool {
		var blocked bool
		must(owner.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE relation='v2_routing.outbox'::regclass
			AND mode='RowExclusiveLock' AND NOT granted)`).Scan(&blocked))
		return blocked
	}, "router did not reach offer outbox write")
	crash()
	must(barrier.Rollback())
	_, err = routing.InTenant(ctx, work, tenant, func(*sql.Tx) (bool, error) { return true, nil })
	must(err)
	expect(first, "pending::1")
	// CAP-1. A policy written while all dispatchers are down must be
	// observed before the first post-replacement offer.
	setSynthetic := func(enabled bool) {
		run(`UPDATE v2_routing.agent_state SET capacity_revision=capacity_revision+1,
			channel_limits=jsonb_set(channel_limits,'{synthetic,ready}',to_jsonb($3::boolean))
			WHERE tenant_id=$1 AND agent_id=$2`, tenant, agent, enabled)
	}
	setSynthetic(false)
	stopA := start("18081")
	stopB := start("18082")
	paused, err := store.Next(ctx, tenant, agent)
	must(err)
	if paused.Work != nil || *paused.ChannelLimits["synthetic"].Ready {
		t.Fatal("restarted workers or Next ignored paused channel")
	}
	expect(first, "pending::1")
	run("ALTER TABLE v2_routing.agent_state DISABLE TRIGGER validate_channel_limits")
	ready("18081", 503)
	run("ALTER TABLE v2_routing.agent_state ENABLE TRIGGER validate_channel_limits")
	ready("18081", 204)
	setSynthetic(true)
	wait(func() bool { return state(first) == "offered:"+agent+":2" }, "queued work not recovered on startup")
	expect(head, "pending::1")
	expect(next, "pending::1")
	readTiming := func() [2]time.Time {
		var times [2]time.Time
		must(owner.QueryRowContext(ctx, "SELECT enqueued_at,offer_expires_at FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2", tenant, first).Scan(&times[0], &times[1]))
		return times
	}
	times := readTiming()
	stopA()
	stopB()
	recovered := start("18081")
	snapshot, err := store.Agent(ctx, tenant, agent)
	must(err)
	if snapshot.Work == nil || snapshot.Work.ID != first || snapshot.Work.Revision != 2 || readTiming() != times {
		t.Fatal("restart replaced a live offer or reset its original rank/deadline")
	}
	recovered()
	// Lose all process state, expire the offer and wake the second agent with no listeners.
	run(`UPDATE v2_routing.interactions SET offer_expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, first)
	acquire(second)
	start("18081")
	start("18082")
	wait(func() bool { return state(first) == "offered:"+second+":4" }, "missing reassignment")
	_, err = store.Transition(ctx, tenant, agent, first, "accept", 2)
	if err == nil {
		t.Fatal("accepted stale offer")
	}
	_, err = store.Transition(ctx, tenant, second, first, "accept", 4)
	must(err)
	expire(second)
	stale, err := store.Next(ctx, tenant, second)
	must(err)
	if stale.Available || stale.Work == nil || stale.Work.State != "active" {
		t.Fatal("expiry changed active work or left agent available")
	}
	expect(first, "active:"+second+":5")
	t.Log("restart, blocked head, FIFO, expiry, ownership and acceptance passed")

	// Fail the production matching command while an otherwise eligible agent becomes available.
	must(admin.Do(ctx, "ACL", "SETUSER", "v2_matcher", "-eval").Err())
	ready("18081", 503)
	acquire(agent)
	if _, err = store.Next(ctx, tenant, agent); !errors.Is(err, routing.ErrMatcherUnavailable) {
		t.Fatalf("unexpected matcher outage result: %v", err)
	}
	expect(next, "pending::1")
	run(`DELETE FROM v2_identity.sessions WHERE user_id=$1`, agent)
	must(admin.Do(ctx, "ACL", "SETUSER", "v2_matcher", "+eval").Err())
	ready("18081", 204)
	_, err = store.Next(ctx, tenant, second)
	must(err)
	expect(next, "pending::1")
	run(`UPDATE v2_identity.tenants SET active=false WHERE id=$1`, tenant)
	run(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
VALUES($1,$2,sha256($2::uuid::text::bytea),clock_timestamp()+interval '5 minutes')`, tenant, agent)
	_, err = store.Dispatch(ctx, tenant)
	must(err)
	expect(next, "pending::1")
	run(`UPDATE v2_identity.tenants SET active=true WHERE id=$1`, tenant)
	acquire(agent)
	results := make(chan error, 8)
	for range 8 {
		go func() { _, err := store.Next(ctx, tenant, agent); results <- err }()
	}
	for range 8 {
		must(<-results)
	}
	expect(next, "offered:"+agent+":2")
	expect(first, "active:"+second+":5")
	var count int
	must(owner.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1 AND event_kind='offer.created'`, tenant).Scan(&count))
	if count != 3 {
		t.Fatalf("got %d offers want 3", count)
	}
	t.Log("Redis outage, revoked session, tenant suspension, two replicas and concurrent Next passed")

	// A committed offer must still expire without a working matcher. An idle
	// backup agent makes the failed Redis round trip part of the expiry sweep.
	var backup string
	must(owner.QueryRowContext(ctx, "SELECT gen_random_uuid()").Scan(&backup))
	addAgent(backup, true)
	acquire(backup)
	must(admin.Do(ctx, "ACL", "SETUSER", "v2_matcher", "-eval").Err())
	ready("18082", 503)
	run(`UPDATE v2_routing.interactions SET offer_expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, next)
	wait(func() bool { return state(next) == "pending::3" }, "matcher failure rolled back expiry")
	must(admin.Do(ctx, "ACL", "SETUSER", "v2_matcher", "+eval").Err())
	wait(func() bool { return state(next) == "offered:"+backup+":4" }, "missing reassignment after Redis recovery")
	t.Log("expiry during matcher failure and automatic reassignment passed")
}

// D-8. Exercise the real Redis script at the same fan-out as the wire
// budget test. Use distinct agent and task identities and a blocked head.
func testChannelFanout(t *testing.T, matcher routing.CandidateMatcher, tenant string) {
	snapshot := routing.CandidateSnapshot{}
	lanes := []string{}
	for i := range 2000 {
		id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		snapshot.Tasks = append(snapshot.Tasks, routing.PendingCandidate{ID: id, QueueID: id, Revision: "9223372036854775807"})
		if i >= 1986 {
			lanes = append(lanes, id)
		}
	}
	for i := range 4096 {
		id := fmt.Sprintf("10000000-0000-4000-8000-%012d", i+1)
		snapshot.Agents = append(snapshot.Agents, routing.ReadyCandidate{ID: id, QueueIDs: lanes})
	}
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	got, err := matcher.Prepare(ctx, tenant, snapshot, 16)
	if err != nil || ctx.Err() != nil || len(got) != 14 {
		t.Fatalf("maximum Redis snapshot returned %d candidates: %v, %v", len(got), err, ctx.Err())
	}
	for i, candidate := range got {
		if candidate.ID != lanes[i] || candidate.AgentID != snapshot.Agents[i].ID || candidate.Revision != "9223372036854775807" {
			t.Fatal("large snapshot changed queue ordering or identity")
		}
	}
	t.Logf("CAP-1 maximum Redis fan-out, 14 eligible tasks after 1986 blocked, %v", time.Since(start))
}
