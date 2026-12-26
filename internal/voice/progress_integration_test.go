package voice

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
)

func progressMenu(t *testing.T, f *settlementFixture) {
	t.Helper()
	f.exec("RESET ROLE")
	queue, _ := json.Marshal(map[string]string{"queueId": f.b.queue})
	pinWorkflowFixture(t, f, workflow.Graph{Revision: "1", Channel: "voice", Role: "standard", Nodes: []workflow.Node{
		{ID: "start", Kind: "start", Exits: map[string]string{"next": "menu"}},
		{ID: "menu", Kind: "menu", Config: json.RawMessage(`{"digits":["1","2"]}`), Exits: map[string]string{
			"digit:1": "route", "digit:2": "stop", "noInput": "stop", "error": "stop"}},
		{ID: "route", Kind: "enqueue", Config: queue},
		{ID: "stop", Kind: "disconnect"},
	}}, true)
	f.exec("SET LOCAL ROLE v2_routing")
}

func TestVoiceProgressPostgres(t *testing.T) {
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated voice database")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := newSettlementFixture(t, db, 5*time.Second)
	progressMenu(t, f)
	park := func(at time.Time) string {
		leg := settlementUUID(t)
		f.receive("park", leg, "", at, "accepted")
		return f.fact("park", leg, "", at).CallID()
	}
	// Fill an entire batch with older callers waiting on native evidence.
	first := park(f.park)
	for range 15 {
		park(f.park)
	}
	f.advance()
	last := park(f.clock())
	f.advance()
	var waiting int
	f.scan(`SELECT count(*) FROM v2_voice.workflow_effects WHERE tenant_id=$1 AND outcome IS NULL`,
		[]any{f.b.tenant}, &waiting)
	if waiting != 17 {
		t.Fatalf("new park starved behind %d waits", waiting)
	}
	f.exec(`UPDATE v2_voice.workflow_effects SET claimed_at=clock_timestamp(),activated_at=clock_timestamp(),outcome='chosen'
		WHERE tenant_id=$1 AND call_id=$2`, f.b.tenant, last)
	f.advance()
	check := func(call, want string) {
		t.Helper()
		var status string
		f.scan(`SELECT status FROM v2_voice.workflow_runs WHERE tenant_id=$1 AND call_id=$2`, []any{f.b.tenant, call}, &status)
		if status != want {
			t.Fatalf("run status %q, want %q", status, want)
		}
	}
	check(last, "enqueued")
	check(first, "running")
	// Due call closure must bypass the wait filter.
	f.exec(`UPDATE v2_voice.calls SET deadline=clock_timestamp()-interval '2 seconds' WHERE tenant_id=$1 AND id=$2`, f.b.tenant, first)
	f.advance()
	check(first, "interrupted")

	// Compare two outstanding native receipts at the same age. Voicemail
	// upload has 1,250 ms to settle, versus 750 ms for ordinary IVR evidence.
	var menu, mail string
	f.scan(`SELECT min(call_id::text),max(call_id::text) FROM v2_voice.workflow_runs
		WHERE tenant_id=$1 AND status='running'`, []any{f.b.tenant}, &menu, &mail)
	f.exec("RESET ROLE")
	f.exec(`UPDATE v2_voice.workflow_effects SET kind='voicemail',target_queue_id=$3,two_choices=false
		WHERE tenant_id=$1 AND call_id=$2`, f.b.tenant, mail, f.b.queue)
	f.exec(`UPDATE v2_voice.workflow_effects SET deadline=clock_timestamp()-interval '800 milliseconds'
		WHERE tenant_id=$1 AND call_id IN ($2,$3)`, f.b.tenant, mail, menu)
	f.exec("SET LOCAL ROLE v2_routing")
	_, pending, expired, err := readWorkflowEffects(f.ctx, f.tx, f.b, mail)
	if err != nil || !pending || expired {
		t.Fatalf("voicemail grace lost: pending %v expired %v error %v", pending, expired, err)
	}
	f.advance()
	check(menu, "evaluation_error")
	check(mail, "running")
	f.exec("RESET ROLE")
	f.exec(`UPDATE v2_voice.workflow_effects SET deadline=clock_timestamp()-interval '2 seconds'
		WHERE tenant_id=$1 AND call_id=$2`, f.b.tenant, mail)
	f.exec("SET LOCAL ROLE v2_routing")
	f.advance()
	check(mail, "evaluation_error")
}

// Tests using the public Store need committed rows shared across connections.
// Limit those fixtures to the disposable socket-only qualification database.
func progressStore(t *testing.T) (*sql.DB, *Store) {
	t.Helper()
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn != "host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable" {
		t.Skip("requires disposable voice qualification database")
	}
	open := func(conn string) *sql.DB {
		db, err := sql.Open("pgx", conn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	return open(dsn), New(open(dsn + " role=v2_routing"))
}

func commitProgressFixture(t *testing.T, db *sql.DB, f *settlementFixture) voicewire.Claim {
	t.Helper()
	if err := f.tx.Commit(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(`UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp()
			WHERE generation=$1 AND enabled`, f.b.id); err != nil {
			t.Error(err)
		}
	})
	return voicewire.Claim{Version: voicewire.Version, Binding: f.b.id, Observation: f.observation, Core: f.core}
}

func TestVoiceInputPostgres(t *testing.T) {
	db, store := progressStore(t)
	f := newSettlementFixture(t, db, 5*time.Second)
	progressMenu(t, f)
	claim := commitProgressFixture(t, db, f)
	receive := func(event voicewire.Event, want string) {
		t.Helper()
		got, err := store.Receive(f.ctx, event)
		if err != nil || got.Outcome != want {
			t.Fatalf("%s %q: got %q, %v, want %q", event.Kind, event.Reason, got.Outcome, err, want)
		}
	}
	for _, reason := range []string{"chosen", "alternative", "invalid", "no_input"} {
		leg := settlementUUID(t)
		park := f.fact("park", leg, "", time.Now().UTC())
		receive(park, "accepted")
		if err := store.sweep(f.ctx); err != nil {
			t.Fatal(err)
		}
		cmd, err := store.ClaimWorkflowEffect(f.ctx, claim)
		if err != nil || !cmd.Valid() || cmd.Kind != "menu" || cmd.Caller != leg {
			t.Fatalf("missing menu: %v", err)
		}
		armed := f.fact("workflow_armed", leg, "", time.Now().UTC().Add(20*time.Millisecond))
		armed.Workflow = cmd.Operation
		receive(armed, "accepted")
		key := f.fact("workflow_effect", leg, "", armed.At.Add(-time.Millisecond))
		key.Workflow, key.Reason = cmd.Operation, reason
		if reason == "no_input" {
			if _, err := db.Exec(`UPDATE v2_voice.workflow_effects SET deadline=clock_timestamp()-interval '1 second',
				activated_at=clock_timestamp()-interval '2 seconds',claimed_at=clock_timestamp()-interval '3 seconds'
				WHERE tenant_id=$1 AND operation=$2`, f.b.tenant, cmd.Operation); err != nil {
				t.Fatal(err)
			}
		}
		receive(key, "retired")
		receive(key, "retired")
		// A different body cannot reuse the same operation's receipt ID.
		key.At = armed.At.Add(time.Millisecond)
		receive(key, "conflict")
		if err := store.sweep(f.ctx); err != nil {
			t.Fatal(err)
		}
		var state string
		if err := db.QueryRow("SELECT status FROM v2_voice.workflow_runs WHERE tenant_id=$1 AND call_id=$2",
			f.b.tenant, park.CallID()).Scan(&state); err != nil ||
			(reason == "no_input" && state != "evaluation_error") || (reason != "no_input" && state != "running") {
			t.Fatalf("%s advanced the call: %s, %v", reason, state, err)
		}
		receive(f.fact("end", leg, "", time.Now().UTC()), "accepted")
	}
}

func TestVoiceTransferExpiryPostgres(t *testing.T) {
	db, store := progressStore(t)
	for _, claimFirst := range []bool{false, true} {
		name := "unclaimed"
		if claimFirst {
			name = "claimed"
		}
		t.Run(name, func(t *testing.T) {
			f := newSettlementFixture(t, db, 5*time.Second)
			f.receive("bridged", f.caller, f.station, f.dispatch, "accepted")
			rev := int64(f.snapshot().revision)
			queue, request := settlementUUID(t), settlementUUID(t)
			f.exec("RESET ROLE")
			f.exec("INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'Destination')", f.b.tenant, queue)
			f.exec(`UPDATE v2_voice.bindings SET hold_enabled=true,transfer_agent_id=$2,transfer_queue_id=$3
				WHERE generation=$1`, f.b.id, f.agent, queue)
			claim := commitProgressFixture(t, db, f)
			transfer := func(want string) {
				t.Helper()
				got, err := store.RequestTransfer(f.ctx, f.b.tenant, f.agent, f.interaction, rev, queue, request)
				if err != nil || got.State != want || got.RequestID != request {
					t.Fatalf("transfer got %v, %v, want %q", got, err, want)
				}
			}
			transfer("pending")
			if err := store.sweep(f.ctx); err != nil {
				t.Fatal(err)
			}
			transfer("pending")
			if claimFirst {
				cmd, err := store.ClaimTransfer(f.ctx, claim)
				if err != nil || cmd.Request != request {
					t.Fatalf("claim: %v, %v", cmd, err)
				}
			}
			if _, err := db.Exec(`UPDATE v2_voice.transfers SET requested_at=requested_at-interval '4 seconds',
				claimed_at=claimed_at-interval '4 seconds',dispatch_deadline=dispatch_deadline-interval '4 seconds'
				WHERE tenant_id=$1 AND request_id=$2`, f.b.tenant, request); err != nil {
				t.Fatal(err)
			}
			// Regardless of tenant lock order, expiry must never dispatch a
			// command or expose a previously claimed call to a second owner.
			done := make(chan error, 1)
			go func() { done <- store.sweep(f.ctx) }()
			late, err := store.ClaimTransfer(f.ctx, claim)
			if sweepErr := <-done; sweepErr != nil || err != nil || late.Request != "" {
				t.Fatalf("late claim: %v, %v, %v", late, err, sweepErr)
			}
			hold, holdErr := store.RequestHold(f.ctx, f.b.tenant, f.agent, f.interaction, rev, settlementUUID(t), true)
			endErr := store.End(f.ctx, f.b.tenant, f.agent, f.interaction, rev, settlementUUID(t))
			if claimFirst {
				transfer("pending")
				if !errors.Is(holdErr, routing.ErrNotFound) || !errors.Is(endErr, routing.ErrConflict) {
					t.Fatalf("claimed transfer lost its fence: hold %v, end %v", holdErr, endErr)
				}
			} else {
				transfer("interrupted")
				if holdErr != nil || hold.State != "holding" || endErr != nil {
					t.Fatalf("expired transfer blocked controls: hold %v, %v, end %v", hold, holdErr, endErr)
				}
			}
			if _, err := store.Receive(f.ctx, f.fact("end", f.caller, "", time.Now().UTC())); err != nil {
				t.Fatal(err)
			}
		})
	}
}
