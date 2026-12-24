package sms

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"os"
	"projectpoutinev2/internal/routing"
	"sync"
	"testing"
)

func TestDigitalSMSPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated V2 database only")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Database != "ppv2_offer_qa_next" {
		t.Skip("isolated V2 database only")
	}
	ctx := t.Context()
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := stdlib.OpenDB(*cfg)
	defer owner.Close()
	db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, err := c.Exec(ctx, "SET ROLE v2_sms"); return err }))
	defer db.Close()
	routerDB := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, err := c.Exec(ctx, "SET ROLE v2_routing"); return err }))
	defer routerDB.Close()
	router := routing.New(routerDB)
	uuid := func() string { var v string; check(owner.QueryRow("SELECT gen_random_uuid()").Scan(&v)); return v }
	tenant, actor, queue := uuid(), uuid(), uuid()
	exec := func(q string, args ...any) { t.Helper(); _, e := owner.Exec(q, args...); check(e) }
	exec("INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES($1,$2,'Messages','x')", tenant, "sms-"+tenant)
	exec("INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES($1,$2,'agent@lab.invalid','Agent','agent','x','x')", tenant, actor)
	exec("INSERT INTO v2_routing.queues VALUES($1,$2,'Messages')", tenant, queue)
	s := New(db)
	binding, err := s.Create(ctx, tenant, actor, queue, "lab-account", "lab-inbox", true)
	check(err)
	base := Delivery{Account: binding.Account, Destination: binding.Destination, Sender: "lab-customer", Text: "Hi", DeliveryID: "first"}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			d := base
			d.DeliveryID = fmt.Sprintf("message-%d", i)
			if _, err := s.Accept(ctx, binding.ID, d); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	a, err := s.Accept(ctx, binding.ID, base)
	check(err)
	retry, err := s.Accept(ctx, binding.ID, base)
	check(err)
	if a != retry {
		t.Fatal("duplicate identity changed")
	}
	bad := base
	bad.Text = "changed"
	if _, e := s.Accept(ctx, binding.ID, bad); e != ErrConflict {
		t.Fatal("conflict")
	}
	bad = base
	bad.Account = "lab-wrong"
	if _, e := s.Accept(ctx, binding.ID, bad); e != ErrNotFound {
		t.Fatal("binding")
	}
	var task string
	enqueue := func(ctx context.Context, tenant, queue, external, subject string) (string, error) {
		i, e := router.Enqueue(ctx, tenant, queue, external, subject)
		task = i.ID
		return task, e
	}
	ok, err := s.relayOne(ctx, tenant, enqueue)
	check(err)
	if !ok || task == "" {
		t.Fatal("missing root")
	}
	if w, e := s.claimReceipt(ctx, tenant); w != nil || e != nil {
		t.Fatal("child routed")
	}
	exec("UPDATE v2_routing.interactions SET state='active',assigned_agent_id=$1,revision=2 WHERE id=$2", actor, task)
	more := base
	more.Text = "STOP"
	more.DeliveryID = "ordinary"
	_, err = s.Accept(ctx, binding.ID, more)
	check(err)
	if _, err = s.ReadAssigned(ctx, tenant, uuid(), task); err != ErrNotFound {
		t.Fatal("wrong agent")
	}
	if _, err = s.ReadAssigned(ctx, uuid(), actor, task); err != ErrNotFound {
		t.Fatal("wrong tenant")
	}
	read := func() Evidence { v, e := s.ReadAssigned(ctx, tenant, actor, task); check(e); return v }
	if v := read(); len(v.Messages) != 14 || !v.CanReply || v.Messages[13].Text != "STOP" {
		t.Fatal("thread mismatch", len(v.Messages))
	}
	request := uuid()
	first, err := s.SendReply(ctx, tenant, actor, task, request, 2, "Hello")
	check(err)
	stage, err := s.stageReply(ctx, tenant)
	check(err)
	if !stage.materialized || stage.intentID != first.ID || read().Replies[0].Status != "unknown" {
		t.Fatal("unconfirmed")
	}
	// Simulate death after the mailbox commit, before relay confirmation.
	s = New(db)
	again, err := s.SendReply(ctx, tenant, actor, task, request, 2, "Hello")
	check(err)
	if first.ID != again.ID {
		t.Fatal("replay minted a send")
	}
	if _, err = s.SendReply(ctx, tenant, actor, task, request, 2, "different"); err != ErrConflict {
		t.Fatal("conflicting send")
	}
	_, err = s.relayReply(ctx, tenant)
	check(err)
	if read().Replies[0].Status != "received" {
		t.Fatal("not reconciled")
	}
	_, err = s.SendReply(ctx, tenant, actor, task, uuid(), 2, "Blocked")
	check(err)
	more.Control = "STOP"
	if _, err = s.Accept(ctx, binding.ID, more); err != ErrConflict || read().CanReply {
		t.Fatal("conflicting STOP did not fence replies")
	}
	more.DeliveryID = "optout"
	_, err = s.Accept(ctx, binding.ID, more)
	check(err)
	_, err = s.relayReply(ctx, tenant)
	check(err)
	if v := read(); v.CanReply || v.Replies[1].Status != "blocked" {
		t.Fatal("opt-out not enforced")
	}
	var sent int
	check(owner.QueryRow("SELECT count(*) FROM v2_sms.reply_mailbox WHERE tenant_id=$1 AND sender='lab-inbox' AND recipient='lab-customer'", tenant).Scan(&sent))
	if sent != 1 {
		t.Fatalf("sent %d", sent)
	}
	exec("UPDATE v2_routing.interactions SET state='wrap_up',revision=3 WHERE id=$1", task)
	old := task
	more.Control = ""
	more.Text = "new"
	more.DeliveryID = "later"
	_, err = s.Accept(ctx, binding.ID, more)
	check(err)
	exec("UPDATE v2_routing.interactions SET state='completed',revision=4 WHERE id=$1", old)
	ok, err = s.relayOne(ctx, tenant, enqueue)
	check(err)
	if !ok || task == old {
		t.Fatal("closed thread reopened")
	}
}
