package routing

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

func TestCallbackOffersPostgres(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("set V2_CALLBACK_OFFER_TEST_DSN to a migrated disposable V2 callback offer QA database")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("could not parse the callback offer QA DSN")
	}
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var database string
	if err := owner.QueryRowContext(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		t.Fatal("could not identify the disposable callback offer QA database")
	}
	if !regexp.MustCompile(`^ppv2_offer_qa_[a-z0-9_]+$`).MatchString(database) {
		t.Fatal("callback offer fixture requires a database named ppv2_offer_qa_...")
	}
	routing := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `SET ROLE v2_routing`)
		return err
	}))
	defer routing.Close()

	for _, path := range []string{"postgres", "candidate"} {
		t.Run(path, func(t *testing.T) {
			for _, scenario := range []string{"default disabled", "missing inbound proof", "wrong terminal lineage", "pruned inbound",
				"callback ranks first", "ordinary ranks first", "expiry", "binding withdrawal", "membership withdrawal"} {
				t.Run(scenario, func(t *testing.T) {
					f := newCallbackOfferFixture(t, ctx, owner, scenario != "default disabled", scenario != "missing inbound proof",
						scenario == "ordinary ranks first")
					matcher := &callbackOfferTestMatcher{}
					store := New(routing)
					if path == "candidate" {
						store = NewWithMatcher(routing, matcher)
					}
					switch scenario {
					case "default disabled", "missing inbound proof", "wrong terminal lineage":
						if scenario == "wrong terminal lineage" {
							f.exec(t, `UPDATE v2_voice.callback_requests SET call_id=gen_random_uuid() WHERE tenant_id=$1 AND id=$2`, f.tenant, f.request)
						}
						snapshot := f.next(t, store)
						if snapshot.CallbackOffer != nil || snapshot.Work != nil || !snapshot.Available || len(matcher.tasks) != 0 {
							t.Fatalf("ineligible callback entered matching: snapshot=%+v candidate tasks=%v", snapshot, matcher.tasks)
						}
						f.assertWaiting(t, 1)
					case "pruned inbound":
						f.exec(t, `DELETE FROM v2_voice.calls WHERE tenant_id=$1 AND id=$2`, f.tenant, f.call)
						f.requireOffer(t, f.next(t, store))
					case "ordinary ranks first":
						f.addOrdinary(t)
						snapshot := f.next(t, store)
						if snapshot.Work == nil || snapshot.Work.ID != f.ordinary || snapshot.CallbackOffer != nil {
							t.Fatalf("older ordinary source lost rank or capacity: %+v", snapshot)
						}
						if path == "candidate" && !slices.Equal(matcher.tasks, []string{f.ordinary, f.callback}) {
							t.Fatalf("wrong candidate FIFO: %v", matcher.tasks)
						}
						f.assertWaiting(t, 1)
					default:
						if scenario == "callback ranks first" {
							f.addOrdinary(t)
						}
						offer := f.requireOffer(t, f.next(t, store))
						if scenario == "callback ranks first" {
							if path == "candidate" && !slices.Equal(matcher.tasks, []string{f.callback, f.ordinary}) {
								t.Fatalf("wrong candidate FIFO: %v", matcher.tasks)
							}
							if _, err := store.Transition(ctx, f.tenant, f.agent, f.callback, "accept", offer.Revision); !errors.Is(err, ErrConflict) {
								t.Fatalf("generic accept on callback: got %v, want ErrConflict", err)
							}
							if again := f.requireOffer(t, f.next(t, store)); again.Revision != offer.Revision {
								t.Fatalf("generic accept or another Next changed callback revision: %d -> %d", offer.Revision, again.Revision)
							}
							var ordinaryState string
							f.scan(t, `SELECT state FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.ordinary}, &ordinaryState)
							if ordinaryState != "pending" {
								t.Fatalf("ordinary work used a second capacity slot: %s", ordinaryState)
							}
							return
						}
						f.withdrawOffer(t, scenario)
						withdrawn := f.next(t, store)
						if withdrawn.CallbackOffer != nil || withdrawn.Work != nil || withdrawn.Available != (scenario != "expiry") {
							t.Fatalf("wrong callback requeue or Agent availability after %s: %+v", scenario, withdrawn)
						}
						f.assertWaiting(t, offer.Revision+1)
					}
				})
			}
		})
	}
}

type callbackOfferTestMatcher struct {
	tasks []string
}

func (m *callbackOfferTestMatcher) Prepare(_ context.Context, _ string, snapshot CandidateSnapshot, _ int) ([]Candidate, error) {
	m.tasks = m.tasks[:0]
	for _, task := range snapshot.Tasks {
		m.tasks = append(m.tasks, task.ID)
	}
	for _, task := range snapshot.Tasks {
		for _, agent := range snapshot.Agents {
			if slices.Contains(agent.QueueIDs, task.QueueID) {
				return []Candidate{{ID: task.ID, AgentID: agent.ID, Revision: task.Revision}}, nil
			}
		}
	}
	return nil, errors.New("callback offer test matcher received no eligible task and agent")
}

type callbackOfferFixture struct {
	ctx                                       context.Context
	db                                        *sql.DB
	tenant, agent, queue, binding             string
	source, ordinary, callback, request, call string
	queued                                    time.Time
}

func newCallbackOfferFixture(t *testing.T, ctx context.Context, db *sql.DB, optIn, proved, ordinaryRanksFirst bool) callbackOfferFixture {
	return newCallbackOfferAt(t, ctx, db, optIn, proved, ordinaryRanksFirst, nil)
}

func newCallbackOfferAt(t *testing.T, ctx context.Context, db *sql.DB, optIn, proved, ordinaryRanksFirst bool, bookedFor *time.Time) callbackOfferFixture {
	t.Helper()
	f := callbackOfferFixture{ctx: ctx, db: db}
	var active bool
	f.scan(t, `SELECT EXISTS(SELECT FROM v2_voice.bindings WHERE enabled)`, nil, &active)
	if active {
		t.Fatal("callback offer fixture requires an otherwise inactive voice lab")
	}
	f.scan(t, `SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),
		clock_timestamp()-interval '1 minute'`, nil, &f.tenant, &f.agent, &f.queue, &f.binding, &f.request, &f.call, &f.queued)
	// Reverse the child and source UUID order around the ordinary item. Using
	// the child UUID to break the timestamp tie would invert either scenario.
	f.source, f.ordinary, f.callback = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003"
	if ordinaryRanksFirst {
		f.source, f.callback = f.callback, f.source
	}
	f.exec(t, `INSERT INTO v2_identity.tenants (id,slug,name,provision_digest) VALUES ($1,$2,'Callback offer QA',decode('00','hex'))`,
		f.tenant, "offer-qa-"+f.tenant)
	f.exec(t, `INSERT INTO v2_identity.users (tenant_id,id,email,display_name,role,salt,password_hash)
		VALUES ($1,$2,'agent@example.invalid','Callback offer QA','agent',decode('00','hex'),decode('00','hex'))`, f.tenant, f.agent)
	f.exec(t, `INSERT INTO v2_routing.queues (tenant_id,id,name) VALUES ($1,$2,'Callback offer QA')`, f.tenant, f.queue)
	f.exec(t, `INSERT INTO v2_routing.queue_members (tenant_id,queue_id,agent_id) VALUES ($1,$2,$3)`, f.tenant, f.queue, f.agent)
	f.exec(t, `INSERT INTO v2_routing.agent_state (tenant_id,agent_id,available) VALUES ($1,$2,true)`, f.tenant, f.agent)
	f.exec(t, `INSERT INTO v2_voice.bindings (tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled) VALUES ($1,$2,$3,true,true,true)`,
		f.tenant, f.queue, f.binding)
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if _, err := db.ExecContext(cleanup, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
			WHERE tenant_id=$1 AND generation=$2 AND enabled`, f.tenant, f.binding); err != nil {
			t.Errorf("disable callback QA fixture binding: %v", err)
		}
	})
	if optIn {
		f.exec(t, `UPDATE v2_voice.bindings SET local_callback_offers=true WHERE tenant_id=$1 AND generation=$2`, f.tenant, f.binding)
	}
	var workflowID, observation string
	f.scan(t, `SELECT gen_random_uuid(),gen_random_uuid()`, nil, &workflowID, &observation)
	digest, snapshot := strings.Repeat("a", 64), []byte(`{"channel":"voice"}`)
	f.exec(t, `INSERT INTO v2_workflow.workflows (tenant_id,id,name,channel,role,head,active)
		VALUES ($1,$2,'Callback offer QA','voice','standard',1,1)`, f.tenant, workflowID)
	f.exec(t, `INSERT INTO v2_workflow.revisions (tenant_id,workflow_id,number,digest,snapshot,author_id)
		VALUES ($1,$2,1,$3,$4,$5)`, f.tenant, workflowID, digest, snapshot, f.agent)
	f.exec(t, `INSERT INTO v2_workflow.publications (tenant_id,workflow_id,number,previous,author_id)
		VALUES ($1,$2,1,0,$3)`, f.tenant, workflowID, f.agent)
	f.exec(t, `INSERT INTO v2_voice.workflow_bindings (tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled)
		VALUES ($1,$2,$3,$4,1,$5,$6,true,true)`, f.tenant, f.binding, f.queue, workflowID, digest, snapshot)
	f.exec(t, `INSERT INTO v2_voice.observations (tenant_id,binding,queue_id,id,opened_at)
		VALUES ($1,$2,$3,$4,$5)`, f.tenant, f.binding, f.queue, observation, f.queued.Add(-time.Second))
	deadline := f.queued.Add(5 * time.Minute)
	f.exec(t, `INSERT INTO v2_voice.calls (tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
		VALUES ($1,$2,$3,$4,$5,'parked',$6,gen_random_uuid(),gen_random_uuid())`, f.tenant, f.binding, f.queue, f.call, observation, deadline)
	f.exec(t, `INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,enqueued_at,voice_deadline)
		VALUES ($1,$2,$3,$4,'Local voice call','callback_converted',$5,$6)`, f.tenant, f.queue, f.source, "voice:"+f.call, f.queued, deadline)
	f.exec(t, `INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,state,work_kind,callback_source_id,enqueued_at)
		VALUES ($1,$2,$3,$4,'Local queue callback','callback_waiting','callback',$5,$6)`, f.tenant, f.queue, f.callback, "callback:"+f.request, f.source, f.queued)
	confirm := f.queued.Add(time.Second)
	var inboundEnd *time.Time
	if proved {
		ended := confirm.Add(time.Second)
		inboundEnd = &ended
		f.exec(t, `UPDATE v2_voice.calls SET state='closed', closed_at=$3, outcome='caller_hangup', switched_end_at=$3,
			switched_end_reason='caller_hangup' WHERE tenant_id=$1 AND id=$2`, f.tenant, f.call, ended)
	}
	f.exec(t, `INSERT INTO v2_voice.callback_requests (tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at,booked_for)
		VALUES ($1,$2,$3,$4,$5,$6,$7,'local_fixture',$8,$9,$10)`, f.tenant, f.request, f.call, f.binding, f.queue, f.source, f.callback, confirm, inboundEnd, bookedFor)
	return f
}

func (f callbackOfferFixture) addOrdinary(t *testing.T) {
	t.Helper()
	f.exec(t, `INSERT INTO v2_routing.interactions (tenant_id,queue_id,id,external_id,subject,enqueued_at)
		VALUES ($1,$2,$3,'ordinary-qa','Ordinary work',$4)`, f.tenant, f.queue, f.ordinary, f.queued)
}

func (f callbackOfferFixture) next(t *testing.T, store *Store) AgentSnapshot {
	t.Helper()
	snapshot, err := store.Next(f.ctx, f.tenant, f.agent)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func (f callbackOfferFixture) requireOffer(t *testing.T, snapshot AgentSnapshot) *Interaction {
	t.Helper()
	offer := snapshot.CallbackOffer
	if offer == nil || offer.ID != f.callback || offer.State != "callback_offered" || offer.QueueID != f.queue ||
		offer.OfferExpiresAt == nil || snapshot.Work != nil || !snapshot.Available {
		t.Fatalf("expected a separate callback offer with one reserved capacity slot: %+v callback=%+v", snapshot, offer)
	}
	return offer
}

func (f callbackOfferFixture) assertWaiting(t *testing.T, wantRevision int64) {
	t.Helper()
	var state string
	var revision int64
	var clear bool
	f.scan(t, `SELECT state,revision,assigned_agent_id IS NULL AND offer_expires_at IS NULL
		FROM v2_routing.interactions WHERE tenant_id=$1 AND id=$2`, []any{f.tenant, f.callback}, &state, &revision, &clear)
	if state != "callback_waiting" || revision != wantRevision || !clear {
		t.Fatalf("unexpected waiting callback state=%s revision=%d clear=%t; want callback_waiting revision=%d clear=true", state, revision, clear, wantRevision)
	}
}

func (f callbackOfferFixture) withdrawOffer(t *testing.T, scenario string) {
	t.Helper()
	switch scenario {
	case "expiry":
		f.exec(t, `UPDATE v2_routing.interactions SET offer_expires_at=clock_timestamp()-interval '1 second' WHERE tenant_id=$1 AND id=$2`, f.tenant, f.callback)
	case "binding withdrawal":
		f.exec(t, `UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp() WHERE tenant_id=$1 AND generation=$2`, f.tenant, f.binding)
	case "membership withdrawal":
		f.exec(t, `DELETE FROM v2_routing.queue_members WHERE tenant_id=$1 AND queue_id=$2 AND agent_id=$3`, f.tenant, f.queue, f.agent)
	default:
		t.Fatalf("unexpected callback offer withdrawal scenario %q", scenario)
	}
}

func (f callbackOfferFixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := f.db.ExecContext(f.ctx, query, args...); err != nil {
		t.Fatalf("callback offer fixture statement %q: %v", strings.TrimSpace(strings.SplitN(query, "\n", 2)[0]), err)
	}
}

func (f callbackOfferFixture) scan(t *testing.T, query string, args []any, dest ...any) {
	t.Helper()
	if err := f.db.QueryRowContext(f.ctx, query, args...).Scan(dest...); err != nil {
		t.Fatalf("callback offer fixture query %q: %v", strings.TrimSpace(strings.SplitN(query, "\n", 2)[0]), err)
	}
}
