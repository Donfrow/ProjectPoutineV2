package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"projectpoutinev2/internal/identity"
	"projectpoutinev2/internal/operations"
	"projectpoutinev2/internal/routing"
)

// REP-2, HRP-2/3/5, ACD-26. Only the disposable database fixture may
// manufacture routing facts. All reads go through the signed TLS gateway.
func testOperationsWorkspaces(t *testing.T, f coreFixture, tenant, password string, auth *identity.Store,
	login func(string, string) string, replace func(string), replacement *http.Client, origin string) {
	t.Helper()
	ctx := t.Context()
	input := func(name string) identity.AccountInput {
		return identity.AccountInput{DisplayName: name, Email: name + "@core.invalid", Password: password}
	}
	agent, err := auth.CreateAgent(ctx, tenant, input("Avery"))
	coreCheck(t, err)
	peer, err := auth.CreateAgent(ctx, tenant, input("Jordan"))
	coreCheck(t, err)
	boss, err := auth.CreateStaff(ctx, tenant, input("supervisor"), "supervisor")
	coreCheck(t, err)
	_, err = auth.CreateStaff(ctx, tenant, input("reporting"), "reporting")
	coreCheck(t, err)
	sign := func(name string) string { return login("core-operations", name) }
	admin, supervisor, member, analyst := sign("admin"), sign("supervisor"), sign("Avery"), sign("reporting")
	foreign := login("core-first", "reporting")
	call := f.call
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := f.db.ExecContext(ctx, q, args...)
		coreCheck(t, err)
	}
	queue := func(name string) string {
		var q routing.Queue
		call(admin, "admin/queues", fmt.Sprintf(`{"name":"%s"}`, name), 201, &q)
		return q.ID
	}
	team, other := queue("Support"), queue("Escalations")
	for _, id := range []string{agent.ID, peer.ID} {
		call(admin, "admin/members", fmt.Sprintf(`{"queueId":"%s","agentId":"%s"}`, team, id), 200, nil)
	}
	grant := func() {
		call(admin, "admin/operations/scopes", fmt.Sprintf(`{"supervisorId":"%s","queueIds":["%s"]}`, boss.ID, team), 200, nil)
	}
	grant()
	base := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC)
	// The observer is offline. Exercise the normal source-call and claimed
	// transfer constraints independently of the historical event clock.
	voiceDeadline := time.Now().Add(time.Hour).Truncate(time.Microsecond)
	id := func(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }
	// The same wall-clock hour occurs twice in Toronto. No date filter
	// should drop either instant or combine their elapsed-hour buckets.
	task := func(n int, q, state string, owner any, at time.Time, stages ...string) {
		t.Helper()
		var deadline, source, callID any
		key, subject := fmt.Sprintf("chat:private-%d", n), "private fixture"
		if n == 3 || n == 4 || n == 5 {
			deadline = voiceDeadline
			key, subject = "voice:"+id(n), "Local voice call"
			if n != 4 {
				exec(`WITH binding AS (
				 INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,disabled_at) VALUES($1,$2,gen_random_uuid(),now()) RETURNING *
				), observation AS (
				 INSERT INTO v2_voice.observations(tenant_id,queue_id,binding,id,opened_at)
				 SELECT tenant_id,queue_id,generation,gen_random_uuid(),now() FROM binding RETURNING *
				) INSERT INTO v2_voice.calls(tenant_id,queue_id,binding,id,observation,state,deadline,core_uuid,caller_leg)
				 SELECT tenant_id,queue_id,binding,$3,id,'parked',$4,gen_random_uuid(),gen_random_uuid() FROM observation`, tenant, q, id(n), deadline)
			}
		}
		if n == 4 {
			source = id(3)
			callID = id(3)
			exec(`UPDATE v2_voice.calls SET visit=2,routed_queue_id=$3 WHERE tenant_id=$1 AND id=$2`, tenant, callID, q)
			exec(`INSERT INTO v2_voice.transfers(tenant_id,call_id,request_id,source_id,source_revision,agent_id,
				attempt_id,target_queue_id,claimed_at,dispatch_deadline)
				VALUES($1,$2,gen_random_uuid(),$3,2,$4,gen_random_uuid(),$5,now(),$6)`, tenant, callID, source, agent.ID, q, deadline)
		}
		exec(`INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,assigned_agent_id,
   enqueued_at,revision,voice_deadline,voice_source_id,voice_call_id,voice_can_answer)
   VALUES ($1,$2,$3,$4,$13,$5,$6,$7,$8,$9,$10,$11,$12)`,
			tenant, id(n), q, key, state, owner, at, len(stages), deadline, source, callID, deadline != nil, subject)
		for i, stage := range stages {
			var actor any
			if i > 0 {
				actor = owner
			}
			if stage == "offer.created" {
				actor = peer.ID
			}
			instant := at.Add(time.Duration(i) * 10 * time.Second)
			if n == 6 && i == 1 {
				instant = at.Add(-time.Second)
			}
			exec(`WITH added AS (
    INSERT INTO v2_routing.outbox(tenant_id,interaction_id,revision,event_kind,occurred_at,agent_id)
    VALUES ($1,$2,$3,$4,$5,$6) RETURNING *)
    INSERT INTO v2_history.events(tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
    SELECT tenant_id,id,interaction_id,revision,event_kind,occurred_at,decode(repeat('00',32),'hex'),$7 FROM added`,
				tenant, id(n), i+1, stage, instant, actor, 10000+n*10+i)
		}
	}
	const entry = "interaction.enqueued"
	const picked = "offer.accepted"
	const wrap = "interaction.wrap_up"
	const done = "interaction.completed"
	const sent = "interaction.voice_transferred"
	const bridged = "interaction.voice_bridged"
	task(1, team, "completed", agent.ID, base, entry, "offer.created", picked, wrap, done)
	task(2, team, "abandoned", nil, base, entry, "interaction.abandoned")
	task(3, team, "transferred", agent.ID, base, entry, bridged, sent)
	task(4, other, "completed", peer.ID, base.Add(time.Minute), "interaction.voice_transfer_arrived", bridged, wrap, done)
	task(5, team, "transferred", agent.ID, base, entry, bridged, sent)
	task(6, team, "abandoned", nil, base, entry, "interaction.abandoned")
	task(7, team, "completed", agent.ID, base.Add(time.Hour), entry, picked, wrap, done)
	exec(`INSERT INTO v2_routing.dispositions(tenant_id,id,label) VALUES ($1,'fixed','Renamed')`, tenant)
	exec(`INSERT INTO v2_routing.completion_receipts(tenant_id,interaction_id,agent_id,request_id,from_revision,disposition_id,disposition_label)
 VALUES ($1,$2,$3,gen_random_uuid(),4,'fixed','Resolved'),($1,$4,$3,gen_random_uuid(),3,NULL,NULL)`, tenant, id(1), agent.ID, id(7))
	exec(`INSERT INTO v2_history.review_facts(tenant_id,task_id,leg_id,segment_id,evaluator_id,card_id,revision,recorded_at,submitted_at,score)
 SELECT $1,$2,$2,md5(segment)::uuid,md5(evaluator)::uuid,$2,rev,$3,
 CASE WHEN score IS NOT NULL THEN $3::timestamptz + interval '1 minute' END,score
 FROM (VALUES ('a','one',1,80),('a','two',1,100),('b','three',1,10),('b','three',2,NULL)) r(segment,evaluator,rev,score)`, tenant, id(1), base)
	// 201 tied admissions and one earlier intake without a projected task.
	exec(`INSERT INTO v2_routing.interactions(tenant_id,id,queue_id,external_id,subject,state,enqueued_at)
 SELECT $1,md5('page'||n)::uuid,$2,'chat:page-'||n,'private fixture','abandoned',$3 FROM generate_series(1,201) n`, tenant, other, base)
	exec(`INSERT INTO v2_history.events(tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
 SELECT $1,gen_random_uuid(),md5('page'||n)::uuid,rev,CASE rev WHEN 0 THEN 'task.received' ELSE 'interaction.enqueued' END,
 $2::timestamptz - (1-rev)*interval '1 minute',decode(repeat('00',32),'hex'),20000+n*2+rev
 FROM generate_series(1,202)n CROSS JOIN generate_series(0,1)rev WHERE n<=201 OR rev=0`, tenant, base)
	// Cross-tenant and guessed-stage probes run as a restricted reader.
	tx, err := f.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	coreCheck(t, err)
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, "SET LOCAL ROLE v2_ops_reporting")
	coreCheck(t, err)
	for _, sample := range []struct {
		scope, stage string
		rev, want    int
	}{
		{tenant, picked, 3, 1}, {f.other, picked, 3, 0}, {tenant, bridged, 3, 0}, {tenant, picked, 1, 0}, {tenant, done, 9, 0},
	} {
		_, err = tx.ExecContext(ctx, "SELECT set_config('app.current_tenant',$1,true)", sample.scope)
		coreCheck(t, err)
		var count int
		coreCheck(t, tx.QueryRowContext(ctx, "SELECT count(*) FROM v2_routing.report_task_v1($1,$2,$3)", id(1), sample.rev, sample.stage).Scan(&count))
		if count != sample.want {
			t.Fatal("metadata crossed tenant, stage or revision")
		}
	}
	coreCheck(t, tx.Rollback())
	const dates = "from=2026-11-01&to=2026-11-02&zone=America%2FToronto"
	const analysis = "reporting/analysis?" + dates + "&view="
	const records = "reporting/records?" + dates + "&view="
	const directory = "reporting/records?view=people&search="
	const mine = "agent/history?" + dates
	wait := "supervisor/work?queueId=" + team
	load := "supervisor/work?agentId=" + agent.ID
	for _, path := range []string{analysis + "agents", records + "receipts", directory + "Avery", mine, wait, load} {
		call(admin, path, "", 403, nil)
		call("", path, "", 401, nil)
	}
	for _, path := range []string{analysis + "reviews&view=queues", records + "visits&cursor=wrong", records + "receipts&tenantId=" + tenant} {
		call(analyst, path, "", 422, nil)
	}
	for _, path := range []string{records + "visits", records + "receipts", analysis + "agents"} {
		var empty struct{ Rows []json.RawMessage }
		call(foreign, path, "", 200, &empty)
		if len(empty.Rows) > 0 {
			t.Fatal("foreign reporting data")
		}
	}
	for cookie, path := range map[string]string{supervisor: wait, member: mine, analyst: analysis + "agents"} {
		req := coreQARequest(f.base, cookie, path, "")
		req.Header.Set("X-Report-Tenant", tenant)
		req.Header.Set("X-Report-User", peer.ID)
		coreQAResponse(t, f.client, req, 401, nil)
	}
	call(member, mine+"&agentId="+peer.ID, "", 422, nil)
	call(supervisor, wait+"&agentId="+agent.ID, "", 422, nil)
	call(supervisor, "supervisor/work?queueId="+other, "", 404, nil)
	// O2, REP-2. Reserve the original ID after the pickup. Only the
	// disposable issuer can manufacture aliases without a profile edit.
	exec(`INSERT INTO v2_identity.login_aliases(tenant_id,user_id,login_id,is_current)
	 VALUES ($1,$2,'bfewster',false),($1,$2,'brfewster',true)`, tenant, agent.ID)
	var private operations.ReportPeople
	call(foreign, directory+"bfewster", "", 200, &private)
	if len(private.Rows) != 0 {
		t.Fatal("foreign tenant agent lookup")
	}
	for _, bad := range []string{directory + "Avery&queueId=" + other, records + "receipts&where=%5B%5B%5D%5D", records + "pickups&search=Avery"} {
		call(analyst, bad, "", 422, nil)
	}
	where := func(pattern string, args ...any) string {
		body, err := json.Marshal(json.RawMessage(fmt.Sprintf(pattern, args...)))
		coreCheck(t, err)
		return "&where=" + url.QueryEscape(string(body))
	}
	for _, invalid := range []string{
		`{"all":[{"field":"channel","op":"=","value":"voice"},{"any":[]}]}`,
		`{"all":[{"field":"channel","op":"=","value":"voice"}],"any":null}`,
		`{"any":[{"field":"channel","op":"=","value":"voice"},{"all":[{"field":"tenantId","op":"=","value":"other"}]}]}`,
	} {
		call(analyst, records+"visits"+where("%s", invalid), "", 422, nil)
	}
	// The only match comes *after* the first 200 tied queue entries.
	var late operations.RecordPage
	var tail string
	coreCheck(t, f.db.QueryRowContext(ctx, `SELECT min(md5('page'||n))::uuid::text FROM generate_series(1,201)n`).Scan(&tail))
	call(analyst, records+"visits"+where(`[[{"field":"queueId","op":"=","value":"%s"},{"field":"taskId","op":"=","value":"%s"}]]`, other, tail), "", 200, &late)
	if len(late.Rows) != 1 || late.NextCursor != "" {
		t.Fatal("criteria were applied after the page limit")
	}
	for _, view := range []string{"visits", "receipts"} {
		var one, two operations.RecordPage
		path := records + view
		if view == "visits" {
			path += "&queueId=" + other + where(`{"any":[{"field":"channel","op":"=","value":"voice"},
			 {"all":[{"field":"date","op":"<=","value":"2026-11-01T01:31:00-04:00"},{"field":"queueId","op":"=","value":"%s"}]}]}`, other)
		} else {
			path += where(`[[{"field":"date","op":"<=","value":"2026-11-01T01:31:00-04:00"}]]`)
		}
		call(analyst, path, "", 200, &one)
		cursor := "&cursor=" + url.QueryEscape(one.NextCursor)
		call(analyst, path+cursor, "", 200, &two)
		if len(one.Rows) != 200 || len(two.Rows) != 2 || two.NextCursor != "" {
			t.Fatalf("wrong %s lookahead %d/%d", view, len(one.Rows), len(two.Rows))
		}
		seen := map[string]bool{}
		for _, row := range append(one.Rows, two.Rows...) {
			if seen[row.TaskID] {
				t.Fatal("repeated task across page boundary")
			}
			seen[row.TaskID] = true
		}
		call(analyst, path+cursor+"&taskId="+id(1), "", 422, nil)
		call(analyst, records+view+cursor, "", 422, nil)
	}
	exec(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,assigned_agent_id,offer_expires_at,enqueued_at)
 VALUES ($1,$2,'chat:current','private fixture','active',$3,NULL,now()),
 ($1,$2,'chat:offered','private fixture','offered',$4,now()+interval '1 hour',now()),
 ($1,$2,'chat:waiting','private fixture','pending',NULL,NULL,now()-interval '30 seconds')`, tenant, team, agent.ID, peer.ID)

	for round := 0; round < 2; round++ {
		if round == 1 {
			replace("reporting")
			replace("live-supervision")
			call = func(cookie, path, body string, status int, result any) http.Header {
				t.Helper()
				// Send the same signed session to the replacement tenant gateway.
				return coreQAResponse(t, replacement, coreQARequest(origin, cookie, path, body), status, result)
			}
			// New work after replacement, with a new intake record and no completion receipt.
			task(8, team, "completed", agent.ID, base, entry, picked, wrap, done)
			exec(`INSERT INTO v2_history.events(tenant_id,event_id,interaction_id,revision,kind,occurred_at,digest,stream_sequence)
     VALUES ($1,gen_random_uuid(),$2,0,'task.received',$3,decode(repeat('00',32),'hex'),40001)`, tenant, id(8), base)
			exec(`UPDATE v2_routing.interactions SET state='wrap_up' WHERE tenant_id=$1 AND external_id='chat:current'`, tenant)
			exec(`UPDATE v2_routing.interactions SET offer_expires_at=now()-interval '1 second' WHERE tenant_id=$1 AND external_id='chat:offered'`, tenant)
		}
		check := func(ok bool, feature string) {
			t.Helper()
			if !ok {
				t.Fatalf("round %d: %s", round+1, feature)
			}
		}
		read := func(view string, rows any) {
			t.Helper()
			var page struct {
				Rows           json.RawMessage
				Truncated      bool
				From, To, AsOf time.Time
				Zone           string
			}
			call(analyst, analysis+view+"&queueId="+team, "", 200, &page)
			check(!page.Truncated && page.To.Sub(page.From) == 25*time.Hour && page.Zone == "America/Toronto" && !page.AsOf.IsZero(), "analysis dates or freshness")
			coreCheck(t, json.Unmarshal(page.Rows, rows))
		}
		var queues []operations.QueueActivity
		read("queues&interval=hour", &queues)
		check(len(queues) == 2 && queues[0].Start.Sub(queues[1].Start) == time.Hour && queues[1].Visits == int64(5+round) &&
			queues[1].WrapUp.Measured == int64(1+round) && queues[1].Handling.Measured == int64(3+round), "queue demand or durations")
		var people []operations.AgentActivity
		read("agents", &people)
		check(len(people) == 1 && people[0].AgentID == agent.ID && people[0].Agent == "Avery" && people[0].Pickups == int64(4+round) &&
			people[0].Transferred == 2, "agent attribution")
		read("agents&agent=VER&channel=voice", &people)
		check(len(people) == 1 && people[0].Pickups == 2 && people[0].AgentID == agent.ID, "agent and channel filters")
		read("agents&agent=Jordan", &people)
		check(len(people) == 0, "offered agent was credited for pickup")
		for _, login := range []string{"bfewster", "brfewster"} {
			var lookup operations.ReportPeople
			call(analyst, directory+login, "", 200, &lookup)
			check(len(lookup.Rows) == 1 && lookup.Rows[0].ID == agent.ID && lookup.Rows[0].Login == "brfewster" && lookup.Rows[0].Former == (login == "bfewster"), "former and current agent selector")
			var hits operations.RecordPage
			path := records + "visits" + where(`[[
			 {"field":"date","op":">","value":"2026-11-01T01:29:59-04:00"},
			 {"field":"queueId","op":"=","value":"%s"},
			 {"field":"login","op":"=","value":"%s"},
			 {"field":"channel","op":"=","value":"chat"},
			 {"field":"waitSeconds","op":">=","value":"20"},
			 {"field":"disposition","op":"=","value":"resolved"}
			],[
			 {"field":"date","op":"=","value":"2026-11-01T01:30:00-05:00"},
			 {"field":"outcome","op":"=","value":"completed"}
			]]`, team, login)
			call(analyst, path, "", 200, &hits)
			check(len(hits.Rows) == 2 && hits.Rows[0].TaskID == id(7) && hits.Rows[1].TaskID == id(1) &&
				hits.Rows[1].AgentID == agent.ID && hits.Rows[1].Login == "brfewster", "grouped search and historical login")
		}
		var byPickup operations.RecordPage
		call(analyst, records+"pickups"+where(`[[{"field":"agentId","op":"=","value":"%s"},{"field":"date","op":"=","value":"2026-11-01T05:30:20Z"}]]`, agent.ID), "", 200, &byPickup)
		check(len(byPickup.Rows) == 1 && byPickup.Rows[0].TaskID == id(1) && byPickup.Rows[0].At.Equal(base.Add(20*time.Second)), "pickup drilldown")
		t.Logf("O2 round %d passed grouped interaction, historical ID, duration, queue, receipt and agent filters", round+1)
		// REP-2. The same four leaves with different parentheses. Visits 3
		// and 5 are voice at the cutoff, 4 is voice in another queue, and
		// only 7 is later, in Support and assigned to Avery.
		const dateClause = `{"field":"date","op":">","value":"2026-11-01T01:30:00-04:00"}`
		const queueClause = `{"field":"queueId","op":"=","value":"%s"}`
		const agentClause = `{"field":"agentId","op":"=","value":"%s"}`
		const voiceClause = `{"field":"channel","op":"=","value":"voice"}`
		wide := where(`{"any":[{"all":[`+dateClause+","+queueClause+","+agentClause+`]},`+voiceClause+`]}`, team, agent.ID)
		narrow := where(`{"all":[`+dateClause+","+queueClause+`,{"any":[`+agentClause+","+voiceClause+`]}]}`, team, agent.ID)
		assertVisits := func(cookie, path string, expect ...int) {
			t.Helper()
			var page operations.RecordPage
			call(cookie, path, "", 200, &page)
			check(len(page.Rows) == len(expect) && page.NextCursor == "", "nested group count")
			for i, n := range expect {
				check(page.Rows[i].TaskID == id(n), "nested group member")
			}
		}
		assertVisits(analyst, records+"visits"+wide, 7, 4, 5, 3)
		assertVisits(analyst, records+"visits"+narrow, 7)
		assertVisits(analyst, records+"visits&queueId="+team+wide, 7, 5, 3)
		assertVisits(analyst, "reporting/records?from=2026-11-02&to=2026-11-03&zone=America%2FToronto&view=visits"+wide)
		assertVisits(foreign, records+"visits"+wide)
		call(supervisor, records+"visits"+wide, "", 403, nil)
		t.Logf("O3 round %d passed nested AND/OR grouping, paging, queue, period, role and tenant boundaries", round+1)
		var lost []operations.Abandonment
		read("abandonment", &lost)
		check(len(lost) == 1 && lost[0].Abandoned == 2 && lost[0].LossWait.Measured == 1 && *lost[0].LossWait.AverageSeconds == 10 &&
			lost[0].AbandonedPercent != nil && *lost[0].AbandonedPercent == 200/float64(6+round), "loss denominator or reversed timestamp")
		var flow []operations.TransferFlow
		read("transfers", &flow)
		check(len(flow) == 2 && flow[0].DestinationID == other && flow[0].Completed == 1 && flow[0].Wait.Measured == 1 &&
			flow[1].DestinationID == "" && flow[1].Unresolved == 1, "paired and unmatched transfers")
		var scores []operations.ReviewActivity
		read("reviews", &scores)
		check(len(scores) == 1 && scores[0].Segments == 2 && scores[0].Covered == 1 && scores[0].Submitted == 2 &&
			scores[0].Average != nil && *scores[0].Average == 90 && scores[0].CoveragePercent != nil && *scores[0].CoveragePercent == 50, "current review coverage and scores")
		var mix []operations.DispositionMix
		read("dispositions", &mix)
		check(len(mix) == 2+round && mix[0].Disposition == "Resolved" && mix[0].Receipt && mix[1+round].Receipt && mix[1+round].Disposition == "" &&
			(round == 0 || !mix[1].Receipt), "historical label, no disposition and missing receipt")
		var visits, receipts operations.RecordPage
		call(analyst, records+"visits&queueId="+team+"&outcome=completed", "", 200, &visits)
		check(len(visits.Rows) == 2+round && visits.Rows[0].Agent == "Avery", "visit search")
		call(analyst, records+"receipts&admission=unconfirmed", "", 200, &receipts)
		check(len(receipts.Rows) == 1 && receipts.Rows[0].Queue == "" && receipts.Rows[0].AdmittedAt == nil, "unadmitted receipt")
		if round == 1 {
			var fresh operations.RecordPage
			call(analyst, records+"receipts&taskId="+id(8), "", 200, &fresh)
			check(len(fresh.Rows) == 1 && fresh.Rows[0].AdmittedAt != nil, "new receipt")
		}
		var live, occupied operations.LiveWork
		call(supervisor, wait, "", 200, &live)
		check(live.Total == 2 && live.Rows[0].State == "pending" && live.Rows[1].State == []string{"offered", "pending"}[round] &&
			(live.Rows[1].OfferExpiresAt == nil) == (round == 1) && (live.Rows[1].Agent == "") == (round == 1), "oldest waiting, expired offer or hidden assignee")
		call(supervisor, load, "", 200, &occupied)
		check(occupied.Total == 1 && occupied.Rows[0].State == []string{"active", "wrap_up"}[round], "scoped assignment")
		var own, filtered, hidden routing.HandledPage
		call(member, mine, "", 200, &own)
		check(len(own.Rows) == 4+round, "own pickup membership")
		call(member, mine+"&queue=SUPP&channel=chat&disposition=solv", "", 200, &filtered)
		check(len(filtered.Rows) == 1 && filtered.Rows[0].TaskID == id(1) && filtered.Rows[0].EndedAt != nil, "handled work filters")
		call(member, mine+"&taskId="+id(4), "", 200, &hidden)
		check(len(hidden.Rows) == 0, "adjacent agent leg disclosed")
		t.Logf("O1 round %d passed all 11 signed workspace outcomes", round+1)
	}
	call = f.call
	testWorkRevocation(t, f, supervisor, wait, "v2_ops_supervisor", 404, func() {
		exec("DELETE FROM v2_operations.supervisor_queues WHERE tenant_id=$1 AND supervisor_id=$2", tenant, boss.ID)
	})
	call(supervisor, load, "", 404, nil)
	grant()
	call(supervisor, wait, "", 200, nil)
	testWorkRevocation(t, f, analyst, analysis+"agents", "v2_ops_reporting", 401, func() {
		call(analyst, "logout", "{}", 200, nil)
	})
	call(member, "logout", "{}", 200, nil)
	call(member, mine, "", 401, nil)
	t.Log("REP-2 ACD-26 viewer, tenant, role, scope revocation, cursor and recovery checks passed")
}

// Hold the actual work query after the initial scope check, revoke access,
// then release it. An old repeatable-read snapshot must not leave the service.
func testWorkRevocation(t *testing.T, f coreFixture, cookie, path, reader string, want int, revoke func()) {
	ctx := t.Context()
	lock, err := f.db.BeginTx(ctx, nil)
	coreCheck(t, err)
	defer lock.Rollback()
	var pid int
	coreCheck(t, lock.QueryRowContext(ctx, "SELECT pg_backend_pid()").Scan(&pid))
	_, err = lock.ExecContext(ctx, "LOCK TABLE v2_routing.interactions IN ACCESS EXCLUSIVE MODE")
	coreCheck(t, err)
	result := make(chan int, 1)
	go func() {
		res, err := f.client.Do(coreQARequest(f.base, cookie, path, ""))
		if err != nil {
			result <- 0
			return
		}
		res.Body.Close()
		result <- res.StatusCode
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		var waiting bool
		coreCheck(t, f.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity
    WHERE usename=$2 AND $1=ANY(pg_blocking_pids(pid)))`, pid, reader).Scan(&waiting))
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s read did not reach lock", reader)
		}
		time.Sleep(10 * time.Millisecond)
	}
	revoke()
	coreCheck(t, lock.Rollback())
	if status := <-result; status != want {
		t.Fatalf("revoked mid-refresh: %d", status)
	}
}
