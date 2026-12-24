//go:build connectorlab && workbench

package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	alerts "projectpoutinev2/internal/callbacknotification"
	"projectpoutinev2/internal/identity"

	"projectpoutinev2/internal/routing"
	"projectpoutinev2/internal/workflow"
)

const cbDSN = "host=/var/run/postgresql dbname=ppv2_lab user=postgres sslmode=disable"

var cbInvalid = errors.New("callback unavailable")

// Only the isolated lab has a synthetic station. It never places a call.
func benchCallbackWorker(ctx context.Context, c labConfig) {
	db, e := sql.Open("pgx", cbDSN)
	if e != nil {
		return
	}
	defer db.Close()
	worker := alerts.Worker{DB: db, Position: routing.QueuePositionTx}
	tenant := c.Tenants[0].ID
	tick := time.NewTicker(time.Second)
	ready := false
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		_, err := routing.InTenant(ctx, db, tenant, func(tx *sql.Tx) (int64, error) {
			if !ready {
				if _, e := tx.ExecContext(ctx, benchJournal); e != nil {
					return 0, e
				}
			}
			if _, e := tx.ExecContext(ctx, benchResume, tenant); e != nil {
				return 0, e
			}
			if _, e := tx.ExecContext(ctx, "SET LOCAL ROLE v2_routing"); e != nil {
				return 0, e
			}
			return routing.AdmitDueBookings(ctx, tx, tenant)
		})
		if err == nil {
			ready = true
			_, _ = worker.Sweep(ctx, tenant, 16)
		}
	}
}

type cbWriter struct {
	ctx context.Context
	tx  *sql.Tx
	err error
}

func (w *cbWriter) exec(q string, a ...any) {
	if w.err == nil {
		_, w.err = w.tx.ExecContext(w.ctx, q, a...)
	}
}
func (w *cbWriter) id(q string, a ...any) string {
	var id string
	if w.err == nil {
		w.err = w.tx.QueryRowContext(w.ctx, q, a...).Scan(&id)
	}
	return id
}

func (w *cbWriter) publish(tenant, author, name, channel, role string, raw []byte) string {
	flow := w.id(`INSERT INTO v2_workflow.workflows(tenant_id,name,channel,role,head,active) VALUES($1,$2,$3,$4,1,1) RETURNING id`, tenant, name, channel, role)
	w.exec(`INSERT INTO v2_workflow.revisions(tenant_id,workflow_id,number,digest,snapshot,author_id) VALUES($1,$2,1,encode(sha256($3::bytea),'hex'),$3,$4)`, tenant, flow, raw, author)
	w.exec(`INSERT INTO v2_workflow.publications(tenant_id,workflow_id,number,previous,author_id) VALUES($1,$2,1,0,$3)`, tenant, flow, author)
	return flow
}

func (w *cbWriter) setup(tenant, author, a string) {
	q := w.id("INSERT INTO v2_routing.queues(tenant_id,name) VALUES($1,'Workbench callbacks') RETURNING id", tenant)
	// Keep station eligibility independent of real Agent Next and its shared capacity.

	w.exec("INSERT INTO v2_routing.queue_members(tenant_id,queue_id,agent_id) VALUES($1,$2,$3)", tenant, q, a)
	w.exec("INSERT INTO v2_routing.agent_state(tenant_id,agent_id,available) VALUES($1,$2,true)", tenant, a)
	w.exec(`INSERT INTO v2_identity.sessions(tenant_id,user_id,token_hash,expires_at) VALUES($1,$2,sha256(uuid_send(gen_random_uuid())),now()+interval '1 day')`, tenant, a)
	b := w.id(`INSERT INTO v2_voice.bindings(tenant_id,queue_id,generation,enabled,media_enabled,browser_enabled,local_callback_offers) VALUES($1,$2,gen_random_uuid(),true,true,true,true) RETURNING generation`, tenant, q)
	raw := []byte(fmt.Sprintf(`{"revision":"callback","channel":"voice","role":"standard","nodes":[{"id":"start","kind":"start","exits":{"next":"confirm"}},{"id":"confirm","kind":"menu","config":{"digit":"1"},"exits":{"digit:1":"callback","noInput":"fallback","error":"fallback"}},{"id":"callback","kind":"callback","config":{"queueId":"%s","callAtVariable":"bookTime"},"exits":{"failure":"fallback"}},{"id":"fallback","kind":"enqueue","config":{"queueId":"%s"}}]}`, q, q))
	flow := w.publish(tenant, author, "Workbench booking", "voice", "standard", raw)
	w.exec(`INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled) VALUES($1,$2,$3,$4,1,encode(sha256($5::bytea),'hex'),$5,true,true)`, tenant, b, q, flow, raw)
	w.exec(`INSERT INTO v2_voice.observations(tenant_id,binding,queue_id,id,opened_at) VALUES($1,$2,$3,gen_random_uuid(),clock_timestamp()-interval '1 minute')`, tenant, b, q)
	schedule := w.id("INSERT INTO v2_workflow.alert_hours VALUES($1,gen_random_uuid(),1,now()-interval '1 hour',now()+interval '1 day',true) RETURNING id", tenant)
	alert := []byte(fmt.Sprintf(`{"revision":"r1","channel":"digital","role":"callbackAlert","nodes":[{"id":"a","kind":"start","config":{"scheduleId":"%s"},"exits":{"next":"b"}},{"id":"b","kind":"setVariable","config":{"variable":"alerted","value":true},"exits":{"next":"c"}},{"id":"c","kind":"disconnect"}]}`, schedule))
	notify := w.publish(tenant, author, "Workbench waiting notification", "digital", "callbackAlert", alert)
	w.exec(`INSERT INTO v2_workflow.alert_rules(tenant_id,binding,trigger_kind,threshold,workflow_id,revision,schedule_id,schedule_revision,enabled) VALUES($1,$2,'position',1000,$3,1,$4,1,true)`, tenant, b, notify, schedule)
}

func cbUUID(tenant, id string) string {
	b := sha256.Sum256([]byte(tenant + "/booking/" + id))
	return fmt.Sprintf("%x-%x-4%03x-8%03x-%x", b[:4], b[4:6], int(b[6])<<4|int(b[7]&15), int(b[8])<<4|int(b[9]&15), b[10:16])
}

func (w *cbWriter) book(t labTenant, author, id string, delay int) error {
	w.exec(benchJournal)
	if w.err != nil {
		return w.err
	}
	tenant := t.ID
	var exists bool
	if err := w.tx.QueryRowContext(w.ctx, "SELECT EXISTS(SELECT FROM v2_voice.bindings WHERE tenant_id=$1 AND enabled)", tenant).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		w.setup(tenant, author, t.Station)
		if w.err != nil {
			return w.err
		}
	}
	var binding, q, obs, digest string
	var raw []byte
	var now time.Time
	err := w.tx.QueryRowContext(w.ctx, `SELECT b.generation,b.queue_id,o.id,f.snapshot,f.digest,clock_timestamp() FROM v2_voice.bindings b JOIN v2_voice.observations o ON o.tenant_id=b.tenant_id AND o.binding=b.generation AND o.retired_at IS NULL JOIN v2_voice.workflow_bindings f ON f.binding=b.generation JOIN v2_routing.queues q ON q.tenant_id=b.tenant_id AND q.id=b.queue_id WHERE b.tenant_id=$1 AND b.enabled AND q.name='Workbench callbacks'`, tenant).Scan(&binding, &q, &obs, &raw, &digest, &now)
	if err != nil {
		return err
	}
	var previous int
	err = w.tx.QueryRowContext(w.ctx, `SELECT extract(epoch from (booked_for-confirmed_at))::int FROM v2_voice.callback_requests WHERE tenant_id=$1 AND id=$2`, tenant, id).Scan(&previous)
	if err == nil {
		if previous != delay {
			return cbInvalid
		}
		return nil
	}
	if err != sql.ErrNoRows {
		return err
	}
	var graph workflow.Graph
	if json.Unmarshal(raw, &graph) != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != digest {
		return cbInvalid
	}
	pin, err := workflow.Digest(graph)
	if err != nil {
		return err
	}
	due := now.UTC().Add(time.Duration(delay) * time.Second)
	value, _ := json.Marshal(due.Format(time.RFC3339Nano))
	plan := workflow.PlanBookedVoice(w.ctx, workflow.PreviewInput{Graph: graph, ExpectedDigest: pin, VoiceEffects: true, VoiceOutcomes: map[string]workflow.VoiceOutcome{"confirm": workflow.VoiceChosen}, Variables: map[string]json.RawMessage{"bookTime": value}}, workflow.CallbackBookingPreviewPolicy{Now: now})
	if plan.CallbackBookedFor == nil || plan.CallbackQueueID != q || !plan.CallbackBookedFor.Equal(due) {
		return cbInvalid
	}
	w.exec(`UPDATE v2_identity.sessions SET expires_at=now()+interval '1 day' WHERE tenant_id=$1 AND user_id IN (SELECT agent_id FROM v2_routing.queue_members WHERE tenant_id=$1 AND queue_id=$2)`, tenant, q)
	call := w.id(`INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg) VALUES($1,$2,$3,gen_random_uuid(),$4,'parked',now()+interval '5 min',gen_random_uuid(),gen_random_uuid()) RETURNING id`, tenant, binding, q, obs)
	source := w.id(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,enqueued_at,voice_deadline) VALUES($1,$2,$3,'Local voice call','callback_converted',now(),now()+interval '5 min') RETURNING id`, tenant, q, "voice:"+call)
	task := w.id(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,state,work_kind,callback_source_id,enqueued_at) VALUES($1,$2,$3,'Local queue callback','callback_waiting','callback',$4,now()) RETURNING id`, tenant, q, "callback:"+id, source)
	w.exec(`UPDATE v2_voice.calls SET state='closed', closed_at=clock_timestamp(), outcome='caller_hangup', switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup' WHERE tenant_id=$1 AND id=$2`, tenant, call)
	w.exec(`INSERT INTO v2_voice.callback_requests(tenant_id,id,call_id,binding,queue_id,source_task,callback_task,recipient_kind,confirmed_at,inbound_ended_at,booked_for) VALUES($1,$2,$3,$4,$5,$6,$7,'local_fixture',$8,clock_timestamp(),$9)`, tenant, id, call, binding, q, source, task, now, due)
	vars, _ := json.Marshal(plan.CallbackVariables)
	w.exec(`INSERT INTO v2_workflow.callback_variables(tenant_id,task_id,variables) VALUES($1,$2,$3)`, tenant, task, string(vars))
	return w.err
}

func benchCallback(app *application, r *http.Request, s identity.Session, t labTenant, args []string) (any, error) {
	if len(args) < 2 || s.TenantID != t.ID || t.Slug != "alpha" {
		return nil, cbInvalid
	}
	action, id := args[0], cbUUID(t.ID, args[1])
	if action == "position" || action == "next" || benchStationAction(action) {
		if s.Role != "agent" || s.UserID != t.Station {
			return nil, cbInvalid
		}
	} else if s.Role != "admin" {
		return nil, cbInvalid
	}
	ctx := r.Context()
	db, e := sql.Open("pgx", cbDSN)
	if e != nil {
		return nil, e
	}
	defer db.Close()
	if benchStationAction(action) {
		if len(args) != 3 {
			return nil, cbInvalid
		}
		revision, err := strconv.ParseInt(args[2], 10, 64)
		if err != nil || revision < 1 {
			return nil, cbInvalid
		}
		return benchTransition(ctx, db, t, id, action, revision)
	}
	if action == "book" && len(args) == 3 {
		delay, e := strconv.Atoi(args[2])
		if e != nil || delay < 1 || delay > 43200 {
			return nil, cbInvalid
		}
		_, e = routing.InTenant(ctx, db, t.ID, func(tx *sql.Tx) (bool, error) {
			w := cbWriter{ctx: ctx, tx: tx}
			return true, w.book(t, s.UserID, id, delay)
		})
		if e != nil {
			return nil, e
		}
	} else if len(args) != 2 {
		return nil, cbInvalid
	} else if action == "hours" && (args[1] == "open" || args[1] == "closed") {
		open := args[1] == "open"
		res, e := db.ExecContext(ctx, `UPDATE v2_workflow.alert_hours h SET enabled=$2,opens=now()-interval '1 hour',closes=now()+interval '1 day' FROM v2_workflow.alert_rules r WHERE h.tenant_id=$1 AND h.tenant_id=r.tenant_id AND h.id=r.schedule_id AND h.revision=r.schedule_revision`, t.ID, open)
		if e != nil {
			return nil, e
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return nil, cbInvalid
		}
		return map[string]any{"open": open}, nil
	} else if action != "status" && action != "position" && action != "cancel" && action != "next" {
		return nil, cbInvalid
	}
	var q, task string
	var due time.Time
	var admitted, cancelled *time.Time
	var alerts, completed int
	var notified bool
	e = db.QueryRowContext(ctx, `SELECT queue_id,callback_task,booked_for,booking_admitted_at,booking_cancelled_at,
(SELECT count(*) FROM v2_workflow.alert_fires WHERE tenant_id=q.tenant_id AND task_id=q.callback_task),
(SELECT count(completed_at) FROM v2_workflow.alert_fires WHERE tenant_id=q.tenant_id AND task_id=q.callback_task),
EXISTS(SELECT FROM v2_workflow.callback_variables WHERE tenant_id=q.tenant_id AND task_id=q.callback_task AND variables->>'alerted'='true')
FROM v2_voice.callback_requests q WHERE tenant_id=$1 AND id=$2`, t.ID, id).Scan(&q, &task, &due, &admitted, &cancelled, &alerts, &completed, &notified)
	if e != nil {
		return nil, e
	}
	if action == "cancel" {
		ok, e := app.router.CancelBooking(ctx, t.ID, q, id)
		return map[string]bool{"cancelled": ok}, e
	}
	if action == "position" {
		return cbPosition(ctx, app, db, t, q, task, sha256.Sum256([]byte(tokenFrom(r))))
	}
	if action == "next" {
		if admitted == nil || cancelled != nil {
			return nil, cbInvalid
		}
		if _, err := app.router.SetAvailable(ctx, t.ID, t.Station, true); err != nil {
			return nil, err
		}
		snap, err := app.router.Next(ctx, t.ID, t.Station)
		if err != nil {
			return nil, err
		}
		if snap.CallbackOffer == nil || snap.CallbackOffer.ID != task {
			return nil, cbInvalid
		}
		return snap.CallbackOffer, nil
	}
	life, err := benchLife(ctx, db, t.ID, task)
	if err != nil {
		return nil, err
	}
	return map[string]any{"task": task, "due": due, "admitted": admitted, "cancelled": cancelled, "alerts": alerts, "completed": completed, "notified": notified, "delivery": life}, nil
}

// The simulation keeps a second caller parked briefly so the operator can
// compare the caller-facing and authenticated queue projections.
func cbPosition(ctx context.Context, app *application, db *sql.DB, t labTenant, q, task string, session [32]byte) (any, error) {
	booking, err := app.router.AgentPosition(ctx, t.ID, t.Station, task, session)
	if err != nil {
		return nil, err
	}
	var leg routing.PositionLeg
	var parked string
	_, err = routing.InTenant(ctx, db, t.ID, func(tx *sql.Tx) (bool, error) {
		w := cbWriter{ctx: ctx, tx: tx}
		e := tx.QueryRowContext(ctx, `SELECT binding,observation,core_uuid,caller_leg,interaction_id FROM v2_voice.calls WHERE tenant_id=$1 AND queue_id=$2 AND state='parked' AND deadline>clock_timestamp()+interval '3 seconds' LIMIT 1`, t.ID, q).Scan(&leg.Binding, &leg.Observation, &leg.Core, &leg.Leg, &parked)
		if e == nil {
			return true, nil
		}
		if e != sql.ErrNoRows {
			return false, e
		}
		var call string
		e = tx.QueryRowContext(ctx, `INSERT INTO v2_voice.calls(tenant_id,binding,queue_id,id,observation,state,deadline,core_uuid,caller_leg)
SELECT tenant_id,binding,queue_id,gen_random_uuid(),id,'parked',now()+interval '30 seconds',gen_random_uuid(),gen_random_uuid() FROM v2_voice.observations WHERE tenant_id=$1 AND queue_id=$2 AND retired_at IS NULL RETURNING binding,observation,core_uuid,caller_leg,id`, t.ID, q).Scan(&leg.Binding, &leg.Observation, &leg.Core, &leg.Leg, &call)
		if e != nil {
			return false, e
		}
		parked = w.id(`INSERT INTO v2_routing.interactions(tenant_id,queue_id,external_id,subject,voice_deadline) SELECT tenant_id,queue_id,'voice:'||id::text,'Local voice call',deadline FROM v2_voice.calls WHERE tenant_id=$1 AND id=$2 RETURNING id`, t.ID, call)
		w.exec("UPDATE v2_voice.calls SET interaction_id=$3 WHERE tenant_id=$1 AND id=$2", t.ID, call, parked)
		return true, w.err
	})
	if err != nil {
		return nil, err
	}
	ivr, err := app.router.IVRPosition(ctx, leg)
	if err != nil {
		return nil, err
	}
	agent, e := app.router.AgentPosition(ctx, t.ID, t.Station, parked, session)
	if e != nil {
		return nil, e
	}
	_, err = routing.InTenant(ctx, db, t.ID, func(tx *sql.Tx) (bool, error) {
		w := cbWriter{ctx: ctx, tx: tx}
		w.exec("UPDATE v2_routing.interactions SET state='abandoned',revision=revision+1 WHERE tenant_id=$1 AND id=$2 AND state='pending'", t.ID, parked)
		w.exec("UPDATE v2_voice.calls SET state='closed',closed_at=clock_timestamp(),outcome='caller_hangup',switched_end_at=clock_timestamp(),switched_end_reason='caller_hangup' WHERE tenant_id=$1 AND interaction_id=$2 AND state='parked'", t.ID, parked)
		return true, w.err
	})
	return map[string]any{"ivr": ivr, "agent": agent, "booking": booking}, err
}
