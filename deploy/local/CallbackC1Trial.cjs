"use strict";
// One synthetic tenant, two 7003 calls. No capability to reserve a station.
const assert=require("node:assert/strict"),fs=require("node:fs"),path=require("node:path");
const {randomUUID}=require("node:crypto");
const C=require("./Release-CallbackC1.cjs"),V=require("./Release-VoiceU1.cjs");
const {build,invoke}=require("./CallbackC1Position.cjs");
const {sql,k,hash,guard,cache}=require("./Release-State.cjs");
const wait=ms=>Atomics.wait(new Int32Array(new SharedArrayBuffer(4)),0,0,ms);
const digest=v=>hash(JSON.stringify(v));
const name="voice-switch",id="4a0a8333-d8c8-4ca5-8475-36fb6679e559";
const get=()=>JSON.parse(k(["get","deploy",name,"-o","json"]));
const db=q=>k(["exec","-i","postgres-0","--","psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],q);
function temporary(base,binding){
 const t=structuredClone(base);
 const o=t.spec.containers[1];assert.equal(o.name,"voice-observer");
 for(const [key,value] of [["VOICE_BINDING_GENERATION",binding],["VOICE_MEDIA_ENABLED","true"]]){
   const setting=o.env.find(x=>x.name===key);assert.equal(setting.valueFrom.configMapKeyRef.name,"voice-route-config");
   delete setting.valueFrom;setting.value=value;
 }
 return t;
}
function change(from,to,dry=false){
 const d=get();assert.equal(d.metadata.uid,id);assert.equal(digest(d.spec.template),digest(from));
 const ops=["uid","resourceVersion"].map(key=>({op:"test",path:"/metadata/"+key,value:d.metadata[key]}));
 ops.push({op:"replace",path:"/spec/template/spec/containers/1/env",value:to.spec.containers[1].env});
 const r=JSON.parse(k(["patch","deploy",name,"--type=json","-p",JSON.stringify(ops),"-o","json",...(dry?["--dry-run=server"]:[])]));
 assert.equal(digest(r.spec.template),digest(to));
}
function status(p){return JSON.parse(k(["exec",p.metadata.name,"-c","voice-observer","--","/opt/freeswitch/bin/voicewatch","delivery-status"]))}
function until(fn,n=35){
 for(let i=0;i<n;i++){if(fn())return;wait(500)}
 throw Error("C1 timed out waiting for installed state");
}
const valid=uuid=>assert.match(uuid,/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/);
function retire({tenantID,queueId,binding,original}){
 for(const key of [tenantID,queueId,binding])valid(key);
 const pair=C.read("stage").next;
 assert.equal(digest(pair.vt),original.voice.templateHash);
 const t=temporary(pair.vt,binding);
 const live=digest(get().spec.template);
 assert.ok([digest(t),digest(pair.vt)].includes(live));
 db("BEGIN;SET LOCAL lock_timeout='2s';SELECT pg_advisory_xact_lock(7468827104);SELECT pg_advisory_xact_lock(hashtextextended('"+tenantID+"',963634));UPDATE v2_voice.bindings SET enabled=false, disabled_at=clock_timestamp() WHERE generation='"+binding+"' AND tenant_id='"+tenantID+"' AND queue_id='"+queueId+"' AND enabled AND NOT local_callback_reservations;COMMIT;");
 until(()=>sql("SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained")==="0");
 if(live===digest(t)){
   const p=V.ready();
   until(()=>status(p).pending===0&&k(["exec",p.metadata.name,"-c",name,"--","/opt/freeswitch/bin/fs_cli","-n","-x","show channels count",name])==="0 total.");
   change(t,pair.vt,true);change(t,pair.vt);
 }
 const restored=V.ready();
 until(()=>{const s=status(restored);return !s.enabled&&!s.mediaEnabled&&!s.observing&&!s.pending});
 assert.equal(V.fence(restored),original.voice.journal);
 if(restored.metadata.uid!==C.current().voice.pod)C.record(pair,"C1 admission trial drained");
 assert.equal(sql("SELECT (SELECT count(*) FROM v2_voice.callback_reservations WHERE tenant_id='"+tenantID+"'),(SELECT count(*) FROM v2_voice.callback_joined_attempts WHERE tenant_id='"+tenantID+"'),(SELECT count(*) FROM v2_routing.interactions WHERE tenant_id='"+tenantID+"' AND work_kind='callback' AND (assigned_agent_id IS NOT NULL OR state<>'callback_waiting'))"),"0|0|0");
 console.log("C1 route disabled and drained, zero reservations, joined attempts or assigned callbacks");
}
async function run({tenantID,slug,queueId,workflowId,execute}){
 guard();for(const x of [tenantID,queueId,workflowId])valid(x);
 assert.match(slug,/^qa-[0-9a-f]{20}$/);
 const journal=JSON.parse(fs.readFileSync(path.join(cache,"../acceptance-tenant.json")));
 assert.equal(journal.id,tenantID);assert.equal(journal.slug,slug);
 const original=C.current(),{next,t,v}=C.templates();
 assert.equal(digest(t.spec.template),original.templateHash);assert.equal(digest(v.spec.template),original.voice.templateHash);
 assert.equal(digest(next.vt),original.voice.templateHash);
 const previous=V.ready();assert.equal(previous.metadata.uid,original.voice.pod);assert.equal(V.fence(previous),original.voice.journal);
 const binding=randomUUID(),temp=temporary(next.vt,binding);
 change(next.vt,temp,true);
 const data=build("timedivrqa");
 const trial={tenantID,queueId,binding,original,workflowId,probe:hash(data)};
 C.save("trial-"+binding,trial);
 console.log("C1 trial",binding);
 const query="BEGIN;SET LOCAL lock_timeout='2s';SET LOCAL statement_timeout='6s';SELECT pg_advisory_xact_lock(7468827104);SELECT pg_advisory_xact_lock(hashtextextended('"+tenantID+"',963634));"+
 "DO $check$ BEGIN IF EXISTS(SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained) OR EXISTS(SELECT FROM v2_identity.sessions WHERE expires_at>now() AND tenant_id<>'"+tenantID+"') OR EXISTS(SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>now()) OR EXISTS(SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled) OR NOT EXISTS(SELECT FROM v2_identity.tenants WHERE id='"+tenantID+"' AND slug='"+slug+"' AND active) OR EXISTS(SELECT FROM v2_routing.agent_state WHERE tenant_id='"+tenantID+"' AND available) OR (SELECT count(*) FROM v2_routing.queue_members WHERE tenant_id='"+tenantID+"' AND queue_id='"+queueId+"')<>1 THEN RAISE EXCEPTION 'C1 scope not idle'; END IF; END $check$;"+
 "INSERT INTO v2_voice.bindings(generation,tenant_id,queue_id,enabled,media_enabled,browser_enabled,local_callback_offers,local_callback_reservations) VALUES('"+binding+"','"+tenantID+"','"+queueId+"',true,true,true,true,false);"+
 "INSERT INTO v2_voice.workflow_bindings(tenant_id,binding,queue_id,workflow_id,revision,digest,snapshot,effects_enabled,callback_enabled) SELECT w.tenant_id,'"+binding+"','"+queueId+"',w.id,r.number,r.digest,r.snapshot,true,true FROM v2_workflow.workflows w JOIN v2_workflow.publications p ON p.tenant_id=w.tenant_id AND p.workflow_id=w.id AND p.number=1 JOIN v2_workflow.revisions r ON r.tenant_id=w.tenant_id AND r.workflow_id=w.id AND r.number=1 WHERE w.id='"+workflowId+"' AND w.tenant_id='"+tenantID+"' AND w.channel='voice' AND w.role='standard' AND w.active=1 AND NOT EXISTS(SELECT FROM jsonb_array_elements(convert_from(r.snapshot,'UTF8')::jsonb->'nodes') n WHERE n->>'kind' IN ('callback','enqueue') AND n->'config'->>'queueId' IS DISTINCT FROM '"+queueId+"');"+
 "DO $check$ BEGIN IF NOT EXISTS(SELECT FROM v2_voice.workflow_bindings WHERE binding='"+binding+"') THEN RAISE EXCEPTION 'C1 publication missing'; END IF; END $check$;COMMIT;";
 try{
   db(query);change(next.vt,temp);
   const p=V.ready();assert.notEqual(p.metadata.uid,previous.metadata.uid);
   until(()=>{const s=status(p);return s.enabled&&s.mediaEnabled&&s.observing&&!s.pending});
   let calls=0;
   const dial=()=>{
     assert.ok(++calls<=2);
     assert.equal(sql("SELECT count(*) FROM v2_voice.bindings WHERE enabled AND generation='"+binding+"' AND NOT local_callback_reservations"),"1");
     const result=invoke(p,data,'V2_CALLBACK332_SYNTHETIC_INTAKE=1 "$d/check" -test.run "^TestInstalledLocalCallbackIntake$" -test.v -test.timeout=22s');
     assert.match(result,/CALLBACK332_INTAKE/);
     console.log("C1 SIP menu, RTP digit and native hangup",calls);
     wait(1150);
     if(calls===2){
       const spoken=invoke(p,data,'V2_CALLBACK_C1_POSITION=1 "$d/check" -test.run "^TestInstalledPositionC1$" -test.v -test.timeout=24s');
       assert.match(spoken,/CALLBACK_C1_POSITION/);
       console.log("C1 verified spoken position one on live queue");
     }
   };
   const checkAlert=()=>sql("SELECT count(*),count(*) FILTER(WHERE f.completed_at IS NOT NULL AND v.variables->>'alerted'='true' AND q.booking_admitted_at>=q.booked_for AND q.booking_cancelled_at IS NULL) FROM v2_workflow.alert_fires f JOIN v2_workflow.callback_variables v USING(tenant_id,task_id) JOIN v2_voice.callback_requests q ON q.tenant_id=f.tenant_id AND q.callback_task=f.task_id WHERE f.tenant_id='"+tenantID+"'")==="1|1";
   await execute({binding,dial,checkAlert});
   assert.equal(calls,2);
 }finally{retire(trial)}
}
if(require.main===module){guard();valid(process.argv[2]);retire(C.read("trial-"+process.argv[2]))}
// The lifecycle service deliberately refuses suspension with waiting work.
// Seal only the five generated QA identities, retaining the immutable history.
function seal(binding,archive=""){
 guard();valid(binding);
 const {tenantID:t,queueId:q,binding:b}=C.read("trial-"+binding);
 valid(t);valid(q);assert.equal(binding,b);
 assert.match(archive,/^(?:\.\d{13})?$/);
 const file=path.join(cache,"../acceptance-tenant.json"+archive);
 const j=JSON.parse(fs.readFileSync(file));
 if(archive){assert.equal(j.state,"disabled");assert.equal(j.binding,binding)}
 assert.equal(j.id,t);assert.match(j.slug,/^qa-[a-f0-9]{20}$/);
 db(`BEGIN; SET LOCAL lock_timeout='2s'; SET LOCAL statement_timeout='6s';
 SELECT pg_advisory_xact_lock(7468827104);
 SELECT pg_advisory_xact_lock(hashtextextended('${t}',963634));
 DO $qa$ BEGIN
 IF NOT EXISTS(SELECT FROM v2_identity.tenants WHERE id='${t}' AND slug='${j.slug}' AND name='Deployment acceptance ${j.slug}' AND active)
 OR NOT EXISTS(SELECT FROM v2_voice.bindings WHERE generation='${b}' AND tenant_id='${t}' AND queue_id='${q}' AND drained AND NOT enabled AND NOT local_callback_reservations)
 OR EXISTS(SELECT FROM v2_voice.bindings WHERE tenant_id='${t}' AND generation<>'${b}')
 OR (SELECT count(*) FROM v2_identity.users WHERE tenant_id='${t}')<>5
 OR EXISTS(SELECT FROM v2_identity.users WHERE tenant_id='${t}' AND email<>role||'@${j.slug}.invalid')
 OR EXISTS(SELECT FROM v2_voice.callback_reservations WHERE tenant_id='${t}')
 OR EXISTS(SELECT FROM v2_voice.callback_joined_attempts WHERE tenant_id='${t}')
 OR (SELECT count(*) FROM v2_routing.interactions WHERE tenant_id='${t}' AND work_kind='callback')>2
 OR EXISTS(SELECT FROM v2_routing.interactions WHERE tenant_id='${t}' AND work_kind='callback'
           AND (state<>'callback_waiting' OR assigned_agent_id IS NOT NULL OR queue_id IS DISTINCT FROM '${q}'))
 THEN RAISE EXCEPTION 'unexpected QA scope'; END IF;
 END $qa$;
 DELETE FROM v2_workflow.alert_watches w USING v2_voice.callback_requests r
 WHERE w.tenant_id='${t}' AND r.tenant_id=w.tenant_id AND r.callback_task=w.task_id AND r.binding='${b}';
 UPDATE v2_identity.users SET active=false WHERE tenant_id='${t}';
 DELETE FROM v2_identity.sessions WHERE tenant_id='${t}';
 COMMIT;`);
 assert.equal(sql("SELECT (SELECT count(*) FROM v2_identity.users WHERE tenant_id='"+t+"' AND active),(SELECT count(*) FROM v2_identity.sessions WHERE tenant_id='"+t+"')"),"0|0");
 fs.writeFileSync(file,JSON.stringify({...j,state:"disabled",disposition:"identities-disabled-tenant-active",binding})+"\n");
}
module.exports={run,seal};
