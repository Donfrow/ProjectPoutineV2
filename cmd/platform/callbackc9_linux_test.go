//go:build linux && amd64 && callbackstationqa

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/history"
)

// The only source is the joined Chrome attempt. Never insert replacement
// routing events. The test injects duplicate delivery at the broker boundary.
func verifyC9History(t *testing.T, f *stationQAFixture, state string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 7*time.Second)
	defer cancel()
	cfg, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil || cfg.Database != "ppv2_offer_qa_browser_station" || cfg.Host != "127.0.0.1" || cfg.Port != 5439 || cfg.User != "station_qa" {
		t.Fatal("C9 requires the disposable browser database")
	}
	pool := func(role string) *sql.DB {
		db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error {
			_, e := c.Exec(ctx, "SET SESSION AUTHORIZATION "+role)
			return e
		}))
		t.Cleanup(func() { db.Close() })
		return db
	}
	relay, projector, reader := pool("v2_event_relay"), pool("v2_event_projector"), pool("v2_routing")
	var task, source, request string
	var offer int64
	var bridge, wrap time.Time
	var ok bool
	err = f.db.QueryRowContext(ctx, `SELECT i.id,q.source_task,r.request_id,r.offer_revision,j.bridge_at,
 coalesce(greatest(j.station_terminal_at,j.recipient_terminal_at),j.bridge_at),
 (SELECT count(*) FROM v2_voice.callback_reservations WHERE tenant_id=$1)=1
 AND (SELECT count(*) FROM v2_voice.callback_joined_attempts WHERE tenant_id=$1)=1
 AND (SELECT count(*) FROM v2_voice.callback_station_claims WHERE tenant_id=$1)=1
 AND r.session_hash=$6 AND r.agent_id=i.assigned_agent_id AND r.offer_revision>1
 AND j.bridge_seq>j.park_seq AND j.bridge_at>=j.park_at AND j.station_leg<>j.recipient_leg
 AND c.adapter_boot=$7 AND c.switch_core=$8 AND c.observation_id=$9
 AND s.state='callback_converted' AND i.enqueued_at=s.enqueued_at
 AND CASE WHEN $10 THEN
   r.state='connected' AND i.state='callback_active' AND i.revision=r.offer_revision+2
   AND j.finalized_at IS NULL AND c.settled_at IS NULL AND j.station_terminal_seq IS NULL AND j.recipient_terminal_seq IS NULL
   AND NOT EXISTS(SELECT FROM v2_routing.completion_receipts WHERE tenant_id=$1)
 ELSE
   r.state='completed' AND i.state='callback_completed' AND i.revision=r.offer_revision+4
   AND j.final_outcome='bridged' AND j.station_terminal_seq>j.bridge_seq AND j.recipient_terminal_seq>j.bridge_seq
   AND c.station_leg=j.station_leg AND c.evidence_at=j.station_terminal_at AND c.settlement_kind='station-terminal'
   AND j.finalized_at>=greatest(j.station_terminal_at,j.recipient_terminal_at)
   AND (SELECT count(*) FROM v2_routing.completion_receipts WHERE tenant_id=$1)=1
   AND EXISTS(SELECT FROM v2_routing.completion_receipts d WHERE d.tenant_id=$1 AND d.interaction_id=i.id
     AND d.agent_id=r.agent_id AND d.from_revision=i.revision-1 AND d.disposition_id='callback-fixture-complete'
     AND d.disposition_label='Callback completed')
   AND NOT EXISTS(SELECT FROM v2_voice.callback_reservations WHERE tenant_id=$1 AND state IN ('reserved','connected'))
 END
 FROM v2_voice.callback_reservations r
 JOIN v2_voice.callback_joined_attempts j USING(tenant_id,attempt_id)
 JOIN v2_voice.callback_station_claims c USING(tenant_id,attempt_id,binding,queue_id)
 JOIN v2_voice.callback_requests q ON (q.tenant_id,q.callback_task,q.queue_id,q.binding)=(r.tenant_id,r.interaction_id,r.queue_id,r.binding)
 JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.callback_source_id)=(q.tenant_id,q.callback_task,q.queue_id,q.source_task)
 JOIN v2_routing.interactions s ON (s.tenant_id,s.id,s.queue_id)=(q.tenant_id,q.source_task,q.queue_id)
 WHERE r.tenant_id=$1 AND r.binding=$2 AND r.attempt_id=$3 AND r.agent_id=$4 AND c.runtime_id=$5`,
		f.tenant, f.binding, f.attempt, f.agent, f.scope.RuntimeID, f.session[:], f.scope.AdapterBoot, f.scope.SwitchCore, f.scope.ObservationID, f.joined.loseProof).Scan(&task, &source, &request, &offer, &bridge, &wrap, &ok)
	if err != nil || !ok {
		t.Fatal("C9 joined receipt, capacity or disposition mismatch", err)
	}
	kinds := []string{"interaction.callback_bridged"}
	if !f.joined.loseProof {
		kinds = append(kinds, "interaction.callback_wrap_up", "interaction.callback_completed")
	}
	var events []history.Event
	for {
		sent, e := history.RelayOne(ctx, relay, f.tenant, func(_ context.Context, event history.Event) (int64, error) {
			events = append(events, event)
			return int64(len(events)), nil
		})
		if e != nil {
			t.Fatal("C9 relay", e)
		}
		if !sent {
			break
		}
		if len(events) > len(kinds) {
			t.Fatal("C9 additional routing event")
		}
	}
	if len(events) != len(kinds) {
		t.Fatal("C9 missing event")
	}
	for i, event := range events {
		if event.Kind != kinds[i] || event.Revision != offer+2+int64(i) || event.InteractionID != task || event.TenantID != f.tenant ||
			(i == 0 && !event.OccurredAt.Equal(bridge)) || (i == 1 && !event.OccurredAt.Equal(wrap)) {
			t.Fatal("C9 chronology diverged from native receipts")
		}
	}
	// Replay the first pickup after the terminal events have been projected.
	for i, event := range append(events, events[0]) {
		raw, e := json.Marshal(event)
		if e != nil {
			t.Fatal(e)
		}
		if e = history.Project(ctx, projector, event.Subject(), raw, int64(i+1)); e != nil {
			t.Fatal("C9 projection", e)
		}
	}
	if err = f.db.QueryRowContext(ctx, `SELECT NOT EXISTS(SELECT FROM v2_history.quarantine)
 AND (SELECT count(*) FROM v2_history.events WHERE tenant_id=$1)=$2
 AND NOT EXISTS(SELECT FROM v2_routing.outbox WHERE tenant_id=$1 AND agent_id IS DISTINCT FROM $3)`, f.tenant, len(events), f.agent).Scan(&ok); err != nil || !ok {
		t.Fatal("C9 duplicate or invalid history event", err)
	}
	if _, err = f.db.ExecContext(ctx, `INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash)
 SELECT tenant_id,gen_random_uuid(),'history@example.invalid','C9 history','admin',salt,password_hash FROM v2_identity.users WHERE tenant_id=$1 AND id=$2`, f.tenant, f.agent); err != nil {
		t.Fatal(err)
	}
	app := &application{origin: f.app.origin, host: f.app.host, identity: f.app.identity, routingDB: reader, router: f.app.router}
	handler := app.routes()
	read := func(email string, want int) []history.Event {
		_, token, e := app.identity.Login(ctx, "hqa-"+f.tenant, email, "Local HTTP callback QA 3473")
		if e != nil {
			t.Fatal("C9 sign in", e)
		}
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, app.origin+"/api/admin/history", nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("C9 history returned %d, expected %d", w.Code, want)
		}
		var page struct{ Events []history.Event }
		if want == 200 && json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatal("C9 invalid history response")
		}
		return page.Events
	}
	read("agent@example.invalid", 403)
	got := read("history@example.invalid", 200)
	if len(got) != len(events) {
		t.Fatal("C9 history count")
	}
	for i, event := range events {
		item := got[len(got)-1-i]
		if item.EventID != event.EventID || item.InteractionID != task || item.Kind != event.Kind || item.Revision != event.Revision || !item.OccurredAt.Equal(event.OccurredAt) {
			t.Fatal("C9 admin history diverged from the original offer")
		}
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s/%s/%s/%s/%d/%s", f.tenant, source, task, request, offer, f.attempt)))
	fmt.Printf("C9_HISTORY %x %s %d\n", digest, state, len(events))
}
