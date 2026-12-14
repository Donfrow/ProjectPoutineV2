//go:build callbackstationqa

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/wirejson"
)

const (
	physicalCompletionFixtureDisposition = "43c35bd3-2550-4dbe-aafa-88845b8c8022"
	physicalCompletionFixtureLabel       = "Contact reached"
)

type physicalCompletionFixture struct {
	mode, nonce  string
	audit        *sql.DB
	done         chan error
	mu           sync.Mutex
	bound        stationServiceAttemptFixture
	ownerSession [32]byte
	contender    routing.Interaction
	first        callbackPhysicalCompletionReceipt
	firstInput   agentCompletionRequest
	firstRaw     []byte
	replayed     bool
	nextVerified bool
}

func newPhysicalCompletionFixture(t *testing.T, ctx context.Context, config *pgx.ConnConfig, mode, nonce string) *physicalCompletionFixture {
	t.Helper()
	if mode == "" {
		return nil
	}
	if (mode != "live" && mode != "loss") || !voicewire.IsUUID(nonce) {
		t.Fatal("physical completion fixture requires a scoped live or loss case")
	}
	audit := stdlib.OpenDB(*config)
	audit.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = audit.Close() })
	var login string
	if err := audit.QueryRowContext(ctx, `SELECT session_user`).Scan(&login); err != nil || login != "station_qa" {
		t.Fatal("physical completion requires an independent disposable audit pool")
	}
	return &physicalCompletionFixture{mode: mode, nonce: nonce, audit: audit, done: make(chan error, 1)}
}

func (f *physicalCompletionFixture) bind(t *testing.T, ctx context.Context, owner *sql.DB, store *routing.Store,
	fixture stationServiceAttemptFixture, queue string, session [32]byte) {
	t.Helper()
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.bound.attempt != "" || !voicewire.IsUUID(queue) || session == ([32]byte{}) {
		t.Fatal("physical completion cannot replace its original queue or session")
	}
	var exact bool
	if err := owner.QueryRowContext(ctx, `SELECT EXISTS (SELECT FROM v2_voice.callback_reservations
		WHERE (tenant_id,attempt_id,interaction_id,agent_id,queue_id,session_hash)=($1,$2,$3,$4,$5,$6) AND state='reserved')`,
		fixture.tenant, fixture.attempt, fixture.task, fixture.agent, queue, session[:]).Scan(&exact); err != nil || !exact {
		t.Fatal("physical completion lacked the original browser reservation and signed-in queue owner")
	}
	choice, err := store.CreateDisposition(ctx, fixture.tenant, physicalCompletionFixtureDisposition, physicalCompletionFixtureLabel)
	if err != nil {
		t.Fatalf("create physical completion disposition: %v", err)
	}
	group, err := store.CreateDispositionGroup(ctx, fixture.tenant, "Callback outcomes", []string{choice.ID})
	if err != nil {
		t.Fatalf("create physical completion queue disposition group: %v", err)
	}
	if _, err := store.SetQueueDispositionGroups(ctx, fixture.tenant, queue, []string{}, []string{group.ID}); err != nil {
		t.Fatalf("bind disposition to the original callback queue: %v", err)
	}
	contender, err := store.Enqueue(ctx, fixture.tenant, queue, "physical-completion-contender:"+fixture.attempt, "Next queued interaction")
	if err != nil || contender.State != "pending" || contender.QueueID != queue || contender.ID == fixture.task || !voicewire.IsUUID(contender.ID) {
		t.Fatalf("seed exactly one ordinary contender in the callback queue: %v", err)
	}
	f.bound, f.ownerSession, f.contender = fixture, session, contender
}

func (f *physicalCompletionFixture) traceOwner(t *testing.T, base http.Handler) http.Handler {
	if f == nil {
		return base
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || (r.URL.Path != "/api/agent/complete" && r.URL.Path != "/api/agent/next") {
			base.ServeHTTP(w, r)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.bound.attempt == "" {
			base.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/api/agent/complete" {
			f.traceCompletion(t, base, w, r)
			return
		}
		f.traceNext(t, base, w, r)
	})
}

func (f *physicalCompletionFixture) finish(err error) {
	select {
	case f.done <- err:
	default:
	}
}

func (f *physicalCompletionFixture) reject(t *testing.T, w http.ResponseWriter, err error) {
	t.Error(err)
	f.finish(err)
	w.WriteHeader(http.StatusServiceUnavailable)
}

func (f *physicalCompletionFixture) traceCompletion(t *testing.T, base http.Handler, w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var input agentCompletionRequest
	if !wirejson.Decode(raw, &input) || (input.AttemptID != f.bound.attempt && input.ID != f.bound.task) {
		base.ServeHTTP(w, r)
		return
	}
	originalOwner := sha256.Sum256([]byte(tokenFrom(r))) == f.ownerSession
	var priorIdle time.Time
	var priorErr error
	if f.first.Outcome == "" && originalOwner && input.AttemptID == f.bound.attempt && input.ID == f.bound.task &&
		input.DispositionID == physicalCompletionFixtureDisposition {
		priorIdle, priorErr = f.readBeforeCompletion(r.Context(), input)
	}
	response := httptest.NewRecorder()
	base.ServeHTTP(response, r)
	if response.Code != http.StatusOK {
		t.Logf("physical completion returned HTTP %d (exact attempt %t, exact task %t, original owner %t, expected disposition %t, held revision verified %t)",
			response.Code, input.AttemptID == f.bound.attempt, input.ID == f.bound.task, originalOwner,
			input.DispositionID == physicalCompletionFixtureDisposition, !priorIdle.IsZero() && priorErr == nil)
		_ = relayStationPairResponse(w, response)
		return
	}
	var decoded struct {
		routing.AgentSnapshot
		Completion callbackPhysicalCompletionReceipt `json:"callbackCompletion"`
	}
	if json.Unmarshal(response.Body.Bytes(), &decoded) != nil || !originalOwner || input.ID != f.bound.task || input.AttemptID != f.bound.attempt ||
		!voicewire.IsUUID(input.RequestID) || input.DispositionID != physicalCompletionFixtureDisposition || decoded.CallbackReserved ||
		decoded.Work != nil || decoded.CallbackOffer != nil {
		f.reject(t, w, errors.New("original physical completion was acknowledged outside the exact owner, scope or released snapshot"))
		return
	}
	got := decoded.Completion
	if got.InteractionID != input.ID || got.Revision != input.Revision+1 || !validCallbackStationServiceTime(got.CompletedAt) ||
		got.Disposition == nil || got.Disposition.ID != input.DispositionID || got.Disposition.Label != physicalCompletionFixtureLabel {
		f.reject(t, w, errors.New("physical completion response changed its interaction, revision, time or configured disposition"))
		return
	}
	if err := f.auditCompletion(r.Context(), input, got); err != nil {
		f.reject(t, w, err)
		return
	}
	if f.first.Outcome == "" {
		if got.Outcome != "stored" || priorErr != nil || !got.CompletedAt.After(priorIdle) {
			f.reject(t, w, fmt.Errorf("fresh physical completion did not advance the exact held Wrap: %v", priorErr))
			return
		}
		f.firstInput, f.first, f.firstRaw = input, got, bytes.Clone(raw)
		fmt.Printf("STATION_BROWSER_PHYSICAL_COMPLETION_COMMITTED %s %s %d\n", f.nonce, f.bound.attempt, got.Revision)
		if f.mode == "loss" {
			connection, _, err := http.NewResponseController(w).Hijack()
			if err != nil {
				f.reject(t, w, errors.New("could not discard the committed physical completion on the real TLS connection"))
				return
			}
			_ = connection.Close()
			fmt.Printf("STATION_BROWSER_PHYSICAL_COMPLETION_ACK_DROPPED %s %s %d\n", f.nonce, f.bound.attempt, got.Revision)
			return
		}
	} else {
		if f.replayed || got.Outcome != "replayed" || !bytes.Equal(raw, f.firstRaw) || input != f.firstInput ||
			got.Revision != f.first.Revision || !got.CompletedAt.Equal(f.first.CompletedAt) || *got.Disposition != *f.first.Disposition {
			f.reject(t, w, errors.New("physical completion replay did not preserve the exact first durable receipt"))
			return
		}
		f.replayed = true
		fmt.Printf("STATION_BROWSER_PHYSICAL_COMPLETION_REPLAYED %s %s %d\n", f.nonce, f.bound.attempt, got.Revision)
	}
	if err := relayStationPairResponse(w, response); err != nil {
		f.finish(err)
	}
}

func (f *physicalCompletionFixture) traceNext(t *testing.T, base http.Handler, w http.ResponseWriter, r *http.Request) {
	if sha256.Sum256([]byte(tokenFrom(r))) != f.ownerSession {
		base.ServeHTTP(w, r)
		return
	}
	response := httptest.NewRecorder()
	base.ServeHTTP(response, r)
	if response.Code != http.StatusOK {
		_ = relayStationPairResponse(w, response)
		return
	}
	var snapshot routing.AgentSnapshot
	if !wirejson.Decode(response.Body.Bytes(), &snapshot) {
		f.reject(t, w, errors.New("ordinary Next did not return a readable Agent snapshot"))
		return
	}
	if f.first.Outcome == "" {
		if !snapshot.CallbackReserved || snapshot.Work != nil || snapshot.CallbackOffer != nil {
			f.reject(t, w, errors.New("ordinary Next released the exact callback capacity before completion"))
			return
		}
		_ = relayStationPairResponse(w, response)
		return
	}
	if !f.replayed || snapshot.CallbackReserved || snapshot.CallbackOffer != nil || snapshot.Work == nil ||
		snapshot.Work.ID != f.contender.ID || snapshot.Work.QueueID != f.contender.QueueID || snapshot.Work.State != "offered" ||
		snapshot.Work.Revision != f.contender.Revision+1 {
		f.reject(t, w, errors.New("ordinary Next did not offer the original contender after exact completion replay"))
		return
	}
	if err := f.auditNext(r.Context()); err != nil {
		f.reject(t, w, err)
		return
	}
	if err := relayStationPairResponse(w, response); err != nil {
		f.finish(err)
		return
	}
	if !f.nextVerified {
		f.nextVerified = true
		fmt.Printf("STATION_BROWSER_PHYSICAL_COMPLETION_NEXT_VERIFIED %s %s %d\n", f.nonce, f.bound.attempt, f.first.Revision)
		f.finish(nil)
	}
}

func (f *physicalCompletionFixture) readBeforeCompletion(ctx context.Context, input agentCompletionRequest) (time.Time, error) {
	var idle time.Time
	err := f.audit.QueryRowContext(ctx, `SELECT a.idle_since
		FROM v2_voice.callback_reservations r
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.assigned_agent_id,i.queue_id)=(r.tenant_id,r.interaction_id,r.agent_id,r.queue_id)
		JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
		JOIN v2_voice.callback_physical_terminal_pilot_wraps v ON (v.tenant_id,v.attempt_id,v.interaction_id,v.agent_id,v.revision)
			=(r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,i.revision)
		JOIN v2_routing.interactions c ON (c.tenant_id,c.queue_id,c.id)=(r.tenant_id,r.queue_id,$7)
		WHERE (r.tenant_id,r.attempt_id,r.interaction_id,r.agent_id,r.session_hash,i.revision)=($1,$2,$3,$4,$5,$6)
		AND r.state='connected' AND i.state='callback_wrap_up' AND i.work_kind='callback'
		AND c.state='pending' AND c.assigned_agent_id IS NULL AND c.revision=$8
		AND NOT EXISTS (SELECT FROM v2_voice.callback_physical_completions x WHERE (x.tenant_id,x.attempt_id)=(r.tenant_id,r.attempt_id))`,
		f.bound.tenant, f.bound.attempt, f.bound.task, f.bound.agent, f.ownerSession[:], input.Revision, f.contender.ID, f.contender.Revision).
		Scan(&idle)
	return idle, err
}

func (f *physicalCompletionFixture) auditCompletion(ctx context.Context, input agentCompletionRequest, result callbackPhysicalCompletionReceipt) error {
	var exact bool
	err := f.audit.QueryRowContext(ctx, `SELECT i.state='callback_completed' AND i.revision=c.completed_revision AND r.state='completed'
		AND a.idle_since=c.completed_at AND d.disposition_id=$9 AND d.disposition_label=$10
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind)
			=(c.tenant_id,c.interaction_id,'interaction.callback_completed'))=1
		AND (SELECT count(*) FROM v2_routing.completion_receipts cr WHERE (cr.tenant_id,cr.interaction_id)=(c.tenant_id,c.interaction_id))=1
		FROM v2_voice.callback_physical_completions c
		JOIN v2_voice.callback_reservations r ON (r.tenant_id,r.attempt_id,r.interaction_id,r.queue_id,r.agent_id)
			=(c.tenant_id,c.attempt_id,c.interaction_id,c.queue_id,c.agent_id)
		JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id,i.assigned_agent_id)=(r.tenant_id,r.interaction_id,r.queue_id,r.agent_id)
		JOIN v2_routing.agent_state a ON (a.tenant_id,a.agent_id)=(r.tenant_id,r.agent_id)
		JOIN v2_routing.completion_receipts d ON (d.tenant_id,d.request_id,d.interaction_id,d.agent_id,d.from_revision)
			=(c.tenant_id,c.request_id,c.interaction_id,c.agent_id,c.wrap_revision)
		JOIN v2_voice.callback_physical_terminal_pilot_wraps w ON (w.tenant_id,w.attempt_id,w.event_id,w.receipt_digest,w.revision)
			=(c.tenant_id,c.attempt_id,c.wrap_event_id,c.receipt_digest,c.wrap_revision)
		JOIN v2_voice.callback_physical_pickups p ON (p.tenant_id,p.attempt_id,p.event_id)=(c.tenant_id,c.attempt_id,c.pickup_event_id)
		JOIN v2_routing.outbox e ON (e.tenant_id,e.id,e.interaction_id,e.revision,e.event_kind,e.agent_id,e.occurred_at)
			=(c.tenant_id,c.event_id,c.interaction_id,c.completed_revision,'interaction.callback_completed',c.agent_id,c.completed_at)
		WHERE (c.tenant_id,c.attempt_id,c.interaction_id,c.queue_id,c.agent_id,r.session_hash,c.request_id,c.wrap_revision,c.completed_at)
			=($1,$2,$3,$4,$5,$6,$7,$8,$11) AND c.completed_revision=$12`, f.bound.tenant, f.bound.attempt, f.bound.task,
		f.contender.QueueID, f.bound.agent, f.ownerSession[:], input.RequestID, input.Revision, input.DispositionID,
		physicalCompletionFixtureLabel, result.CompletedAt, result.Revision).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("independent physical completion did not confirm one exact receipt, outbox and idle update: exact=%t, %v", exact, err)
	}
	return nil
}

func (f *physicalCompletionFixture) auditNext(ctx context.Context) error {
	if err := f.auditCompletion(ctx, f.firstInput, f.first); err != nil {
		return err
	}
	var exact bool
	err := f.audit.QueryRowContext(ctx, `SELECT i.state='offered' AND i.revision=$5 AND i.assigned_agent_id=$4
		AND (SELECT count(*) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind)=(i.tenant_id,i.id,'offer.created'))=1
		AND EXISTS (SELECT FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind,o.revision,o.agent_id)
			=(i.tenant_id,i.id,'offer.created',i.revision,i.assigned_agent_id) AND o.occurred_at>=$6)
		FROM v2_routing.interactions i WHERE (i.tenant_id,i.id,i.queue_id)=($1,$2,$3)`,
		f.bound.tenant, f.contender.ID, f.contender.QueueID, f.bound.agent, f.contender.Revision+1, f.first.CompletedAt).Scan(&exact)
	if err != nil || !exact {
		return fmt.Errorf("independent Next audit did not confirm one exact ordinary offer after release: exact=%t, %v", exact, err)
	}
	return nil
}

func (f *physicalCompletionFixture) await(t *testing.T, ctx context.Context) {
	t.Helper()
	if f == nil {
		return
	}
	select {
	case err := <-f.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("did not observe the original signed-in completion, exact replay and ordinary Next")
	}
}
