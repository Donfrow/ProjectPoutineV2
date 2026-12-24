"use strict";
// Temporary installed unbound commissioning and recovery, no route mutation.
const assert=require("node:assert/strict"),path=require("node:path"),fs=require("node:fs");
const {randomUUID}=require("node:crypto");
const S=require("./Release-State.cjs"),C=require("./Release-CallbackC1.cjs"),V=require("./Release-VoiceU1.cjs");
const C7=require("./CallbackC7.cjs"),P=require("./CallbackC7Profile.cjs");
const R=require("./CallbackC8Roles.cjs"),L=require("./CallbackC8Launcher.cjs");
const {probe}=require("./CallbackC8Probe.cjs");
const ns="projectpoutine-v2",dir=path.join(S.cache,"callback-c1"),journal=path.join(dir,"c8-running.json");
const digest=value=>S.hash(JSON.stringify(value));
const get=(...args)=>JSON.parse(S.k(["get",...args,"-o","json"]));
const uid=/^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
let phase="arguments",aborted=false;
for(const sig of ["SIGINT","SIGTERM"])process.on(sig,()=>{aborted=true});
function save(r){
 const tmp=journal+"."+randomUUID();
 fs.writeFileSync(tmp,JSON.stringify(r),{flag:"wx",flush:true});
 fs.renameSync(tmp,journal);
}
function tick(name){
 phase=name;console.log("C8",name);
 if(aborted)throw Error("interrupted");
}
function stable(){
 const top=require("./FreeSwitchTopology.cjs");
 top.requireSetup(get);
 top.requireSystem(get("deploy","platform-system"),get("pods","-l","app.kubernetes.io/name=platform-system").items,get("rs",top.currentSystem.rs));
 const p=V.ready(),a=C.current();
 assert.equal(p.metadata.uid,a.voice.pod);assert.equal(V.fence(p),a.voice.journal);
 assert.equal(S.sql("SELECT count(*) FROM v2_identity.sessions WHERE expires_at>now()"),"0");
}
function writeObject(r,kind,suffix,data){
 assert.ok(["Secret","ConfigMap"].includes(kind));
 const type=kind==="Secret"?"secrets":"configmaps";
 const name=r.name+suffix;
 const obj={apiVersion:"v1",kind,metadata:{name,namespace:ns,labels:{"projectpoutine.version":"v2","projectpoutine.c8":r.name}},immutable:true,data};
 if(kind==="Secret")obj.type="Opaque";
 const id=S.k(["create","-f","-","-o","jsonpath={.metadata.uid}"],JSON.stringify(obj));
 assert.match(id,uid);r.objects.push({type,name,id});save(r);
}
function cleanupObject(r,{name,type,id}){
 assert.match(id,uid);assert.ok(["secrets","configmaps"].includes(type));
 assert.ok(["","-browser","-claim","-witness"].some(s=>name===r.name+s));
 const lookup=()=>S.k(["get",type,name,"--ignore-not-found","-o","jsonpath={.metadata.uid}"]);
 const actual=lookup();if(!actual)return;
 assert.equal(actual,id);
 S.k(["delete","--raw","/api/v1/namespaces/"+ns+"/"+type+"/"+name,"-f","-"],JSON.stringify({apiVersion:"v1",kind:"DeleteOptions",preconditions:{uid:id}}));
 assert.equal(lookup(),"");
}
function release(){
 const v=S.sql("SELECT wrapper_sha256,preparation_sha256,promotion_sha256 FROM v2_voice.callback_sealed_enrollment_promotion_install WHERE version=1").split("|");
 assert.equal(v.length,3);return {wrapper:v[0],preparation:v[1],promotion:v[2]};
}
function restore(r){
 S.guard();assert.match(r.name,/^callback-station-c7-[a-f0-9]{16}$/);
 const pair=C.read("stage").next,base=digest(pair.tt);
 assert.equal(base,r.previous.templateHash);
 assert.equal(C.current().templateHash,base);
 const d=S.deploy(),live=digest(d.spec.template);
 assert.ok([base,r.overlay].includes(live),"unrecognized template");
 if(live===r.overlay){
  assert.equal(d.spec.template.metadata.annotations["projectpoutine.station-replacement"],r.name);
  assert.equal(digest(S.patch(d,{template:pair.tt},true).spec.template),base);
  S.patch(d,{template:pair.tt});
 }
 if(r.patchAttempted){
  S.k(["rollout","status","deployment/platform-tenant","--timeout=110s"]);
  assert.equal(digest(S.deploy().spec.template),base);
 }
 if(r.openAttempted)R.close(r.roles);
 L.remove(r.launcher);
 for(const item of r.objects.slice().reverse())cleanupObject(r,item);
 // A lost API response could leave a created resource without a recorded UID.
 // Keep the journal for inspection instead of claiming cleanup or deleting by name.
 const launcher="station-enrollment-launcher-c7-"+r.name.slice(-16);
 for(const [type,names] of [["secret",[r.name,r.name+"-browser",r.name+"-claim",r.name+"-witness",launcher]],
   ["configmap",[r.name]],["networkpolicy",[launcher]],["pod",[launcher]]]){
   assert.equal(S.k(["get",type,...names,"--ignore-not-found","-o","name"]),"");
 }
 const health=S.ready(S.read("prepared"),r.previous.image);
 assert.equal(health.health,204);
 if(health.pod!==C.current().pod){
   assert.equal(C.current().pod,r.previous.pod);
   C.record(pair,"C8 temporary station bootstrap retired");
 }
 const after=C.checkPrereqs();
 assert.equal(after.report.pod,health.pod);
 assert.deepEqual(after.report.inventory,r.inventory);
 assert.equal(after.report.host.switchUID,r.previous.voice.pod);
 assert.equal(after.journal,r.previous.voice.journal);
 assert.equal(digest(C7.baseline().spec.template),base);
 const evidence={at:new Date(),scope:"temporary installed unbound station bootstrap",previous:r.previous.pod,restored:health.pod,voice:r.previous.voice.pod,
  profile:r.overlay,serving:r.serving,launcher:r.launcher?.pod,probe:r.probe,checks:r.checks,interruption:r.interruption,
  health:after.report.health,readyPods:after.report.host.readyPods,stationBase:after.report.host.stationBase,cleaned:true,armed:false};
 fs.writeFileSync(path.join(dir,r.name+"-retired.json"),JSON.stringify(evidence,null,2)+"\n",{flush:true});
 fs.unlinkSync(journal);
 console.log("C8 restored",JSON.stringify(evidence));
}
async function main(mode){
 if(mode==="recover"){restore(JSON.parse(fs.readFileSync(journal)));return}
 assert.ok(["verify","interrupt"].includes(mode));
 assert.ok(!fs.existsSync(journal),"unfinished trial");
 tick("release checks");
 const before=C.checkPrereqs(),d=C7.baseline(),previous=C.current();
 stable();
 tick("prepare fresh credentials");
 const keys=C7.issue(),p=P.profile(d.spec.template,keys.launcher,keys.workers,release(),keys.pin);
 const {dsns,receipt}=R.prepare(p.fields.V2_CALLBACK_ENROLLMENT_TENANT);
 const dry=S.patch(d,{template:p.template},true);
 assert.deepEqual(dry.spec.template,p.template);
 const r={name:p.name,previous,inventory:before.report.inventory,roles:receipt,objects:[],overlay:digest(dry.spec.template)};
 fs.writeFileSync(journal,JSON.stringify(r),{flag:"wx",flush:true});
 try{
  tick("create isolated launcher");
  r.launcher=L.install(r.name,keys.launcher,record=>{r.launcher=record;save(r)});
  const certs=Object.fromEntries(Object.entries(p.files).map(([file,pem])=>[path.posix.basename(file),pem]));
  writeObject(r,"ConfigMap","",certs);
  for(const [suffix,actor] of [["-browser",keys.workers.browserAdapter],["-claim",keys.workers.claim],["-witness",keys.workers.witness]])writeObject(r,"Secret",suffix,actor.tls);
  writeObject(r,"Secret","",Object.fromEntries(Object.entries(dsns).map(([key,v])=>[key,Buffer.from(v).toString("base64")])));
  L.verify(r.launcher);stable();
  tick("open two bootstrap roles");
  r.openAttempted=true;save(r);
  R.open(receipt,dsns);
  R.check(receipt);
  if(mode==="interrupt"){r.interruption="after role provisioning";save(r);return}
  tick("deploy temporary tenant profile");
  stable();
  const current=S.deploy();
  assert.equal(current.metadata.generation,d.metadata.generation);
  assert.equal(digest(current.spec.template),previous.templateHash);
  r.patchAttempted=true;save(r);
  assert.equal(digest(S.patch(current,{template:p.template}).spec.template),r.overlay);
  const ready=S.ready(S.read("prepared"),previous.image);
  assert.equal(ready.health,204);assert.notEqual(ready.pod,previous.pod);
  assert.equal(digest(S.deploy().spec.template),r.overlay);
  const pods=get("pods","-l","app.kubernetes.io/name=platform-tenant").items;
  assert.equal(pods.length,1);assert.equal(pods[0].metadata.uid,ready.pod);
  r.serving=ready.pod;save(r);
  tick("private enrollment TLS and scope");
  r.probe=await probe(pods[0].metadata.name,keys,p.fields);
  R.check(receipt);L.verify(r.launcher);stable();
  assert.equal(digest(S.deploy().spec.template),r.overlay);
  r.checks="passed";save(r);
 }finally{
  const original=phase;
  phase="restore after "+original;console.log("C8",phase);
  restore(JSON.parse(fs.readFileSync(journal)));
  phase=original;
 }
}
if(require.main===module)main(process.argv[2]).catch(e=>{
 console.error("C8 stopped during",phase,e.stack?.match(/(?:CallbackC8\w*|Release-State|Release-CallbackC1|CallbackC7\w*|FreeSwitchTopology)\.cjs:\d+/g),e.code||"",typeof e.actual==="number"?e.actual:"");
 if(fs.existsSync(journal))console.error("C8 recovery journal retained");
 process.exitCode=1;
});
