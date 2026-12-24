"use strict";
// Explicit local upgrade pair. No schema or provider changes.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const S=require("./Release-State.cjs"),V=require("./Release-VoiceU1.cjs");
const {cache,hash,k,images,guard,idle}=S,dir=path.join(cache,"callback-c1");
const read=n=>JSON.parse(fs.readFileSync(path.join(dir,n+".json")));
const save=(n,v)=>fs.writeFileSync(path.join(dir,n+".json"),JSON.stringify(v,null,2)+"\n",{flag:"wx",flush:true});
const digest=t=>hash(JSON.stringify(t)),get=(...a)=>JSON.parse(k(["get",...a,"-o","json"]));
const run=name=>JSON.parse(execFileSync(process.execPath,["deploy/local/"+name+".cjs"],{encoding:"utf8",timeout:190000,windowsHide:true,stdio:["ignore","pipe","inherit"]}));
const oldT=read("../release-voice-controls/accepted"),oldV=read("../voice-u1/accepted"),img=read("image");
const tenant=read("tenant-fc00e8ce0dfc91f4ebc17cd8ff62f0afaa2e09f14de0069429933e6f0c2906ec");
assert.equal(img.image,"docker.io/projectpoutine-v2/voice@sha256:dbe3d8312690e73c5a8acc8d9fc777fb4ef34e54ff8de226604cb3dbac5ba236");
assert.equal(tenant.image,"docker.io/projectpoutine-v2/platform@sha256:b6797b7390f140f2d5cafc461515648475fabfa08b96245d9e60e02c57af0fa9");
const current=()=>fs.existsSync(path.join(dir,"accepted.json"))?read("accepted"):{...oldT,voice:oldV};
function templates(){
 const t=S.deploy(),v=get("deployment","voice-switch");
 assert.equal(v.metadata.uid,"4a0a8333-d8c8-4ca5-8475-36fb6679e559");
 assert.equal(v.spec.strategy.type,"Recreate");assert.equal(v.spec.replicas,1);
 const pair=(ti,vi)=>{
   const tt=structuredClone(t.spec.template),vt=structuredClone(v.spec.template);
   tt.spec.containers[0].image=ti;
   for(const n of [0,1])vt.spec.containers[n].image=vi;
   return {tt,vt};
 };
 const base=pair(oldT.image,oldV.image),next=pair(tenant.image,img.image);
 assert.equal(digest(base.tt),"3166b2c1f11caf761ba59ce998f1e9577597e8dc090b5b27c5a8bbd9d1a33056");
 assert.equal(digest(base.vt),"dbd7bc938cad2c7f719d14615fac78746dea30d25f36d6b4d3a0f4aa630e3972");
 for(const [actual,key] of [[t,"tt"],[v,"vt"]])assert.ok([digest(base[key]),digest(next[key])].includes(digest(actual.spec.template)));
 return {base,next,t,v};
}
function checkPrereqs(){
 guard();for(const ref of [oldV.image,img.image,tenant.image,oldT.image])images(ref);
 assert.equal(V.xml(),read("../voice-u1/canary").data);
 const report=run("Check-StateRelease"),c=current();
 assert.equal(report.pod,c.pod);assert.equal(report.host.switchUID,c.voice.pod);
 assert.equal(report.host.claims.sha256,"df7a5ca9888ef1c30d046180828137c53e4dc205c951e0e601b7c9843f74414d");
 const trust=run("Check-VoiceU1Trust");assert.equal(trust.inactiveStationCertificates.expired,0);
 const journal=V.fence(V.ready());assert.equal(journal,oldV.journal);
 return {report,trust,journal};
}
function record(pair,reason){
 const p=V.ready(),d=templates();
 assert.equal(digest(d.t.spec.template),digest(pair.tt));assert.equal(digest(d.v.spec.template),digest(pair.vt));
 const image=pair.tt.spec.containers[0].image,vi=pair.vt.spec.containers[0].image;
 const health=S.ready(S.read("prepared"),image);
 const journal=V.fence(p);assert.equal(journal,oldV.journal);
 const host=run("Check-RecoveryHost");
 const voice={mode:"upgrade",image:vi,pod:p.metadata.uid,rs:p.metadata.ownerReferences[0].uid,config:oldV.config,templateHash:digest(pair.vt),stationBase:host.stationBase,journal};
 const receipt={at:new Date(),reason,image,pod:health.pod,templateHash:digest(pair.tt),voice};
 const topology=require("./FreeSwitchTopology.cjs");
 topology.requireU1(host,oldT,voice,d.v,get("rs",p.metadata.ownerReferences[0].name),p);
 topology.requireSystem(get("deploy","platform-system"),get("pods","-l","app.kubernetes.io/name=platform-system").items,get("rs",topology.currentSystem.rs));
 const key="pair-"+health.pod+"-"+p.metadata.uid;
 save(key,receipt);save(key+"-tmp",receipt);
 fs.renameSync(path.join(dir,key+"-tmp.json"),path.join(dir,"accepted.json"));
 return receipt;
}
function apply(pair){
 const {t,v}=templates(),target={template:pair.tt,strategy:t.spec.strategy};
 if(digest(t.spec.template)!==digest(pair.tt)){
   assert.equal(digest(S.patch(t,target,true).spec.template),digest(pair.tt));
   S.patch(t,target);S.ready(S.read("prepared"),pair.tt.spec.containers[0].image);
 }
 if(digest(v.spec.template)!==digest(pair.vt)){
   V.patchSwitch(v,pair.vt,true);
   assert.equal(V.fence(V.ready()),oldV.journal);
   V.patchSwitch(v,pair.vt,false);V.ready();
 }
}
function main(mode){
 const before=checkPrereqs(),{t,v,base,next}=templates();
 if(mode==="verify"){console.log(JSON.stringify(before));return}
 const inv=idle();
 if(mode==="stage"){
   assert.equal(before.report.pod,oldT.pod);
   assert.equal(read("position").image,img.image);
   const qa=S.canary(tenant.image);
   assert.equal(digest(S.patch(t,{template:next.tt,strategy:t.spec.strategy},true).spec.template),digest(next.tt));
   V.patchSwitch(v,next.vt,true);
   assert.deepEqual(idle(),inv);
   const stage={qa,before,base,next,at:new Date()};
   save("stage",stage);console.log(JSON.stringify({qa,platform:digest(next.tt),voice:digest(next.vt)}));return;
 }
 assert.ok(["deploy","rollback"].includes(mode));
 const stage=read("stage");assert.equal(digest(stage.base),digest(base));assert.equal(digest(stage.next),digest(next));
 const [from,to]=mode==="deploy"?[base,next]:[next,base];
 assert.equal(digest(t.spec.template),digest(from.tt));assert.equal(digest(v.spec.template),digest(from.vt));
 save("prior-"+before.report.pod,before);
 try{
   apply(to);
   const result=V.smoke(V.ready(),to.vt.spec.containers[0].image,mode==="deploy"?img:read("../voice-u1/image"));
   const receipt=record(to,mode);checkPrereqs();console.log(JSON.stringify({receipt,result}));
 }catch(e){
   if(mode==="deploy"){apply(base);record(base,"automatic rollback");checkPrereqs()}
   throw e;
 }
}
if(require.main===module)main(process.argv[2]);
module.exports={read,save,record,templates,checkPrereqs,current,run,img};
