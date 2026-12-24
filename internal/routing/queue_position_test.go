package routing

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"os"
	qp "projectpoutinev2/internal/queueposition"
	"testing"
	"time"
)

func TestCallbackNextPositionPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable callback next database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil || config.Database != "ppv2_offer_qa_next" {
		t.Skip("requires ppv2_offer_qa_next")
	}
	db := stdlib.OpenDB(*config)
	t.Cleanup(func() { db.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	router := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE v2_routing")
		return err
	}))
	defer router.Close()
	store := New(router)
	f := newCallbackOfferFixture(t, ctx, db, true, true, true)
	f.addOrdinary(t)
	token := [32]byte{1}
	f.exec(t, `INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES ($1,$2,$3,now()+interval '1 hour')`, f.tenant, f.agent, token[:])
	check := func(position int) {
		t.Helper()
		got, err := store.AgentPosition(ctx, f.tenant, f.agent, f.callback, token)
		if err != nil || got.Position != position || got.State != qp.Pending || got.Wait == nil || got.Wait.Available {
			t.Fatalf("position=%+v err=%v want %d", got, err, position)
		}
	}
	check(2)
	var other string
	f.scan(t, `INSERT INTO v2_routing.queues(tenant_id,name) VALUES ($1,'Other') RETURNING id`, []any{f.tenant}, &other)
	f.exec(t, `UPDATE v2_routing.interactions SET queue_id=$3 WHERE tenant_id=$1 AND id=$2`, f.tenant, f.ordinary, other)
	check(1)
	f.exec(t, `INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id) VALUES($1,$2,$3)`, f.tenant, other, f.agent)
	f.exec(t, `UPDATE v2_routing.agent_state SET available=false WHERE tenant_id=$1`, f.tenant)
	check(2)
	if _, err := store.AgentPosition(ctx, f.tenant, f.agent, f.callback, [32]byte{2}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign session: %v", err)
	}
	var leg PositionLeg
	var call string
	f.scan(t, `INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
 SELECT tenant_id,binding,queue_id,gen_random_uuid(),observation,'parked',clock_timestamp()+interval '20 seconds',gen_random_uuid(),gen_random_uuid()
 FROM v2_voice.calls WHERE id=$1 RETURNING binding,observation,core_uuid,caller_leg,id`, []any{f.call}, &leg.Binding, &leg.Observation, &leg.Core, &leg.Leg, &call)
	var task string
	f.scan(t, `INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,voice_deadline)
 SELECT tenant_id,queue_id,'voice:'||id::text,'Local voice call',deadline FROM v2_voice.calls WHERE id=$1 RETURNING id`, []any{call}, &task)
	f.exec(t, `UPDATE v2_voice.calls SET interaction_id=$2 WHERE id=$1`, call, task)
	ivr, err := store.IVRPosition(ctx, leg)
	if err != nil || ivr.Position != 3 {
		t.Fatalf("IVR %+v %v", ivr, err)
	}
	agent, err := store.AgentPosition(ctx, f.tenant, f.agent, task, token)
	if err != nil || agent.Position != ivr.Position {
		t.Fatalf("Agent %+v %v", agent, err)
	}
	stale := leg
	stale.Leg = f.call
	if _, err := store.IVRPosition(ctx, stale); !errors.Is(err, ErrNotFound) {
		t.Fatalf("stale leg: %v", err)
	}
	f.exec(t, `DELETE FROM v2_identity.sessions WHERE tenant_id=$1`, f.tenant)
	if _, err := store.AgentPosition(ctx, f.tenant, f.agent, task, token); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired access: %v", err)
	}
	ivr, err = store.IVRPosition(ctx, leg)
	if err != nil || ivr.State != qp.NoEligibleAgents {
		t.Fatalf("offline %+v %v", ivr, err)
	}
}
