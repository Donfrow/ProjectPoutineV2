//go:build linux

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/routing"
)

// TestDRHistory runs on opposite sides of a physical restore. The synthetic
// publisher can acknowledge before projection, or lose its acknowledgment
// after projection. No external bus or provider participates.
func TestDRHistory(t *testing.T) {
	phase := os.Getenv("V2_DR_PHASE")
	socket := "host=/var/run/postgresql port=5432"
	switch phase {
	case "before":
	case "replay":
		socket = "host=/tmp/dr/socket port=55432"
	default:
		t.Skip("requires isolated physical restore drill")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := pgx.ParseConfig(socket + " dbname=ppv2_offer_qa_next user=postgres sslmode=disable")
	check(err)
	role := func(name string) *sql.DB {
		db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
			_, e := c.Exec(ctx, "SET ROLE "+name)
			return e
		}))
		t.Cleanup(func() { db.Close() })
		return db
	}
	operator := identity.New(role("v2_operator"))
	routerDB := role("v2_routing")
	relay := role("v2_event_relay")
	projector := role("v2_event_projector")
	const slug = "historydr"
	project := func(e history.Event, seq int64) error {
		data, err := json.Marshal(e)
		if err != nil {
			return err
		}
		return history.Project(ctx, projector, e.Subject(), data, seq)
	}
	if phase == "before" {
		timer, e := operator.CreateTenant(ctx, identity.TenantInput{Slug: "timerdr", Name: "Timer recovery", Email: "timer@history.invalid", DisplayName: "Admin", Password: "History-dr-2026!"}, []byte(strings.Repeat("a", 64)))
		check(e)
		timerQueue, e := routing.New(routerDB).CreateQueue(ctx, timer.ID, "Timer")
		check(e)
		agent, e := identity.New(role("v2_identity")).CreateAgent(ctx, timer.ID, identity.AccountInput{Email: "agent@history.invalid", DisplayName: "Agent", Password: "History-dr-2026!"})
		check(e)
		_, e = routing.InTenant(ctx, routerDB, timer.ID, func(tx *sql.Tx) (int, error) {
			_, e := tx.ExecContext(ctx, `INSERT INTO v2_routing.interactions
			(tenant_id,queue_id,assigned_agent_id,state,offer_expires_at,external_id,subject)
			VALUES($1,$2,$3,'offered',clock_timestamp()+interval '1 second','timer','Timer recovery')`, timer.ID, timerQueue.ID, agent.ID)
			return 0, e
		})
		check(e)
		tenant, e := operator.CreateTenant(ctx, identity.TenantInput{Slug: slug, Name: "History recovery", Email: "admin@history.invalid", DisplayName: "Admin", Password: "History-dr-2026!"}, []byte(strings.Repeat("d", 64)))
		check(e)
		router := routing.New(routerDB)
		q, e := router.CreateQueue(ctx, tenant.ID, "Recovery")
		check(e)
		for i := 1; i <= 20; i++ {
			_, e = router.Enqueue(ctx, tenant.ID, q.ID, fmt.Sprintf("dr-%02d", i), "Synthetic request")
			check(e)
		}
		lost := errors.New("synthetic acknowledgment loss")
		for n := int64(1); n <= 8; n++ {
			ok, e := history.RelayOne(ctx, relay, tenant.ID, func(_ context.Context, event history.Event) (int64, error) {
				if n != 4 {
					if err := project(event, n); err != nil {
						return 0, err
					}
				}
				if n == 8 {
					return 0, lost
				}
				return n, nil
			})
			if n == 8 {
				if ok || !errors.Is(e, lost) {
					t.Fatal("missing ambiguous publication", e)
				}
			} else if !ok || e != nil {
				t.Fatal("initial publish failed", e)
			}
		}
		return
	}
	start := time.Now()
	var tenant, timer string
	tenants, err := operator.Tenants(ctx)
	check(err)
	for _, org := range tenants {
		if org.Slug == "timerdr" {
			timer = org.ID
		}
		if org.Slug == slug {
			tenant = org.ID
		}
	}
	if tenant == "" {
		t.Fatal("history fixture missing")
	}
	// A missed offer deadline is owned by the normal router. A second
	// reconciliation must see the same pending revision without another event.
	for range 2 {
		view, e := routing.New(routerDB).Admin(ctx, timer)
		check(e)
		if len(view.Interactions) != 1 || view.Interactions[0].State != "pending" || view.Interactions[0].Revision != 2 {
			t.Fatal("timer did not reconcile once")
		}
	}
	_, err = routing.InTenant(ctx, routerDB, timer, func(tx *sql.Tx) (int, error) {
		var n int
		e := tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_routing.outbox WHERE event_kind='offer.expired' AND revision=2").Scan(&n)
		if e == nil && n != 1 {
			return 0, errors.New("timer event count")
		}
		return n, e
	})
	check(err)
	t.Log("overdue offer reconciled exactly once")
	type record struct {
		event history.Event
		seq   int64
	}
	// Join by immutable business event ID. A high-water mark alone misses
	// sequence 4, and even the row counts match at this cut.
	records := func() []record {
		tx, e := relay.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		check(e)
		defer tx.Rollback()
		_, e = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", tenant)
		check(e)
		rows, e := tx.QueryContext(ctx, `SELECT o.id::text,o.interaction_id::text,o.revision,o.event_kind,o.occurred_at,coalesce(d.stream_sequence,0)
 FROM v2_routing.outbox o LEFT JOIN v2_history.delivery d ON d.tenant_id=o.tenant_id AND d.event_id=o.id
 WHERE o.tenant_id=$1 ORDER BY o.occurred_at,o.id LIMIT 21`, tenant)
		check(e)
		defer rows.Close()
		var items []record
		for rows.Next() {
			r := record{event: history.Event{Version: 1, TenantID: tenant}}
			v := &r.event
			check(rows.Scan(&v.EventID, &v.InteractionID, &v.Revision, &v.Kind, &v.OccurredAt, &r.seq))
			v.OccurredAt = v.OccurredAt.UTC()
			items = append(items, r)
		}
		check(rows.Err())
		if len(items) != 20 {
			t.Fatal("outbox count", len(items))
		}
		return items
	}
	projected := func() map[string]history.Event {
		events, e := history.Read(ctx, routerDB, tenant)
		check(e)
		result := map[string]history.Event{}
		for _, event := range events {
			// Read returns the tenant-scoped projection without wire metadata.
			event.TenantID, event.Version = tenant, 1
			result[event.EventID] = event
		}
		return result
	}
	seen := projected()
	if len(seen) != 7 {
		t.Fatal("unexpected restored projection count", len(seen))
	}
	gaps, duplicates := 0, 0
	initial := records()
	for i, row := range initial {
		event, present := seen[row.event.EventID]
		if present && event != row.event {
			t.Fatal("projection conflict")
		}
		if (i < 7 && row.seq != int64(i+1)) || (i >= 7 && row.seq != 0) {
			t.Fatal("restored marker mismatch")
		}
		if row.seq != 0 && !present {
			if row.seq != 4 {
				t.Fatal("unexpected projection gap")
			}
			gaps++
			check(project(row.event, row.seq))
		}
	}
	if gaps != 1 {
		t.Fatal("interior projection gap undetected")
	}
	for i := 7; i <= 20; i++ {
		ok, e := history.RelayOne(ctx, relay, tenant, func(_ context.Context, event history.Event) (int64, error) {
			if i == 20 || event != initial[i].event {
				return 0, errors.New("unexpected replay identity")
			}
			if _, present := seen[event.EventID]; present {
				duplicates++
			}
			seq := int64(i + 1)
			return seq, project(event, seq)
		})
		check(e)
		if ok != (i < 20) {
			t.Fatal("unexpected relay backlog")
		}
	}
	after := projected()
	if duplicates != 1 || len(after) != 20 {
		t.Fatal("replay count mismatch", duplicates, len(after))
	}
	for i, r := range records() {
		if r.seq != int64(i+1) || r.event != initial[i].event || after[r.event.EventID] != r.event {
			t.Fatal("reconciled event mismatch")
		}
	}
	report, err := json.Marshal(map[string]int64{"events": 20, "duplicates": int64(duplicates), "gapsDetected": int64(gaps), "drainUs": time.Since(start).Microseconds()})
	check(err)
	fmt.Println("HISTORY " + string(report))
}
