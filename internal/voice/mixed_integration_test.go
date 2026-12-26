package voice

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
)

// This suite commits a synthetic generation so the switch-facing service can
// read its own transactions with the runtime role. Only the disposable test
// runner's Unix socket is accepted.
func mixedVoiceFixture(t *testing.T) (*sql.DB, *Store, binding) {
	t.Helper()
	dsn := os.Getenv("V2_VOICE_TEST_DSN")
	if dsn != "host=/var/run/postgresql dbname=ppv2_offer_qa_next user=postgres sslmode=disable" {
		t.Skip("requires the isolated telephony database")
	}
	connect := func(extra string) *sql.DB {
		db, err := sql.Open("pgx", dsn+extra)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := connect("")
	store := New(connect(" role=v2_routing"))
	if err := store.ConfigureVoicemail(strings.Repeat("15", 32)); err != nil {
		t.Fatal(err)
	}
	b := binding{tenant: settlementUUID(t), queue: settlementUUID(t), id: settlementUUID(t)}
	author, id := settlementUUID(t), settlementUUID(t)
	target, _ := json.Marshal(map[string]string{"queueId": b.queue})
	two := json.RawMessage(`{"digits":["1","2"]}`)
	graph := workflow.Graph{Revision: "r1", Channel: "voice", Role: "standard", Nodes: []workflow.Node{
		{ID: "start", Kind: "start", Exits: map[string]string{"next": "menu"}},
		{ID: "menu", Kind: "menu", Config: two, Exits: map[string]string{"digit:1": "queue", "digit:2": "more", "noInput": "queue", "error": "queue"}},
		{ID: "more", Kind: "menu", Config: two, Exits: map[string]string{"digit:1": "confirm", "digit:2": "cue", "noInput": "queue", "error": "queue"}},
		{ID: "confirm", Kind: "menu", Config: json.RawMessage(`{"digit":"1"}`), Exits: map[string]string{"digit:1": "request", "noInput": "queue", "error": "queue"}},
		{ID: "request", Kind: "callback", Config: target, Exits: map[string]string{"failure": "queue"}},
		{ID: "cue", Kind: "audio", Config: json.RawMessage(`{}`), Exits: map[string]string{"next": "mail"}},
		{ID: "mail", Kind: "voicemail", Config: target},
		{ID: "queue", Kind: "enqueue", Config: target},
	}}
	if issues := workflow.ValidateVoiceGraph(graph); len(issues) > 0 {
		t.Fatal(issues)
	}
	raw, err := json.Marshal(graph)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES($1,$2,$2,decode('00','hex'))`, b.tenant, "ivr-"+b.tenant)
	exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
	    VALUES($1,$2,'author@example.test','IVR author','admin',decode('00','hex'),decode('00','hex'))`, b.tenant, author)
	exec(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES($1,$2,'Mixed IVR')`, b.tenant, b.queue)
	exec(`INSERT INTO v2_workflow.workflows(tenant_id,id,name,channel,role,head,active) VALUES($1,$2,'Mixed IVR','voice','standard',1,1)`, b.tenant, id)
	exec(`INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id)
	    VALUES($1,$2,1,encode(sha256($3::bytea),'hex'),$3,$4)`, b.tenant, id, raw, author)
	exec(`INSERT INTO v2_workflow.publications(tenant_id,workflow_id,number,previous,author_id) VALUES($1,$2,1,0,$3)`, b.tenant, id, author)
	exec(`INSERT INTO v2_voice.bindings(generation,tenant_id,queue_id,enabled,media_enabled,local_mixed_ivr)
	    VALUES($1,$2,$3,true,true,true)`, b.id, b.tenant, b.queue)
	exec(`INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,voicemail_enabled,callback_enabled,local_mixed_ivr)
	    SELECT tenant_id,$2,$3,workflow_id,number,digest,snapshot,true,true,true,true
	    FROM v2_workflow.revisions WHERE tenant_id=$1 AND workflow_id=$4`, b.tenant, b.id, b.queue, id)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := db.Exec(`UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp(),drained=true WHERE generation=$1 AND enabled`, b.id); err != nil {
			t.Error(err)
		}
	})
	return db, store, b
}

func TestMixedVoiceRoutingPostgres(t *testing.T) {
	db, store, b := mixedVoiceFixture(t)
	for _, scenario := range []string{"live", "callback", "invalid", "no input", "abandon", "voicemail", "private restart"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			claim := voicewire.Claim{Version: voicewire.Version, Binding: b.id, Observation: settlementUUID(t), Core: settlementUUID(t)}
			leg := settlementUUID(t)
			fact := func(kind, operation, reason string) voicewire.Event {
				e := voicewire.Event{Version: voicewire.Version, Binding: b.id, Observation: claim.Observation, Kind: kind, Workflow: operation, Reason: reason, At: time.Now().UTC()}
				if kind != "open" && kind != "retire" {
					e.Leg, e.Core = leg, claim.Core
				}
				return e
			}
			receive := func(event voicewire.Event, want string) {
				t.Helper()
				got, err := store.Receive(ctx, event)
				if !event.Valid() || err != nil || got.Outcome != want {
					t.Fatalf("%s %s expected %s, got %s %v", event.Kind, event.Reason, want, got.Outcome, err)
				}
			}
			sweep := func() {
				t.Helper()
				if err := store.sweep(ctx); err != nil {
					t.Fatal(err)
				}
			}
			next := func(kind string, two bool) voicewire.WorkflowCommand {
				t.Helper()
				sweep()
				cmd, err := store.ClaimWorkflowEffect(ctx, claim)
				if err != nil || !cmd.Valid() || cmd.Kind != kind || cmd.Caller != leg || cmd.TwoChoices != two {
					t.Fatalf("expected %s, got %s %v", kind, cmd.Kind, err)
				}
				return cmd
			}
			menu := func(two bool, choice string) string {
				t.Helper()
				cmd := next("menu", two)
				op := cmd.Operation
				receive(fact("workflow_armed", op, ""), "accepted")
				if choice == "abandon" {
					receive(fact("end", "", "caller_hangup"), "accepted")
					receive(fact("workflow_effect", op, "chosen"), "retired")
					return op
				}
				if choice == "no_input" {
					time.Sleep(time.Until(cmd.Deadline) + time.Millisecond)
				}
				event := fact("workflow_effect", op, choice)
				receive(event, "accepted")
				receive(event, "accepted")
				if choice == "chosen" {
					event.Reason = "alternative"
				} else {
					event.Reason = "chosen"
				}
				receive(event, "conflict")
				return op
			}
			receive(fact("open", "", ""), "accepted")
			park := fact("park", "", "")
			receive(park, "accepted")
			receive(park, "accepted")
			count := func(want int) {
				t.Helper()
				var got int
				if err := db.QueryRow(`SELECT count(*) FROM v2_routing.interactions WHERE tenant_id=$1 AND external_id=$2`, b.tenant, "voice:"+park.CallID()).Scan(&got); err != nil || got != want {
					t.Fatalf("expected %d source tasks, got %d %v", want, got, err)
				}
			}
			wantStatus := "enqueued"
			a := voicewire.VoicemailUpload{Binding: b.id, Observation: claim.Observation, Core: claim.Core, Caller: leg, PCMU: bytes.Repeat([]byte{0x8f, 0x0f}, 4000)}
			upload := func(want string) {
				t.Helper()
				got, err := store.ReceiveVoicemail(ctx, a)
				if got != want || err != nil {
					t.Fatalf("voicemail expected %s, got %s %v", want, got, err)
				}
			}
			switch scenario {
			case "live":
				menu(true, "chosen")
			case "private restart":
				private := New(store.db)
				if err := private.ConfigurePrivateCallbacks(b.id); err != nil {
					t.Fatal(err)
				}
				if _, err := private.resolveBinding(ctx, b.id); !errors.Is(err, ErrUnknownBinding) {
					t.Fatal("private service admitted local generation", err)
				}
				if err := private.sweep(ctx); err != nil {
					t.Fatal(err)
				}
				wantStatus = "evaluation_error"
			case "voicemail":
				menu(true, "alternative")
				branch := menu(true, "alternative")
				cue := next("audio", false).Operation
				count(0)
				receive(fact("workflow_effect", cue, "played"), "accepted")
				a.Operation = next("voicemail", false).Operation
				a.At = time.Now()
				upload("retired")
				time.Sleep(time.Second)
				a.At = time.Now()
				a.PCMU = a.PCMU[:7999]
				upload("retired")
				a.PCMU = a.PCMU[:8000]
				upload("accepted")
				upload("accepted")
				a.PCMU[0] ^= 1
				upload("conflict")
				receive(fact("workflow_effect", branch, "chosen"), "conflict")
				receive(fact("workflow_effect", a.Operation, "chosen"), "retired")
				count(0)
				wantStatus = "voicemail_ready"
			default:
				menu(true, "alternative")
				count(0)
				menu(true, "chosen")
				count(0)
				choice := map[string]string{"callback": "chosen", "invalid": "invalid", "no input": "no_input", "abandon": "abandon"}[scenario]
				a.Operation = menu(false, choice)
				a.At = time.Now()
				upload("retired")
				if scenario == "callback" {
					if next(voicewire.WorkflowCallbackRelease, false).PriorOperation != a.Operation {
						t.Fatal("release is unrelated to the confirmed callback")
					}
					time.Sleep(time.Second)
					a.At = time.Now()
					upload("retired")
					wantStatus = "callback_queued"
				} else if scenario == "abandon" {
					wantStatus = "interrupted"
				}
			}
			sweep()
			if cmd, err := store.ClaimWorkflowEffect(ctx, claim); err != nil || cmd.Operation != "" {
				t.Fatal("unexpected follow-up command", cmd.Kind, err)
			}
			var status string
			var live, callback, mail bool
			err := db.QueryRow(`SELECT r.status,c.interaction_id IS NOT NULL,
			   EXISTS(SELECT FROM v2_voice.callback_requests q WHERE q.tenant_id=c.tenant_id AND q.call_id=c.id AND q.recipient_kind='local_fixture'),
			   EXISTS(SELECT FROM v2_voice.voicemail_assets a WHERE a.tenant_id=c.tenant_id AND a.call_id=c.id AND a.interaction_id IS NOT NULL AND a.sealed IS NOT NULL)
			   FROM v2_voice.calls c JOIN v2_voice.workflow_runs r ON r.tenant_id=c.tenant_id AND r.call_id=c.id
			   WHERE c.tenant_id=$1 AND c.id=$2`, b.tenant, park.CallID()).Scan(&status, &live, &callback, &mail)
			if err != nil || status != wantStatus || live != (status == "enqueued") || callback != (status == "callback_queued") || mail != (status == "voicemail_ready") {
				t.Fatalf("wanted %s, got %s live=%t callback=%t mail=%t %v", wantStatus, status, live, callback, mail, err)
			}
			if scenario != "abandon" {
				receive(fact("end", "", "caller_hangup"), "accepted")
			}
			receive(fact("retire", "", ""), "accepted")
		})
	}
}

func TestMixedVoiceBindingPostgres(t *testing.T) {
	db, _, b := mixedVoiceFixture(t)
	reject := func(stmt string, args ...any) {
		t.Helper()
		_, err := db.Exec(stmt, args...)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || (pg.Code != "23514" && pg.Code != "23503") {
			t.Fatalf("expected guard violation, got %v", err)
		}
	}
	reject(`UPDATE v2_voice.bindings SET local_callback_offers=true WHERE generation=$1`, b.id)
	reject(`UPDATE v2_voice.bindings SET media_enabled=false WHERE generation=$1`, b.id)
	reject(`UPDATE v2_voice.bindings SET local_mixed_ivr=false WHERE generation=$1`, b.id)
	reject(`UPDATE v2_voice.workflow_bindings SET voicemail_enabled=false WHERE binding=$1`, b.id)
	reject(`DELETE FROM v2_voice.workflow_bindings WHERE binding=$1`, b.id)
	reject(`INSERT INTO v2_voice.bindings(generation,tenant_id,queue_id,enabled,disabled_at,local_mixed_ivr,local_callback_offers)
	    VALUES(gen_random_uuid(),$1,$2,false,clock_timestamp(),true,true)`, b.tenant, b.queue)
	var managed bool
	if err := db.QueryRow(`SELECT to_jsonb(b)?'tenant_did_id' FROM v2_voice.bindings b WHERE generation=$1`, b.id).Scan(&managed); err != nil {
		t.Fatal(err)
	}
	if managed {
		reject(`UPDATE v2_voice.bindings SET tenant_did_id=gen_random_uuid(),tenant_setup_revision=1 WHERE generation=$1`, b.id)
	}
	ordinary, other := settlementUUID(t), settlementUUID(t)
	if _, err := db.Exec(`INSERT INTO v2_voice.bindings(generation,tenant_id,queue_id,enabled,disabled_at,drained,local_mixed_ivr)
		VALUES($1,$3,$4,false,clock_timestamp(),true,false),($2,$3,$4,false,clock_timestamp(),true,true)`,
		ordinary, other, b.tenant, b.queue); err != nil {
		t.Fatal(err)
	}
	reject(`UPDATE v2_voice.bindings SET local_mixed_ivr=true WHERE generation=$1`, ordinary)
	const copyPin = `INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,voicemail_enabled,callback_enabled,local_mixed_ivr)
	    SELECT tenant_id,$2,queue_id,workflow_id,revision,CASE WHEN $3 THEN digest ELSE repeat('0',64) END,snapshot,true,true,true,true
	    FROM v2_voice.workflow_bindings WHERE binding=$1`
	reject(copyPin, b.id, ordinary, true)
	reject(copyPin, b.id, other, false)
	if _, err := db.Exec(copyPin, b.id, other, true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp(),drained=true WHERE generation=$1`, b.id); err != nil {
		t.Fatal(err)
	}
	// Confirm actual lock contention in both orders. Only the first writer
	// can commit. No active mixed generation may lose its publication.
	reject(`UPDATE v2_voice.bindings SET enabled=true,disabled_at=NULL,drained=false WHERE generation=$1`, other)
	const enable = `UPDATE v2_voice.bindings SET enabled=true,media_enabled=true,disabled_at=NULL,drained=false WHERE generation=$1`
	const remove = `DELETE FROM v2_voice.workflow_bindings WHERE binding=$1`
	race := func(first, second string) {
		t.Helper()
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.Exec(first, other); err != nil {
			t.Fatal(err)
		}
		var pid int
		if err := tx.QueryRow("SELECT pg_backend_pid()").Scan(&pid); err != nil {
			t.Fatal(err)
		}
		done := make(chan error, 1)
		go func() {
			_, err := db.ExecContext(t.Context(), second, other)
			done <- err
		}()
		for until := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			var blocked bool
			if err := db.QueryRow(`SELECT EXISTS (SELECT FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, pid).Scan(&blocked); err != nil {
				t.Fatal(err)
			}
			if blocked {
				break
			}
			if time.Now().After(until) {
				t.Fatal("no contention on mixed IVR activation")
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
		var pg *pgconn.PgError
		if err := <-done; !errors.As(err, &pg) || pg.Code != "23514" {
			t.Fatalf("expected blocked change, got %v", err)
		}
	}
	race(enable, remove)
	if _, err := db.Exec(`UPDATE v2_voice.bindings SET enabled=false,disabled_at=clock_timestamp(),drained=true WHERE generation=$1`, other); err != nil {
		t.Fatal(err)
	}
	race(remove, enable)
}
