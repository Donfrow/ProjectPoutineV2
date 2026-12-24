package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/routing"
)

type drLoadSample struct {
	start, end time.Time
	id         string
}

// Nearest-rank latencies include pooled connection waits and durable commits.
func drLoadPercentiles(samples []drLoadSample) [4]int64 {
	us := make([]int64, len(samples))
	for i, s := range samples {
		us[i] = (s.end.Sub(s.start).Nanoseconds() + 999) / 1000
	}
	sort.Slice(us, func(i, j int) bool { return us[i] < us[j] })
	return [4]int64{us[len(us)/2-1], us[len(us)*95/100-1], us[len(us)*99/100-1], us[len(us)-1]}
}

func TestDRLoad(t *testing.T) {
	if os.Getenv("V2_DR_PHASE") != "load" {
		t.Skip("disposable DR load phase only")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := pgx.ParseConfig("host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable")
	check(err)
	admin := stdlib.OpenDB(*cfg)
	defer admin.Close()
	db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(c context.Context, p *pgx.Conn) error { _, err := p.Exec(c, "SET ROLE v2_routing"); return err }))
	defer db.Close()
	db.SetMaxOpenConns(5)
	db.SetMaxIdleConns(5)
	router := routing.New(db)
	type scope struct{ tenant, queue string }
	create := func() scope {
		var tenant string
		check(admin.QueryRowContext(ctx, "INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES(gen_random_uuid(),'dr-'||gen_random_uuid()::text,'DR load','x') RETURNING id").Scan(&tenant))
		q, err := router.CreateQueue(ctx, tenant, "Load queue")
		check(err)
		return scope{tenant, q.ID}
	}
	quiet, noisy := create(), create()
	const subject = "Synthetic load"
	enqueue := func(s scope, n int) (routing.Interaction, error) {
		return router.Enqueue(ctx, s.tenant, s.queue, fmt.Sprintf("load-%d", n), subject)
	}
	run := func(s scope, first int, out []drLoadSample) error {
		for i := range out {
			start := time.Now()
			item, err := enqueue(s, first+i)
			end := time.Now()
			if err != nil {
				return err
			}
			if item.ID == "" || item.QueueID != s.queue || item.State != "pending" {
				return errors.New("wrong enqueue result")
			}
			out[i] = drLoadSample{start, end, item.ID}
		}
		return nil
	}
	solo := make([]drLoadSample, 100)
	check(run(quiet, 0, solo))
	q, n := make([]drLoadSample, 100), make([]drLoadSample, 400)
	var ready, done sync.WaitGroup
	ready.Add(5)
	gate := make(chan struct{})
	var errs [5]error
	for i := range 5 {
		done.Go(func() {
			ready.Done()
			<-gate
			if i == 4 {
				errs[i] = run(quiet, 100, q)
			} else {
				errs[i] = run(noisy, i*100, n[i*100:(i+1)*100])
			}
		})
	}
	ready.Wait()
	start := time.Now()
	close(gate)
	done.Wait()
	elapsed := (time.Since(start).Nanoseconds() + 999) / 1000
	for _, err := range errs {
		check(err)
	}
	overlap := 0
	for _, a := range q {
		for _, b := range n {
			if a.start.Before(b.end) && b.start.Before(a.end) {
				overlap++
				break
			}
		}
	}
	if overlap == 0 {
		t.Fatal("no observed overlap")
	}
	ids := map[string]bool{}
	for _, batch := range [][]drLoadSample{solo, q, n} {
		for _, s := range batch {
			if ids[s.id] {
				t.Fatal("duplicate interaction")
			}
			ids[s.id] = true
		}
	}
	// Omit tenant predicates deliberately: runtime-role RLS must exclude all
	// foreign interactions and outbox rows even when their exact IDs are known.
	audit := func(s scope, want, live int) {
		t.Helper()
		_, err := routing.InTenant(ctx, db, s.tenant, func(tx *sql.Tx) (int, error) {
			var count, distinct, active, events, uniqueEvents int
			var safe bool
			err := tx.QueryRowContext(ctx, "SELECT count(*), count(DISTINCT external_id), count(*) FILTER (WHERE state<>'completed'), bool_and(tenant_id=$1 AND queue_id=$2) FROM v2_routing.interactions", s.tenant, s.queue).Scan(&count, &distinct, &active, &safe)
			if err != nil {
				return 0, err
			}
			err = tx.QueryRowContext(ctx, "SELECT count(*), count(DISTINCT interaction_id) FROM v2_routing.outbox WHERE event_kind='interaction.enqueued'").Scan(&events, &uniqueEvents)
			if err != nil {
				return 0, err
			}
			if !safe || count != want || distinct != want || active != live || events != want || uniqueEvents != want {
				return 0, fmt.Errorf("scope/admission mismatch: %d/%d/%d/%d/%d", count, distinct, active, events, uniqueEvents)
			}
			return count, nil
		})
		check(err)
	}
	audit(quiet, 200, 200)
	audit(noisy, 400, 400)
	if _, err := router.Enqueue(ctx, quiet.tenant, noisy.queue, "cross", subject); !errors.Is(err, routing.ErrNotFound) {
		t.Fatalf("foreign queue: %v", err)
	}
	for i := 400; i < 1000; i++ {
		_, err := enqueue(noisy, i)
		check(err)
	}
	if _, err := enqueue(noisy, 1000); !errors.Is(err, routing.ErrConflict) {
		t.Fatalf("noisy cap: %v", err)
	}
	existing, err := enqueue(noisy, 0)
	check(err)
	if existing.ID != n[0].id {
		t.Fatal("full tenant replay changed identity")
	}
	if _, err := router.Enqueue(ctx, noisy.tenant, noisy.queue, "load-0", "changed"); !errors.Is(err, routing.ErrConflict) {
		t.Fatal("altered replay accepted")
	}
	_, err = enqueue(quiet, 200)
	check(err)
	audit(quiet, 201, 201)
	audit(noisy, 1000, 1000)
	var agent string
	check(admin.QueryRowContext(ctx, "INSERT INTO v2_identity.users(tenant_id,email,display_name,role,salt,password_hash) VALUES($1,'load@fixture.invalid','Load','agent','x','x') RETURNING id", noisy.tenant).Scan(&agent))
	check(router.AddMember(ctx, noisy.tenant, noisy.queue, agent))
	_, err = router.SetAvailable(ctx, noisy.tenant, agent, true)
	check(err)
	snap, err := router.Next(ctx, noisy.tenant, agent)
	check(err)
	for _, action := range []string{"accept", "wrap", "complete"} {
		if snap.Work == nil {
			t.Fatalf("missing work before %s", action)
		}
		snap, err = router.Transition(ctx, noisy.tenant, agent, snap.Work.ID, action, snap.Work.Revision)
		check(err)
	}
	if snap.Work != nil {
		t.Fatal("agent capacity retained after completion")
	}
	retry, err := enqueue(noisy, 1000)
	check(err)
	replay, err := enqueue(noisy, 1000)
	check(err)
	if retry.ID == "" || retry.ID != replay.ID {
		t.Fatal("retry duplicated")
	}
	audit(noisy, 1001, 1000)
	payload, err := json.Marshal(map[string]any{"baseline": drLoadPercentiles(solo), "quiet": drLoadPercentiles(q), "noisy": drLoadPercentiles(n), "elapsedUs": elapsed, "overlap": overlap})
	check(err)
	fmt.Println("LOAD " + string(payload))
}
