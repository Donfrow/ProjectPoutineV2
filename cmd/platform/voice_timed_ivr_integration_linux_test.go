//go:build linux && amd64 && callbackstationqa && timedivrqa

package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"projectpoutinev2/internal/voice"
	"projectpoutinev2/internal/voicewire"
	"projectpoutinev2/internal/workflow"
)

const (
	timedIVRObserverTLS     = "/timed-ivr-observer-tls/input"
	timedIVRObserverControl = "/timed-ivr-observer-control/input"
)

type timedIVRFixture struct {
	owner                          *sql.DB
	tenant, queue, binding, digest string
	boundary                       time.Time
}

func TestTimedIVRPlatformPostgres(t *testing.T) {
	mode := os.Getenv("V2_TIMED_IVR_QA")
	if mode == "" {
		t.Skip("requires the disposable timed IVR switch and PostgreSQL")
	}
	if mode != "1" {
		t.Fatal("invalid timed IVR fixture mode")
	}
	stamp := os.Getenv("V2_IVR_TIMED_QA_BOUNDARY")
	boundary, err := time.Parse(time.RFC3339, stamp)
	if err != nil || boundary.Format(time.RFC3339) != stamp || boundary.Location() != time.UTC || !boundary.Equal(boundary.Truncate(time.Minute)) {
		t.Fatal("timed IVR requires the shared canonical UTC minute boundary")
	}
	ip, err := netip.ParseAddr(os.Getenv("V2_TIMED_IVR_POD_IP"))
	if err != nil || !ip.Is4() || !ip.IsPrivate() {
		t.Fatal("timed IVR mTLS requires this disposable pod's private IPv4 address")
	}
	config, err := pgx.ParseConfig(os.Getenv("V2_CALLBACK_OFFER_TEST_DSN"))
	if err != nil || config.Host != "127.0.0.1" || config.Port != 5439 || config.User != "station_qa" ||
		!strings.HasPrefix(config.Database, "ppv2_offer_qa_") || config.TLSConfig != nil || len(config.Fallbacks) != 0 {
		t.Fatal("timed IVR requires the isolated local qualification database")
	}
	ctx, stop := context.WithTimeout(t.Context(), 145*time.Second)
	defer stop()
	owner := stdlib.OpenDB(*config)
	defer owner.Close()
	role := stdlib.OpenDB(*config, stdlib.OptionAfterConnect(func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET ROLE v2_routing")
		return err
	}))
	defer role.Close()
	var exactRole bool
	if err := role.QueryRowContext(ctx, "SELECT current_user='v2_routing' AND session_user='station_qa'").Scan(&exactRole); err != nil || !exactRole {
		t.Fatal("timed IVR could not open its ordinary constrained routing role")
	}
	fixture := seedTimedIVR(t, ctx, owner, boundary)
	store := voice.New(role)
	go func() {
		waitBoundary := time.NewTimer(time.Until(boundary))
		defer waitBoundary.Stop()
		select {
		case <-ctx.Done():
		case <-waitBoundary.C:
			store.Run(ctx)
		}
	}()
	facts := make(chan voicewire.Event, 16)
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+voicewire.Path, timedIVRAcceptedFacts(store, fixture.binding, facts))
	mux.HandleFunc("POST "+voicewire.WorkflowClaimPath, workflowEffectClaimHandler(store))
	trust := newBrowserLinkFixturePKI(t)
	server := trust.issue(voicewire.ServerName, x509.ExtKeyUsageServerAuth)
	observer := trust.issue(voicewire.SwitchName, x509.ExtKeyUsageClientAuth)
	listener, err := net.Listen("tcp4", net.JoinHostPort(ip.String(), "9443"))
	if err != nil {
		t.Fatal("timed IVR could not bind its private mTLS listener")
	}
	httpServer := &http.Server{Handler: voiceRoleHandler(mux), ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout: 4 * time.Second, WriteTimeout: 4 * time.Second, IdleTimeout: 5 * time.Second,
		MaxHeaderBytes: 4 << 10, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, ClientAuth: tls.RequireAndVerifyClientCert,
			ClientCAs: trust.ca, Certificates: []tls.Certificate{server}, VerifyConnection: func(state tls.ConnectionState) error {
				if len(state.PeerCertificates) == 1 && bytes.Equal(state.PeerCertificates[0].Raw, observer.Certificate[0]) {
					return nil
				}
				return fmt.Errorf("unexpected timed IVR observer identity")
			}}}
	defer httpServer.Close()
	listenerResult := make(chan error, 1)
	go func() { listenerResult <- httpServer.ServeTLS(listener, "", "") }()
	requireStationPairDir(t, timedIVRObserverTLS, os.ModeSetgid|0o750)
	writeStationPairPKI(t, timedIVRObserverTLS, stationServiceFixtureTLS{root: trust.ca, ca: trust.issuer, server: server}, observer)
	requireStationPairDir(t, timedIVRObserverControl, os.ModeSetgid|0o750)
	writeStationPairFile(t, timedIVRObserverControl, "binding", []byte(fixture.binding+"\n"), 0o440)
	fmt.Printf("TIMED_IVR_PLATFORM_READY %s\n", fixture.binding)
	fixture.qualify(t, ctx, facts, listenerResult)
}

func seedTimedIVR(t *testing.T, ctx context.Context, db *sql.DB, boundary time.Time) timedIVRFixture {
	t.Helper()
	f := timedIVRFixture{owner: db, tenant: stationServiceFixtureUUID(t), queue: stationServiceFixtureUUID(t),
		binding: stationServiceFixtureUUID(t), boundary: boundary}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal("begin timed IVR scratch fixture:", err)
	}
	defer tx.Rollback()
	var now time.Time
	if err := tx.QueryRowContext(ctx, `SELECT clock_timestamp() WHERE NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled)`).Scan(&now); err != nil {
		t.Fatal("expected no enabled route in the scratch database:", err)
	}
	if boundary.Sub(now) < 3*time.Second || boundary.Sub(now) > 100*time.Second {
		t.Fatal("timed IVR shared boundary is outside the fixture window")
	}
	zone, err := time.LoadLocation("Pacific/Auckland")
	if err != nil {
		t.Fatal("timed IVR fixture IANA time zone unavailable:", err)
	}
	end := boundary.In(zone)
	begin := end.Add(-time.Hour)
	day := (int(begin.Weekday())+6)%7 + 1
	forged := boundary.Add(-15 * time.Minute).Format(time.RFC3339)
	schedule := fmt.Sprintf(`{"mode":"weekly","zone":"Pacific/Auckland","checkAtVariable":"fixture_time","intervals":[{"day":%d,"start":%q,"end":%q}]}`,
		day, begin.Format("15:04"), end.Format("15:04"))
	graph := workflow.Graph{Revision: "1", Channel: "voice", Role: "standard", Nodes: []workflow.Node{
		{ID: "start", Kind: "start", Exits: map[string]string{"next": "override"}},
		{ID: "override", Kind: "setVariable", Exits: map[string]string{"next": "schedule"},
			Config: json.RawMessage(fmt.Sprintf(`{"variable":"fixture_time","value":%q}`, forged))},
		{ID: "schedule", Kind: "schedule", Exits: map[string]string{"open": "hold", "closed": "finish", "otherwise": "finish"}, Config: json.RawMessage(schedule)},
		{ID: "hold", Kind: "musicOnHold", Exits: map[string]string{"next": "menu"}, Config: json.RawMessage(`{"seconds":2}`)},
		{ID: "menu", Kind: "menu", Exits: map[string]string{"digit:1": "queue", "noInput": "finish", "error": "finish"}, Config: json.RawMessage(`{"digit":"1"}`)},
		{ID: "queue", Kind: "enqueue", Config: json.RawMessage(fmt.Sprintf(`{"queueId":%q}`, f.queue))},
		{ID: "finish", Kind: "disconnect"},
	}}
	if issues := workflow.ValidateVoiceGraph(graph); len(issues) != 0 {
		t.Fatalf("invalid timed IVR pinned graph: %+v", issues)
	}
	f.digest, err = workflow.Digest(graph)
	if err != nil {
		t.Fatal("digest timed IVR workflow:", err)
	}
	snapshot, err := json.Marshal(graph)
	if err != nil {
		t.Fatal("marshal timed IVR workflow:", err)
	}
	author, flow := stationServiceFixtureUUID(t), stationServiceFixtureUUID(t)
	seed := func(query string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, query, args...); err != nil {
			t.Fatal("seed timed IVR scratch rows:", err)
		}
	}
	seed(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES ($1,$2,'Timed IVR QA',decode(repeat('12',32),'hex'))`, f.tenant, "timed-ivr-"+f.tenant)
	seed(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES ($1,$2,'author@example.invalid','Fixture author','admin',decode(repeat('12',32),'hex'),decode(repeat('21',32),'hex'))`, f.tenant, author)
	seed(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'Timed IVR queue')`, f.tenant, f.queue)
	seed(`INSERT INTO v2_workflow.workflows(tenant_id,id,name,channel,role,head,active) VALUES ($1,$2,'Timed IVR','voice','standard',1,1)`, f.tenant, flow)
	seed(`INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id) VALUES ($1,$2,1,$3,$4,$5)`, f.tenant, flow, f.digest, snapshot, author)
	seed(`INSERT INTO v2_workflow.publications(tenant_id,workflow_id,number,previous,author_id) VALUES ($1,$2,1,0,$3)`, f.tenant, flow, author)
	seed(`INSERT INTO v2_voice.bindings(generation,tenant_id,queue_id,enabled) VALUES ($1,$2,$3,true)`, f.binding, f.tenant, f.queue)
	seed(`INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled)
		VALUES ($1,$2,$3,$4,1,$5,$6,true)`, f.tenant, f.binding, f.queue, flow, f.digest, snapshot)
	if err := tx.Commit(); err != nil {
		t.Fatal("commit timed IVR fixture:", err)
	}
	return f
}

func timedIVRAcceptedFacts(store *voice.Store, binding string, accepted chan<- voicewire.Event) http.HandlerFunc {
	normal := voiceEventHandler(store)
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		response := httptest.NewRecorder()
		normal(response, r)
		var event voicewire.Event
		var acknowledgment voicewire.Receipt
		if response.Code == http.StatusOK && json.Unmarshal(body, &event) == nil && event.Binding == binding &&
			json.Unmarshal(response.Body.Bytes(), &acknowledgment) == nil && acknowledgment.Outcome == "accepted" && acknowledgment.ID == event.ID() {
			select {
			case accepted <- event:
			case <-r.Context().Done():
				return
			}
		}
		for key, values := range response.Header() {
			w.Header()[key] = values
		}
		w.WriteHeader(response.Code)
		_, _ = w.Write(response.Body.Bytes())
	}
}

func (f timedIVRFixture) qualify(t *testing.T, ctx context.Context, facts <-chan voicewire.Event, failed <-chan error) {
	t.Helper()
	seen := make(map[string]voicewire.Event)
	next := func(kind string) voicewire.Event {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				t.Fatalf("timed IVR never received accepted %s: %v", kind, ctx.Err())
			case err := <-failed:
				t.Fatal("private timed IVR listener stopped:", err)
			case event := <-facts:
				if saved, found := seen[event.ID()]; found {
					if saved != event {
						t.Fatal("timed IVR accepted a changed event replay")
					}
					continue
				}
				seen[event.ID()] = event
				if event.Kind != kind {
					t.Fatalf("timed IVR observed %s before expected %s", event.Kind, kind)
				}
				f.assertReceipt(t, ctx, event)
				return event
			}
		}
	}
	observation := next("open")
	fmt.Printf("TIMED_IVR_PLATFORM_OBSERVER_OPEN %s %s\n", f.binding, observation.Observation)
	var previous voicewire.Event
	for _, branch := range []string{"open", "closed"} {
		park := next("park")
		if park.Observation != observation.Observation || (branch == "open") != park.At.Before(f.boundary) ||
			park.At.Before(f.boundary.Add(-2*time.Second)) || park.At.After(f.boundary.Add(30*time.Second)) ||
			(previous.Core != "" && (park.Core != previous.Core || park.Leg == previous.Leg || !park.At.After(previous.At))) {
			t.Fatal("native park did not straddle the exact fixture boundary on distinct same-core dialogs")
		}
		var deadline time.Time
		if err := f.owner.QueryRowContext(ctx, `SELECT deadline FROM v2_voice.calls WHERE
			(tenant_id,binding,queue_id,id,observation,core_uuid,caller_leg,visit)=($1,$2,$3,$4,$5,$6,$7,1)`,
			f.tenant, f.binding, f.queue, park.CallID(), park.Observation, park.Core, park.Leg).Scan(&deadline); err != nil ||
			!deadline.Add(-voicewire.ParkLimit).Equal(park.At) {
			t.Fatalf("durable schedule input did not match the native Park time: %v", err)
		}
		fmt.Printf("TIMED_IVR_PLATFORM_PARK %s %s %s %d %d\n", branch, park.Core, park.Leg, park.At.UnixMicro(), deadline.UnixMicro())
		var armed, chosen voicewire.Event
		var resume time.Time
		if branch == "open" {
			elapsed := next("workflow_effect")
			armed = next("workflow_armed")
			if !sameTimedIVRDialog(park, elapsed) || !sameTimedIVRDialog(park, armed) || elapsed.Reason != "elapsed" || elapsed.Workflow == armed.Workflow {
				t.Fatal("Music on Hold or Menu arm lacked exact distinct-call effect identity")
			}
			resume = f.assertEffects(t, ctx, park, deadline, elapsed, armed)
			fmt.Printf("TIMED_IVR_PLATFORM_MENU_ARMED %s %s %s %d\n", armed.Core, armed.Leg, armed.Workflow, armed.At.UnixMicro())
			chosen = next("workflow_effect")
			if !sameTimedIVRDialog(park, chosen) || chosen.Reason != "chosen" || chosen.Workflow != armed.Workflow || chosen.At.Before(armed.At) {
				t.Fatal("native Menu did not confirm exactly one chosen digit on the already armed original call")
			}
		}
		f.assertPhase(t, ctx, branch, park, deadline, resume, chosen)
		fmt.Printf("TIMED_IVR_PLATFORM_PHASE_VERIFIED %s %s %s\n", branch, park.Core, park.Leg)
		terminal := next("end")
		if !sameTimedIVRDialog(park, terminal) || !terminal.At.After(park.At) {
			t.Fatal("timed IVR received terminal proof for another dialog")
		}
		var settled bool
		if err := f.owner.QueryRowContext(ctx, `SELECT state='closed' AND switched_end_at=$5 AND switched_end_reason=$6 AND deadline=$7
			FROM v2_voice.calls WHERE (tenant_id,binding,id,caller_leg)=($1,$2,$3,$4)`,
			f.tenant, f.binding, park.CallID(), park.Leg, terminal.At, terminal.Reason, deadline).Scan(&settled); err != nil || !settled {
			t.Fatalf("timed IVR terminal did not close its original durable call: %v", err)
		}
		previous = park
	}
	var calls, interactions int
	if err := f.owner.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM v2_voice.calls WHERE tenant_id=$1 AND binding=$2),
		(SELECT count(*) FROM v2_routing.interactions WHERE tenant_id=$1 AND queue_id=$3)`, f.tenant, f.binding, f.queue).Scan(&calls, &interactions); err != nil || calls != 2 || interactions != 1 {
		t.Fatalf("expected exactly two native calls and one queue task, got %d and %d: %v", calls, interactions, err)
	}
	fmt.Printf("TIMED_IVR_PLATFORM_VERIFIED %s\n", f.binding)
}

func sameTimedIVRDialog(park, event voicewire.Event) bool {
	return park.Binding == event.Binding && park.Observation == event.Observation && park.Core == event.Core && park.Leg == event.Leg
}

func (f timedIVRFixture) assertReceipt(t *testing.T, ctx context.Context, event voicewire.Event) {
	t.Helper()
	digest, err := event.Digest()
	if err != nil {
		t.Fatal("digest exact native event:", err)
	}
	var exact bool
	if err := f.owner.QueryRowContext(ctx, `SELECT digest=$4 AND outcome='accepted' AND conflict_at IS NULL FROM v2_voice.receipts
		WHERE (tenant_id,binding,event_id)=($1,$2,$3)`, f.tenant, f.binding, event.ID(), digest).Scan(&exact); err != nil || !exact {
		t.Fatalf("native %s receipt was not independently committed: %v", event.Kind, err)
	}
}

func (f timedIVRFixture) assertEffects(t *testing.T, ctx context.Context, park voicewire.Event, deadline time.Time, elapsed, armed voicewire.Event) time.Time {
	t.Helper()
	var resume, treatmentCreated, treatmentClaimed, menuCreated time.Time
	var correct bool
	if err := f.owner.QueryRowContext(ctx, `SELECT h.resume_at,h.created_at,h.claimed_at,m.created_at,
		h.kind='musicOnHold' AND h.node_id='hold' AND h.outcome='elapsed' AND h.deadline<=$6 AND h.claimed_at<=$7
		AND m.kind='menu' AND m.node_id='menu' AND m.outcome IS NULL AND m.activated_at=$8 AND m.deadline<=$6
		AND w.status='running' AND c.interaction_id IS NULL
		FROM v2_voice.workflow_effects h JOIN v2_voice.workflow_effects m USING (tenant_id,call_id)
		JOIN v2_voice.workflow_runs w USING (tenant_id,call_id)
		JOIN v2_voice.calls c ON (c.tenant_id,c.id)=(w.tenant_id,w.call_id)
		WHERE (h.tenant_id,h.call_id,h.operation,m.operation,w.binding)=($1,$2,$3,$4,$5)`,
		f.tenant, park.CallID(), elapsed.Workflow, armed.Workflow, f.binding, deadline, elapsed.At, armed.At).
		Scan(&resume, &treatmentCreated, &treatmentClaimed, &menuCreated, &correct); err != nil || !correct ||
		resume.Sub(treatmentCreated) < 1980*time.Millisecond || resume.Sub(treatmentCreated) > 2*time.Second ||
		menuCreated.Before(resume) || armed.At.Before(resume) || elapsed.At.Sub(treatmentClaimed) < 1900*time.Millisecond {
		t.Fatalf("durable 2s treatment and later native Menu arm failed exact verification: %v", err)
	}
	return resume
}

func (f timedIVRFixture) assertPhase(t *testing.T, ctx context.Context, branch string, park voicewire.Event, deadline, resume time.Time, chosen voicewire.Event) {
	t.Helper()
	for {
		var status string
		var traceJSON []byte
		var outboxAt sql.NullTime
		var effects, chosenEffects, tasks, outbox, attempts int
		err := f.owner.QueryRowContext(ctx, `SELECT coalesce(w.status,''),coalesce(w.trace,'[]'::jsonb),
			(SELECT count(*) FROM v2_voice.workflow_effects e WHERE (e.tenant_id,e.call_id)=(c.tenant_id,c.id)),
			(SELECT count(*) FROM v2_voice.workflow_effects e WHERE (e.tenant_id,e.call_id,e.operation)=(c.tenant_id,c.id,nullif($5,'')::uuid) AND e.kind='menu' AND e.outcome='chosen'),
			(SELECT count(*) FROM v2_routing.interactions i WHERE i.tenant_id=c.tenant_id AND i.external_id='voice:'||c.id),
			(SELECT count(*) FROM v2_routing.outbox o JOIN v2_routing.interactions i ON (i.tenant_id,i.id)=(o.tenant_id,o.interaction_id)
				WHERE i.tenant_id=c.tenant_id AND i.id=c.interaction_id AND i.queue_id=c.queue_id AND i.voice_deadline=$4
				AND o.revision=1 AND o.event_kind='interaction.enqueued' AND o.agent_id IS NULL),
			(SELECT min(o.occurred_at) FROM v2_routing.outbox o WHERE (o.tenant_id,o.interaction_id,o.event_kind)=(c.tenant_id,c.interaction_id,'interaction.enqueued')),
			(SELECT count(*) FROM v2_voice.media_attempts a WHERE (a.tenant_id,a.call_id)=(c.tenant_id,c.id))
			FROM v2_voice.calls c LEFT JOIN v2_voice.workflow_runs w ON (w.tenant_id,w.call_id,w.binding)=(c.tenant_id,c.id,c.binding)
			JOIN v2_voice.workflow_bindings p ON (p.tenant_id,p.binding,p.digest)=(c.tenant_id,c.binding,$6)
			WHERE (c.tenant_id,c.binding,c.id,c.deadline)=($1,$2,$3,$4)`,
			f.tenant, f.binding, park.CallID(), deadline, chosen.Workflow, f.digest).
			Scan(&status, &traceJSON, &effects, &chosenEffects, &tasks, &outbox, &outboxAt, &attempts)
		if err != nil {
			t.Fatal("audit timed IVR workflow and routing state:", err)
		}
		if status == "" || status == "running" {
			waitStationPairTick(t, ctx, "timed IVR terminal workflow result")
			continue
		}
		var trace []workflow.Visit
		if err := json.Unmarshal(traceJSON, &trace); err != nil {
			t.Fatal("decode saved timed IVR workflow trace:", err)
		}
		want := []workflow.Visit{{NodeID: "start", Kind: "start", Exit: "next"}, {NodeID: "override", Kind: "setVariable", Exit: "next"},
			{NodeID: "schedule", Kind: "schedule", Exit: branch}}
		if branch == "closed" {
			want = append(want, workflow.Visit{NodeID: "finish", Kind: "disconnect"})
			if status != "declined" || effects != 0 || tasks != 0 || outbox != 0 || outboxAt.Valid {
				t.Fatal("closed timed IVR branch produced a treatment or routing task")
			}
		} else {
			want = append(want, workflow.Visit{NodeID: "hold", Kind: "musicOnHold", Exit: "elapsed"},
				workflow.Visit{NodeID: "menu", Kind: "menu", Exit: "chosen"}, workflow.Visit{NodeID: "queue", Kind: "enqueue"})
			if status != "enqueued" || effects != 2 || chosenEffects != 1 || tasks != 1 || outbox != 1 || !outboxAt.Valid ||
				outboxAt.Time.Before(resume) || outboxAt.Time.Before(chosen.At) || !outboxAt.Time.Before(deadline) {
				t.Fatal("open timed IVR branch did not enqueue once after due and confirmed Menu input")
			}
		}
		if attempts != 0 || !slices.Equal(trace, want) {
			t.Fatalf("timed IVR %s changed its pinned trace or created a media attempt: trace=%+v attempts=%d", branch, trace, attempts)
		}
		return
	}
}
