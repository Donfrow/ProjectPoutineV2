"use strict";
// One observation of the idle, sealed local release. Never authorizes delivery.
const assert=require("node:assert/strict"),{execFileSync}=require("node:child_process");
const S=require("./Release-State.cjs"),C=require("./Release-CallbackC1.cjs");
const journal=()=>require("node:fs").existsSync(require("node:path").join(S.cache,"callback-c1","c8-running.json"));
const topology=require("./FreeSwitchTopology.cjs");
const roles=[...Object.values(require("./CallbackC7Profile.cjs").roles),
 "v2_callback_service_worker","v2_callback_service_receiver","v2_callback_service_definer","v2_callback_native_witness","v2_callback_private_lifecycle"];
const previous="765ba79518c2bed9c91ee6d63047818fc0aa31ff16114d95c727fc84340fca48";
const expected="0863c182d7d84fd6a2e9af0069f678bf2ac17ada119111cca4ba752b6c67435d";
const get=(...args)=>JSON.parse(S.k(["get",...args,"-o","json"]));
function neighbors(rows,baseline=expected){
 const other=rows.filter(x=>!x.startsWith("k3d-projectpoutine-v2-dev")&&!x.startsWith("ppv2-"));
 const family=other.filter(x=>x.startsWith("FastLaneFamily "));
 if(family.length!==1||!/^FastLaneFamily [0-9a-f]{64} running$/.test(family[0]))return "critical";
 const normalized=other.map(x=>x===family[0]?"FastLaneFamily "+previous+" running":x).sort();
 if(S.hash(normalized.join("\n"))!==baseline)return "critical";
 return family[0].split(" ")[1]===previous?"ok":"warning";
}
function snapshot(){
 const c=C.current(),pods=get("pods").items,ds=get("deploy").items;
 const d=name=>ds.find(x=>x.metadata.name===name);
 const p=name=>pods.filter(x=>x.metadata.labels["app.kubernetes.io/name"]===name);
 const rs=get("rs",topology.currentSystem.rs);
 const voice=p("voice-switch")[0]?.metadata.name;
 const pending=journal();
 const key=S.hash(JSON.stringify([pending,c,rs.metadata.uid,
  ds.map(x=>[x.metadata.uid,x.metadata.generation,x.status.observedGeneration,x.status.readyReplicas,S.hash(JSON.stringify(x.spec.template))]).sort(),
  pods.map(x=>[x.metadata.uid,!!x.metadata.deletionTimestamp,x.status.containerStatuses?.map(y=>[y.ready,y.imageID,y.restartCount])]).sort()]));
 let healthy=!pending;
 const host=C.run("Check-RecoveryHost");
 try{
  topology.requireSetup(get);
  assert.equal(host.readyPods,16);assert.equal(host.containers.count,58);
  assert.equal(topology.comparisonHost(host,c.voice).stationBase,c.voice.stationBase);
  topology.requireSystem(d("platform-system"),p("platform-system"),rs);
  for(const [name,r] of [["platform-tenant",c],["voice-switch",c.voice]]){
   const a=d(name),b=p(name);
   assert.equal(a.metadata.generation,a.status.observedGeneration);
   assert.equal(a.spec.replicas,1);assert.equal(a.status.readyReplicas,1);
   assert.equal(S.hash(JSON.stringify(a.spec.template)),r.templateHash);
   assert.equal(b.length,1);assert.equal(b[0].metadata.uid,r.pod);
   assert.ok(!b[0].metadata.deletionTimestamp);
   const statuses=b[0].status.containerStatuses;
   assert.equal(statuses.length,a.spec.template.spec.containers.length);
   assert.ok(statuses.every(x=>x.ready));
   assert.equal(statuses.find(x=>x.name===(name==="platform-tenant"?"platform":"voice-switch")).imageID,r.image);
  }
 }catch(e){if(!(e instanceof assert.AssertionError))throw e;healthy=false}
 return {key,healthy,voice};
}
const counts={
 databaseTLSOff:"WHERE current_setting('ssl')<>'on'",
 commissioned:"FROM v2_voice.callback_service_stations WHERE state<>'revoked'",
 dispatchPending:"FROM v2_voice.callback_service_outbox WHERE state IN ('queued','leased','intent','consumed')",
 dispatchUnknown:"FROM v2_voice.callback_service_outbox WHERE state='unknown'",
 bindings:"FROM v2_voice.bindings WHERE enabled OR NOT drained",
 waiting:"FROM v2_voice.callback_requests q JOIN v2_voice.bindings b ON (b.tenant_id,b.generation,b.queue_id)=(q.tenant_id,q.binding,q.queue_id) AND b.enabled JOIN v2_routing.interactions i ON (i.tenant_id,i.id,i.queue_id)=(q.tenant_id,q.callback_task,q.queue_id) WHERE i.work_kind='callback' AND i.state='callback_waiting' AND q.booking_cancelled_at IS NULL AND (q.booked_for IS NULL OR q.booking_admitted_at IS NOT NULL)",
 overdueBookings:"FROM v2_voice.callback_requests WHERE booked_for<now()-interval '1 minute' AND booking_admitted_at IS NULL AND booking_cancelled_at IS NULL AND inbound_ended_at IS NOT NULL",
 overdueDeferrals:"FROM v2_voice.callback_local_deferral_due WHERE due_at<now()-interval '1 minute'",
 reservations:"FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected')",
 runtimes:"FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL",
 liveArms:"FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>now()",
 qaAuthority:"FROM v2_voice.callback_enrollment_qa_authority WHERE enabled",
 pendingAlerts:"FROM v2_workflow.alert_fires WHERE completed_at IS NULL",
 lateWatches:"FROM v2_workflow.alert_watches WHERE next_check<now()-interval '1 minute'",
 expiredLeases:"FROM v2_workflow.alert_watches WHERE lease IS NOT NULL AND lease_until<=now()",
 connections:"FROM pg_stat_activity WHERE usename IN ("+roles.map(r=>"'"+r+"'").join(",")+")",
 sealedRoles:"FROM pg_authid a WHERE rolname IN ("+roles.map(r=>"'"+r+"'").join(",")+") AND rolpassword IS NULL AND NOT (rolsuper OR rolcanlogin OR rolinherit OR rolcreaterole OR rolcreatedb OR rolreplication OR rolbypassrls) AND NOT EXISTS(SELECT FROM pg_auth_members m WHERE a.oid IN (m.roleid,m.member))"
};
function database(){
 const values=S.sql("SELECT "+Object.values(counts).map(q=>"(SELECT count(*) "+q+")").join(",")).split("|");
 assert.equal(values.length,Object.keys(counts).length);
 return Object.fromEntries(Object.keys(counts).map((k,i)=>{assert.match(values[i],/^\d+$/);return [k,Number(values[i])]}));
}
function trust(){
 const t=C.run("Check-VoiceU1Trust");
 assert.equal(t.ok,true);assert.equal(t.stations.length,5);
 return {dates:[t.serving.server,t.serving.browser,t.serving.client,...t.stations.map(x=>x.expires)],expired:t.inactiveStationCertificates.expired};
}
const sources={
 guard:S.guard,snapshot,database,trust,
 neighbors:()=>neighbors(execFileSync("docker",["--context","desktop-linux","ps","-a","--no-trunc","--format","{{.Names}} {{.ID}} {{.State}}"],{timeout:10000,encoding:"utf8",windowsHide:true}).trim().split(/\r?\n/)),
 channels:name=>{
  assert.ok(name);
  const output=S.k(["exec",name,"-c","voice-switch","--","/opt/freeswitch/bin/fs_cli","-n","-x","show channels count","voice-switch"]);
  assert.match(output,/^\d+ total\.$/);return parseInt(output,10);
 }
};
function observe(src=sources,now=Date.now){
 const start=now(),checks={},data={};
 const check=(name,fn)=>{try{checks[name]=fn()}catch{checks[name]="unknown"}};
 check("environment",()=>{src.guard();return "ok"});
 let before,after;
 if(checks.environment==="ok"){
  check("deployment",()=>{before=src.snapshot();return before.healthy?"ok":"critical"});
  check("database",()=>{
   const db=src.database();
   for(const k of Object.keys(counts))assert.ok(Number.isSafeInteger(db[k])&&db[k]>=0);
   data.counts=db;
   return db.sealedRoles!==roles.length||db.connections||db.qaAuthority||db.liveArms||db.runtimes||db.reservations||db.bindings||db.commissioned||db.dispatchUnknown||db.dispatchPending?"critical":
    Object.entries(db).some(([k,v])=>k!=="sealedRoles"&&v)?"warning":"ok";
  });
  check("channels",()=>{data.channels=src.channels(before.voice);return data.channels?"critical":"ok"});
  check("certificates",()=>{
   const t=src.trust(),until=Math.min(...t.dates.map(Date.parse));
   assert.ok(Number.isFinite(until)&&Number.isInteger(t.expired));
   data.earliestExpiry=new Date(until).toISOString();data.expiredInactive=t.expired;
   return until<=now()?"critical":until-now()<7*86400000||t.expired?"warning":"ok";
  });
  check("neighbors",src.neighbors);
  check("consistent",()=>{
   after=src.snapshot();
   assert.deepEqual(src.database(),data.counts);
   assert.equal(src.channels(after.voice),data.channels);
   return before.key===after.key&&before.healthy===after.healthy?"ok":"unknown";
  });
 }
 const end=now();
 checks.fresh=end>=start&&end-start<=120000?"ok":"unknown";
 const status=["unknown","critical","warning","ok"].find(x=>Object.values(checks).includes(x));
 return {schema:1,scope:"local sealed callback observation",started:new Date(start),at:new Date(end),status,checks,data,activationApproved:false};
}
const exitCode=status=>({ok:0,warning:1,critical:2,unknown:3})[status]??3;
if(require.main===module){
 const report=observe();console.log(JSON.stringify(report,null,2));process.exitCode=exitCode(report.status);
}
module.exports={observe,exitCode,neighbors,counts};

