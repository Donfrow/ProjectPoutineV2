package routing_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/routing"
)

// TestCoreScale exercises relay process boundaries with independent SQL pools.
// It measures a bounded synthetic backlog, not installed service capacity.
func TestCoreScale(t *testing.T) {
	if os.Getenv("V2_TASKROUTER_QA") == "" {
		t.Skip("run node deploy/local/Test-TaskRouter.cjs")
	}
	if len(os.Getenv("V2_TASKROUTER_QA")) != 64 || os.Getenv("POSTGRES_DB") != "ppv2_taskrouter_qa" {
		t.Fatal("requires disposable taskrouter QA database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 13*time.Second)
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	open := func(role string) *sql.DB {
		db, err := sql.Open("pgx", "host=/var/run/postgresql dbname=ppv2_taskrouter_qa user="+role+" sslmode=disable")
		must(err)
		db.SetMaxOpenConns(3)
		t.Cleanup(func() { db.Close() })
		return db
	}
	owner := open("postgres")
	a, b := routing.NewSessionRouter(open("v2_routing"), nil), routing.NewSessionRouter(open("v2_routing"), nil)
	run := func(query string, args ...any) {
		t.Helper()
		_, err := owner.ExecContext(ctx, query, args...)
		must(err)
	}
	type scope struct {
		tenant, agent, queue, generation string
		token                            [32]byte
		target                           int
	}
	scopes := []scope{{target: 72}, {target: 44}}
	for i := range scopes {
		s := &scopes[i]
		must(owner.QueryRowContext(ctx, "SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid()").Scan(&s.tenant, &s.agent, &s.queue))
		run(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES ($1,$2,'Scale QA',decode('00','hex'))`, s.tenant, fmt.Sprintf("scale-qa-%d", i))
		run(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES($1,$2,'Scale QA')`, s.tenant, s.queue)
		run(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
 VALUES($1,$2,'scale@example.invalid','QA','agent',decode('00','hex'),decode('00','hex'))`, s.tenant, s.agent)
		s.token = sha256.Sum256([]byte(s.agent))
		run(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at)
 VALUES($1,$2,$3,clock_timestamp()+interval '1 minute')`, s.tenant, s.agent, s.token[:])
		snapshot, err := a.SetPresence(ctx, s.tenant, s.agent, s.token, true)
		must(err)
		if snapshot.Presence == nil {
			t.Fatal("missing presence")
		}
		s.generation = snapshot.Presence.Generation
		// Seed one delayed queue head. All remaining work arrives through CreateTask.
		run(`INSERT INTO v2_routing.intake_outbox(tenant_id,queue_id,external_id,subject,dispatch_after)
 VALUES($1,$2,'burst-0','Synthetic',clock_timestamp()+interval '1 minute')`, s.tenant, s.queue)
	}
	started := time.Now()
	for n := 1; n < scopes[0].target; n++ {
		for _, s := range scopes {
			if n >= s.target {
				continue
			}
			receipt, err := a.CreateTask(ctx, s.tenant, s.queue, fmt.Sprintf("burst-%d", n), "Synthetic")
			must(err)
			if receipt.State != "received" {
				t.Fatal("backlog jumped a delayed queue head")
			}
		}
	}
	run(`UPDATE v2_routing.intake_outbox SET dispatch_after=clock_timestamp() WHERE tenant_id IN ($1,$2) AND delivered_at IS NULL`, scopes[0].tenant, scopes[1].tenant)
	start := func(store *routing.Store) func() {
		worker, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); store.RelayIntake(worker) }()
		return func() { stop(); <-done }
	}
	progress := func(minimum int) {
		t.Helper()
		for {
			all := true
			for _, s := range scopes {
				var count int
				must(owner.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.intake_outbox WHERE tenant_id=$1 AND delivered_at IS NOT NULL`, s.tenant).Scan(&count))
				if count < min(minimum, s.target) {
					all = false
				}
			}
			if all {
				return
			}
			time.Sleep(30 * time.Millisecond)
		}
	}
	heartbeat := func() {
		t.Helper()
		for _, s := range scopes {
			lease, err := b.Heartbeat(ctx, s.tenant, s.agent, s.token, s.generation)
			must(err)
			if lease.Generation != s.generation || !lease.ExpiresAt.After(time.Now()) {
				t.Fatal("presence lost across replica change")
			}
		}
	}
	drainStart := time.Now()
	stopA := start(a)
	defer stopA()
	progress(1)
	heartbeat()
	stopB := start(b)
	defer stopB()
	progress(17)
	stopA()
	heartbeat()
	var remaining int
	must(owner.QueryRowContext(ctx, `SELECT count(*) FROM v2_routing.intake_outbox WHERE tenant_id=$1 AND delivered_at IS NULL`, scopes[0].tenant).Scan(&remaining))
	if remaining == 0 {
		t.Fatal("no backlog left at scale-in")
	}
	progress(scopes[0].target)
	stopB()
	heartbeat()
	for _, s := range scopes {
		var complete bool
		must(owner.QueryRowContext(ctx, `SELECT
 (SELECT count(*) FROM v2_routing.intake_outbox WHERE tenant_id=$1)=$2
 AND (SELECT count(*) FROM v2_routing.interactions WHERE tenant_id=$1)=$2
 AND (SELECT count(*) FROM v2_routing.outbox WHERE tenant_id=$1)=$2
 AND (SELECT count(DISTINCT o.event_id) FROM v2_routing.intake_outbox o
 JOIN v2_routing.interactions i USING(tenant_id,id,external_id,queue_id)
 JOIN v2_routing.outbox e ON e.tenant_id=i.tenant_id AND e.interaction_id=i.id
 WHERE o.tenant_id=$1 AND o.delivered_at IS NOT NULL AND i.state='pending'
 AND e.event_kind='interaction.enqueued' AND e.revision=1)=$2`, s.tenant, s.target).Scan(&complete))
		if !complete {
			t.Fatal("missing, duplicate or mismatched handoff")
		}
	}
	t.Logf("two tenants, 72 + 44 receipts, relays 1→2→1, larger queue at scale-in %d, drain %s, total %s", remaining, time.Since(drainStart), time.Since(started))
}
