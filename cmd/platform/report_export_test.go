package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"net/http"
	"net/http/httptest"
	"os"
	"projectpoutinev2/internal/history"
	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/quality"
	"projectpoutinev2/internal/recordingevidence"
	"strings"
	"testing"
	"time"
)

func TestDigitalReportingHTTP(t *testing.T) {
	dsn := os.Getenv("V2_CALLBACK_OFFER_TEST_DSN")
	if dsn == "" {
		t.Skip("requires dedicated PostgreSQL")
	}
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil || cfg.Database != "ppv2_offer_qa_next" {
		t.Skip("requires ppv2_offer_qa_next")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	check := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	open := func(role string) *sql.DB {
		db := stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(func(ctx context.Context, c *pgx.Conn) error { _, e := c.Exec(ctx, "SET ROLE "+role); return e }))
		t.Cleanup(func() { db.Close() })
		return db
	}
	db := open("postgres")
	exec := func(query string, args ...any) { t.Helper(); _, e := db.ExecContext(ctx, query, args...); check(e) }
	var tenant, user, queue, task, next, leg, card string
	check(db.QueryRowContext(ctx, "SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid()").Scan(&tenant, &user, &queue, &task, &next, &leg, &card))
	exec(`INSERT INTO v2_identity.tenants(id,slug,name,provision_digest) VALUES ($1,$2,'Report',decode('00','hex'))`, tenant, "report-"+tenant)
	exec(`INSERT INTO v2_identity.users(tenant_id,id,email,display_name,role,salt,password_hash) VALUES ($1,$2,'report@report.invalid','Reporting user','reporting',decode('00','hex'),decode('00','hex'))`, tenant, user)
	token := tenant + "." + strings.Repeat("a", 43)
	other := tenant + "." + strings.Repeat("b", 43)
	for _, s := range []string{token, other} {
		hash := sha256.Sum256([]byte(s))
		exec(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')`, tenant, user, hash[:])
	}
	exec(`INSERT INTO v2_routing.queues(tenant_id,id,name) VALUES ($1,$2,'=Risk')`, tenant, queue)
	for _, id := range []string{task, next} {
		exec(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,id,external_id,subject) VALUES($1,$2,$3,$4,'Reporting')`, tenant, queue, id, "report-"+id)
	}
	from, to, e := operations.CivilRange("2026-11-01", "2026-11-02", "America/New_York")
	check(e)
	if to.Sub(from) != 25*time.Hour {
		t.Fatal("fall DST")
	}
	for i, kind := range []string{"interaction.enqueued", "interaction.voice_bridged", "interaction.voice_transferred", "interaction.voice_transfer_arrived", "interaction.voice_bridged", "interaction.completed"} {
		id := task
		if i >= 3 {
			id = next
		}
		exec(`INSERT INTO v2_history.events(tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
 VALUES($1,gen_random_uuid(),$2,$3,$4,$5,decode(repeat('00',32),'hex'),$3)`, tenant, id, i%3+1, kind, from.Add(time.Duration(i)*time.Hour))
	}
	var evaluator, session, agent, segment, media, acceptance, agentSession, secondCard string
	check(db.QueryRowContext(ctx, "SELECT gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),gen_random_uuid()").Scan(&evaluator, &session, &agent, &segment, &media, &acceptance, &agentSession, &secondCard))
	now := to.Add(-time.Second)
	owner, e := recordingevidence.NewOwner(t.TempDir(), func() time.Time { return now })
	check(e)
	defer owner.Close()
	seg := recordingevidence.Segment{Scope: recordingevidence.Scope{TenantID: tenant, TaskID: task, LegID: leg, SegmentID: segment, MediaVersionID: media}, OriginalQueueID: queue, AgentID: agent, AcceptedSessionID: agentSession, AcceptanceID: acceptance, AcceptedAt: from, StartedAt: from, EndedAt: from.Add(time.Hour)}
	obs := recordingevidence.Observation{CheckedAt: now, ValidUntil: now.Add(20 * time.Second)}
	win := recordingevidence.Window{NotBefore: from, ExpiresAt: to.Add(time.Hour)}
	check(owner.Register(seg, recordingevidence.Consent{Scope: seg.Scope, Synthetic: true, Granted: true, GrantedAt: from, Observation: obs}, win.ExpiresAt))
	check(owner.Finalize(seg.Scope, []byte("synthetic")))
	req := recordingevidence.Request{Scope: seg.Scope, SessionID: session}
	owner.SetAccess(recordingevidence.Facts{Segment: seg,
		Session:    recordingevidence.Session{TenantID: tenant, UserID: evaluator, ID: session, Role: recordingevidence.Quality, UserActive: true, Window: win, Observation: obs},
		QueueGrant: recordingevidence.QueueGrant{TenantID: tenant, UserID: evaluator, QueueID: queue, Role: recordingevidence.Quality, Window: win, Observation: obs},
		Listen:     recordingevidence.ListenGrant{TenantID: tenant, UserID: evaluator, Allowed: true, Window: win, Observation: obs}})
	reviews, e := quality.NewRecordingReviews(owner, t.TempDir())
	check(e)
	reviews.Grant(req, quality.ReviewRights{Publish: true, Score: true, Share: true})
	submit := func(id string) {
		cmd := quality.ReviewCommand{CardID: id, EvaluatorID: evaluator, Action: "publish", Questions: []quality.Question{{ID: "q1", Text: "Greeting?", Weight: 9}, {ID: "q2", Text: "Closing?", Weight: 1}}}
		_, err := reviews.Apply(req, cmd)
		check(err)
		cmd.Action, cmd.Version = "start", 1
		_, err = reviews.Apply(req, cmd)
		check(err)
		cmd.Action, cmd.Expected, cmd.Answers = "submit", 1, map[string]bool{"q1": true, "q2": false}
		_, err = reviews.Apply(req, cmd)
		check(err)
	}
	submit(card)
	now = to
	_, e = reviews.Apply(req, quality.ReviewCommand{EvaluatorID: evaluator, CardID: card, Action: "share", Expected: 2})
	check(e)
	_, review, e := reviews.Projection(req, evaluator, card)
	check(e)
	if !review.SubmittedAt.Equal(to.Add(-time.Second)) || review.Answers != nil {
		t.Fatal("invalid owner projection")
	}
	tx, e := open("v2_event_projector").BeginTx(ctx, nil)
	check(e)
	defer tx.Rollback()
	_, e = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", tenant)
	check(e)
	for range 2 {
		check(history.ProjectCurrentReview(ctx, tx, reviews, req, evaluator, card))
	}
	for _, revision := range []int64{3, 4} {
		for _, field := range []string{"agent", "queue", "media", "segment", "leg", "task"} {
			changed, otherReview := seg, review
			otherReview.Revision = revision
			switch field {
			case "agent":
				changed.AgentID = next
			case "queue":
				changed.OriginalQueueID = next
			case "media":
				changed.MediaVersionID = next
			case "segment":
				changed.SegmentID = next
			case "leg":
				changed.LegID = next
			case "task":
				changed.TaskID = next
			}
			otherReview.Scope, otherReview.AgentID, otherReview.QueueID = changed.Scope, changed.AgentID, changed.OriginalQueueID
			if history.ProjectReview(ctx, tx, changed, otherReview) == nil {
				t.Fatalf("changed %s accepted at revision %d", field, revision)
			}
		}
	}
	review.Score = 60
	if history.ProjectReview(ctx, tx, seg, review) == nil {
		t.Fatal("conflicting replay")
	}
	submit(secondCard)
	check(history.ProjectCurrentReview(ctx, tx, reviews, req, evaluator, secondCard))
	reviews.Grant(req, quality.ReviewRights{})
	if history.ProjectCurrentReview(ctx, tx, reviews, req, evaluator, card) == nil {
		t.Fatal("revoked projection succeeded")
	}
	check(tx.Commit())
	app := &application{identity: identity.New(open("v2_identity")), operations: operations.New(nil, nil, open("v2_ops_reporting"))}
	mux := http.NewServeMux()
	app.tenantRoutes(mux)
	call := func(method, path, cookie string, status int) string {
		t.Helper()
		body := ""
		if method == http.MethodPost {
			body = `{"from":"2026-11-01","to":"2026-11-02","zone":"America/New_York"}`
		}
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Origin", "https://tenant")
		r.Header.Set("X-Report-Tenant", tenant)
		r.Header.Set("X-Report-User", user)
		r.Header.Set("Content-Type", "application/json")
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s got %d %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	var report operations.Report
	check(json.Unmarshal([]byte(call("GET", "/api/reporting?from=2026-11-01&to=2026-11-02&zone=America%2FNew_York", token, 200)), &report))
	if report.Entered != 1 || report.QueueVisits != 2 || report.AcceptedLegs != 2 || report.Completed != 1 || report.Reviews == nil || report.Reviews.Segments != 1 || report.Reviews.Submitted != 1 || report.Reviews.Average == nil || *report.Reviews.Average != 90 {
		t.Fatalf("cohort mismatch %+v %+v", report, report.Reviews)
	}
	const path = "/api/reporting/exports"
	issue := func() string {
		var data struct{ ID string }
		check(json.Unmarshal([]byte(call("POST", path, token, 201)), &data))
		return path + "/" + data.ID
	}
	url := issue()
	call("GET", url, other, 404)
	csv := call("GET", url, token, 200)
	if !strings.Contains(csv, "'=Risk") || !strings.Contains(csv, "90.00") {
		t.Fatal(csv)
	}
	call("GET", url, token, 404)
	// The segment ended on an earlier local day. Include its later submission
	// only until a higher revision reopens that card. The reopen has neither
	// a recorded nor a submitted timestamp inside the requested window.
	// A second card was submitted exactly at the start of November 2.
	const laterDay = "/api/reporting?from=2026-11-03&to=2026-11-04&zone=America%2FNew_York"
	for i, want := range []int64{1, 0} {
		exec(`INSERT INTO v2_history.review_facts
		 (tenant_id,task_id,leg_id,segment_id,evaluator_id,card_id,revision,recorded_at,submitted_at,score)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,CASE WHEN $9 THEN $10::timestamptz END,CASE WHEN $9 THEN 75 END)`,
			tenant, task, leg, segment, evaluator, card, 10+i, seg.EndedAt, i == 0, to.Add(25*time.Hour))
		var nextReport operations.Report
		check(json.Unmarshal([]byte(call("GET", laterDay, token, 200)), &nextReport))
		reviews := nextReport.Reviews
		if reviews == nil || reviews.Segments != 0 || reviews.Submitted != want ||
			want == 0 && reviews.Average != nil || want == 1 && (reviews.Average == nil || *reviews.Average != 75) {
			t.Fatal("wrong submission window across review revisions")
		}
	}
	url = issue()
	exec("UPDATE v2_identity.users SET active=false WHERE tenant_id=$1 AND id=$2", tenant, user)
	call("GET", url, token, 401)
	call("POST", path, token, 401)
}
