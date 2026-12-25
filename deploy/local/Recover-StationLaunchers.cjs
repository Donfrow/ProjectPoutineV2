"use strict";
// C7. Only the five terminal December 24 station pods are replaceable.
// A successful recover leaves empty plans, sleeping actors and no routes.
const assert=require("node:assert/strict"),fs=require("node:fs"),path=require("node:path");
const {randomUUID}=require("node:crypto"),{execFileSync}=require("node:child_process");
const S=require("./Release-State.cjs"),G=require("./StationGeneration.cjs"),L=require("./StationLauncher.cjs");
const get=(...a)=>JSON.parse(S.k(["get",...a,"-o","json"]));
const local=(...args)=>execFileSync("docker",["--context","desktop-linux","exec",L.node,...args],
 {encoding:"utf8",windowsHide:true,timeout:15000,stdio:["ignore","pipe","pipe"]}).trim();
let phase="options";
function drained(source,diagnostic=false){
 const images=require("./CallbackStationDiagnosticImages.json");
 const rows=Object.keys(images).filter(k=>k.startsWith("installedNoAnswer333")).map(k=>{
  const r=images[k];return [r.replacementScope,r.tenant,r.runtime];
 }).sort();
 assert.equal(G.digest(rows),"a3e6c41f367f9a69e911abed49ecef0dd9311f0f199cd91e475ea8f2bee0b72c");
 assert.deepEqual(rows.slice(1).map(r=>r.slice(0,2)),source.stations.map(r=>[r.scope,r.tenant]));
 const targets=rows.map(([,tenant,id])=>"('"+tenant+"'::uuid,'"+id+"'::uuid)").join(",");
 return "SELECT (SELECT count(*) FROM v2_voice.callback_station_runtimes WHERE (tenant_id,runtime_id) IN ("+targets+") AND retired_at IS NOT NULL AND drained_at IS NOT NULL)=6"+
  (diagnostic?",":" AND ")+"NOT EXISTS (SELECT FROM v2_voice.bindings WHERE enabled OR NOT drained)"+
  " AND NOT EXISTS (SELECT FROM v2_voice.callback_station_runtimes WHERE drained_at IS NULL)"+
  " AND NOT EXISTS (SELECT FROM v2_voice.callback_local_deferral_due)"+
  " AND NOT EXISTS (SELECT FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>clock_timestamp())"+
  " AND NOT EXISTS (SELECT FROM v2_voice.calls WHERE state<>'closed')"+
  " AND NOT EXISTS (SELECT FROM v2_voice.callback_reservations WHERE state IN ('reserved','connected'))"+
  " AND NOT EXISTS (SELECT FROM v2_voice.callback_enrollment_qa_authority WHERE enabled)"+
  " AND NOT EXISTS (SELECT FROM v2_identity.sessions WHERE expires_at>clock_timestamp())";
}
function deployment(d,expected,pods){
 const m=d.metadata;
 assert.ok(!m.deletionTimestamp&&d.status.observedGeneration===m.generation);
 for(const count of [d.spec.replicas,d.status.replicas,d.status.readyReplicas,d.status.updatedReplicas])assert.equal(count,1);
 assert.equal(G.digest(d.spec.template),expected.templateHash);
 const [pod,...extra]=pods.filter(p=>p.metadata.labels["app.kubernetes.io/name"]===m.name);
 assert.equal(extra.length,0);assert.equal(pod.metadata.uid,expected.pod);
 assert.equal(pod.spec.nodeName,L.node);
 assert.equal(pod.spec.containers[0].image,expected.image);
 const controller=obj=>{
  const owners=obj.metadata.ownerReferences.filter(o=>o.controller);
  assert.equal(owners.length,1);return owners[0];
 };
 const owner=controller(pod);
 assert.equal(owner.kind,"ReplicaSet");
 const rs=get("rs",owner.name);
 assert.ok(!rs.metadata.deletionTimestamp&&rs.metadata.uid===owner.uid);
 if(expected.rs)assert.equal(rs.metadata.uid,expected.rs);
 assert.equal(controller(rs).kind,"Deployment");assert.equal(controller(rs).uid,m.uid);
 return pod;
}
function switchFence(c1,pods){
 const V=require("./Release-VoiceU1.cjs");
 const t=S.deploy(),d=get("deployment","voice-switch");
 assert.equal(d.metadata.uid,"4a0a8333-d8c8-4ca5-8475-36fb6679e559");
 deployment(t,c1,pods);require("./CallbackC7Profile.cjs").neutral(t.spec.template);
 const p=deployment(d,c1.voice,pods);
 assert.equal(V.xml(),G.read(path.join(G.cache,"voice-u1","canary.json")).data);
 assert.equal(V.fence(p),c1.voice.journal);
 const cli=cmd=>S.k(["exec",p.metadata.name,"-c","voice-switch","--","/opt/freeswitch/bin/fs_cli","-n","-x",cmd,"voice-switch"]);
 assert.equal(cli("module_exists mod_signalwire"),"false");
 assert.match(cli("sofia status gateway"),/\n0 gateways:/);
}
function retiredVolumes(source,pods){
 const tasks=local("/bin/ctr","--namespace","k8s.io","tasks","ls","-q").split(/\r?\n/);
 assert.ok(tasks.some(task=>/^[a-f0-9]{64}$/.test(task)));
 for(const r of source.stations){
  const pod=pods.find(p=>p.metadata.uid===r.launcherUID);
  for(const state of pod?.status.containerStatuses||[])assert.ok(!tasks.includes(state.state.terminated.containerID.slice(13)));
 }
 local("sh","-ec",'test -d /var/lib/kubelet/pods; for id do plan=/var/lib/kubelet/pods/$id/volumes/kubernetes.io~empty-dir/plan; test ! -e "$plan"; test ! -L "$plan"; done',"plan-absence",...source.stations.map(r=>r.launcherUID));
}
function scan(source,intent,markers,pods){
 const host=L.inventory(pods);
 if(intent){G.validIntent(intent,source);assert.equal(host,intent.host,"workload drift");}
 const entries=source.stations.map((r,i)=>{
  const p=pods.find(p=>p.metadata.name===r.name);
  const state=L.inspectPod(p,r,intent,i);
  if(state!=="terminal")assert.ok(markers[i],"unissued replacement");
  return {state,uid:p?.metadata.uid,resourceVersion:p?.metadata.resourceVersion};
 });
 assert.match(entries.map(e=>e.state[0]).join(""),/^r*a?t*$/);
 const cursor=entries.findIndex(e=>e.state!=="ready");
 for(const [i,issued] of markers.entries())assert.ok(!issued||cursor===-1||i<=cursor);
 return {entries,host};
}
const {marker,completed}=G;
function retirement(status,diagnostic=false){
 assert.match(status,/^[tf]\|t$/,"active voice or identity work");
 if(status==="t|t")return true;
 if(diagnostic)return false;
 phase="predecessor-retirement";
 throw Error("six drained and retired station runtimes required");
}
function probe(source,intent,diagnostic=false){
 const markers=source.stations.map((r,i)=>{
  if(!fs.existsSync(marker(i)))return false;
  assert.deepEqual(G.read(marker(i)),{intent:G.digest(intent),index:i});
  return true;
 });
 const pods=get("pods").items;
 const report=scan(source,intent,markers,pods);
 for(const [i,e] of report.entries.entries()){
  if(fs.existsSync(completed(i))){
   assert.equal(e.state,"ready");assert.equal(G.read(completed(i)),e.uid);
  }
 }
 L.isolation(source,get("networkpolicy").items,get("services").items,pods);
 const retired=retirement(S.sql(drained(source,true)),diagnostic);
 return {...report,pods,retired};
}
function inspect(source,c1,intent,diagnostic=false){
 phase="scope";
 S.guard();
 assert.equal(S.k(["config","current-context"]),"k3d-projectpoutine-v2-dev");
 const n=get("node",L.node);
 assert.equal(n.metadata.labels["projectpoutine.version"],"v2");
 assert.ok(!n.metadata.deletionTimestamp&&n.status.conditions.some(c=>c.type==="Ready"&&c.status==="True"));
 S.images(L.publisher);S.images(L.actor);
 phase="inventory";
 const first=probe(source,intent,diagnostic);
 phase="retired-volumes";
 retiredVolumes(source,first.pods);
 phase="commissioned-host";
 switchFence(c1,first.pods);
 phase="trust";
 const complete=first.entries.every(e=>e.state==="ready");
 if(!complete)for(const [i,e] of first.entries.entries()){
  if(e.state==="ready")require("./Check-VoiceU1Trust.cjs").emptyLauncher(source.stations[i].name);
 }
 const receipt=complete?G.successor(source,c1,intent,first.entries.map(e=>e.uid),new Date().toISOString()):source;
 const trust=require("./Check-VoiceU1Trust.cjs").inspect(receipt,!complete);
 assert.equal(trust.inactiveStationCertificates.expired,0);
 const expires=[...Object.values(trust.serving),...trust.stations.map(s=>s.expires)].sort()[0];
 assert.ok(Date.parse(expires)>Date.now()+3600000);
 phase="recheck";
 const second=probe(source,intent,diagnostic);
 assert.equal(first.retired,second.retired);
 assert.deepEqual(first.entries,second.entries);assert.equal(first.host,second.host);
 return {entries:first.entries,host:first.host,expires,complete,receipt,retired:first.retired};
}
function admit(r,id,dry,occupied){
 const body=L.template(r,id);
 if(occupied){
  assert.ok(dry);
  body.metadata.name+="-check";
 }
 const created=JSON.parse(S.k(["create","-f","-","--validate=strict","-o","json",...(dry?["--dry-run=server"]:[])],JSON.stringify(body)));
 L.exact(created,r,id,body.metadata.name);
 return created.metadata.uid;
}
// Publish immutable local records without a partial JSON window. A second
// process cannot overwrite a receipt or a predecessor request.
function publish(file,value){
 const tmp=file+"."+randomUUID()+".tmp";
 fs.writeFileSync(tmp,JSON.stringify(value)+"\n",{flag:"wx",flush:true});
 try{fs.linkSync(tmp,file)}finally{fs.unlinkSync(tmp)}
}
const tables=Object.freeze(["bindings","callback_station_runtimes","callback_local_deferral_due","callback_local_station_native_arms",
 "calls","callback_reservations","callback_enrollment_qa_authority"].map(t=>"v2_voice."+t).concat("v2_identity.sessions"));
// Hold an advisory lock across one replacement. SHARE locks exclude competing
// voice writers and new logins across deletion and creation. Never commit a transaction.
async function withFence(source,work){
 const p=require("node:child_process").spawn("kubectl",[...S.scope,"exec","-i","postgres-0","--",
  "psql","-XqAtw","-U","v2_bootstrap","-d","poutine_v2","-v","ON_ERROR_STOP=1"],
  {windowsHide:true,stdio:["pipe","pipe","ignore"]});
 const close=new Promise(resolve=>p.once("close",resolve));
 const timer=setTimeout(()=>p.kill(),15000);
 try{
  const ready=new Promise((resolve,reject)=>{
   p.once("error",reject);p.stdin.on("error",reject);
   close.then(()=>reject(Error("lost fence")));
   let result="";
   p.stdout.on("data",buf=>{result+=buf;if(result.includes("\n"))resolve(result.trim())});
  });
  p.stdin.write("BEGIN; SET LOCAL lock_timeout='1s'; SET LOCAL statement_timeout='5s'; SET LOCAL idle_in_transaction_session_timeout='30s'; "+
   "DO $$ BEGIN PERFORM pg_advisory_xact_lock(352,7); END $$;\n"+
   "LOCK TABLE "+tables.join(",")+" IN SHARE MODE;\n"+
   "SELECT CASE WHEN ("+drained(source)+") THEN pg_backend_pid() ELSE 0 END;\n");
  const pid=await ready;
  clearTimeout(timer);
  assert.match(pid,/^[1-9]\d*$/);
  const check=()=>{
   assert.equal(S.sql("SELECT ("+drained(source)+") AND count(DISTINCT relation)="+tables.length+
    " FROM pg_locks WHERE pid="+pid+" AND granted AND mode='ShareLock' AND relation IN ("+
    tables.map(t=>"'"+t+"'::regclass").join(",")+")"),"t");
  };
  check();work(check);check();
 }finally{
  clearTimeout(timer);
  p.stdin.end("ROLLBACK;\n");
  const timeout=setTimeout(()=>p.kill(),5000);
  try{assert.equal(await close,0)}finally{clearTimeout(timeout)}
 }
}
function credentials(r){
 const uid=type=>S.k(["get",type,r.name,"-o","jsonpath={.metadata.uid}|{.immutable}"]);
 assert.equal(uid("secret"),r.credentialSecretUID+"|true");
 assert.equal(uid("configmap"),r.trustConfigMapUID+"|true");
}
function remove(r,preconditions){
 assert.equal(preconditions.uid,r.launcherUID);
 assert.match(preconditions.resourceVersion,/^[1-9]\d*$/);
 const url="/api/v1/namespaces/"+L.namespace+"/pods/"+r.name;
 const body={apiVersion:"v1",kind:"DeleteOptions",preconditions};
 S.k(["delete","--raw",url,"-f","-","--request-timeout=8s"],JSON.stringify(body));
 S.k(["wait","--for=delete","pod/"+r.name,"--timeout=10s"]);
}
async function recover(source,c1,intent){
 for(const [i,r] of source.stations.entries()){
  phase="reconcile-"+(i+1);
  const live=probe(source,intent);
  const e=live.entries[i];
  if(e.state==="ready"){
   // The create response may have been lost. Accept only the exact admitted
   // template, same random recovery annotation and a previously issued slot.
   require("./Check-VoiceU1Trust.cjs").emptyLauncher(r.name);
   if(!fs.existsSync(completed(i)))publish(completed(i),e.uid);
   continue;
  }
  switchFence(c1,live.pods);
  retiredVolumes(source,live.pods);
  credentials(r);
  assert.ok(Date.parse(r.expires)>Date.now()+3600000);
  phase="swap-"+(i+1);
  let uid;
  await withFence(source,check=>{
   const fresh=probe(source,intent);
   assert.deepEqual(fresh.entries,live.entries);
   if(e.state==="terminal"){
    if(!fs.existsSync(marker(i)))publish(marker(i),{intent:G.digest(intent),index:i});
    credentials(r);check();
    remove(r,intent.parents[i]);
   }
   const absent=probe(source,intent);
   assert.equal(absent.entries[i].state,"absent");
   admit(r,intent.recoveryID,true,false);
   credentials(r);check();
   uid=admit(r,intent.recoveryID,false,false);
   publish(completed(i),uid);
  });
  phase="mount-"+(i+1);
  S.k(["wait","--for=condition=Ready","pod/"+r.name,"--timeout=45s"]);
  const row=probe(source,intent).entries[i];
  assert.equal(row.state,"ready");assert.equal(row.uid,uid);
  require("./Check-VoiceU1Trust.cjs").emptyLauncher(r.name);
 }
 const report=inspect(source,c1,intent);
 phase="publish";
 assert.ok(report.complete);
 publish(G.accepted,report.receipt);
 assert.deepEqual(G.current(),report.receipt);
 return {ok:true,mode:"recover",verified:true,expires:report.expires,launchers:report.entries.map(e=>e.state)};
}
async function main(mode){
 assert.ok(["diagnose","preflight","recover","verify"].includes(mode));
 phase="receipt";
 const {source,c1}=G.commissioned();
 const intent=fs.existsSync(G.pending)?G.read(G.pending):null;
 const report=inspect(source,c1,intent,mode==="diagnose");
 const result={ok:true,mode,expires:report.expires,launchers:report.entries.map(e=>e.state)};
 if(mode==="diagnose"){
  if(report.retired)return {...result,retired:true};
  process.exitCode=1;
  return {...result,ok:false,retired:false,phase:"predecessor-retirement"};
 }
 if(fs.existsSync(G.accepted)){
  phase="verify";
  const accepted=G.current();
  assert.ok(report.complete);assert.deepEqual({...report.receipt,at:accepted.at},accepted);
  return {...result,verified:true};
 }
 assert.notEqual(mode,"verify");
 phase="admission";
 const draft=intent||{baseline:G.baseline,service:G.service,recoveryID:randomUUID(),host:report.host,
  parents:report.entries.map(({uid,resourceVersion})=>({uid,resourceVersion}))};
 G.validIntent(draft,source);
 for(const [i,e] of report.entries.entries()){
  if(e.state!=="ready")admit(source.stations[i],draft.recoveryID,true,e.state==="terminal");
 }
 if(mode==="preflight")return {...result,admitted:true};
 phase="intent";
 if(!intent)publish(G.pending,draft);
 return recover(source,c1,draft);
}
async function run(){
 assert.equal(process.argv.length,3);
 console.log(JSON.stringify(await main(process.argv[2])));
}
if(require.main!==module)module.exports={drained,retirement,scan,publish,tables};
else run().catch(err=>{
 const locations=err.stack?.split("\n").filter(x=>x.includes("deploy\\local\\")||x.includes("deploy/local/")).map(x=>x.match(/[\w-]+\.cjs:\d+/)?.[0]).filter(Boolean);
 console.error(JSON.stringify({ok:false,phase,locations}));process.exitCode=1;
});
