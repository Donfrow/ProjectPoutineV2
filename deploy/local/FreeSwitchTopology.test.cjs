"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const {requireStations}=require("./FreeSwitchTopology.cjs");
const {installed:{host},stations}=require("../../build_docs_v2/evidence/freeswitch-v1/qualification.json");
const then=Date.parse(stations.at);
test("commissioned FreeSWITCH and five stations",()=>requireStations(host,stations,then));
test("reject missing, additional or replaced pods and runtime drift",()=>{
 for(const change of [{readyPods:14},{readyPods:16},{stationBase:"changed"},{stationActors:"changed"},{containers:{count:56}}]){
   assert.throws(()=>requireStations({...host,...change},stations,then));
 }
});
test("reject stale identities, reused slots and expired trust",()=>{
 for(const mutate of [
  r=>r.voiceUID="e0f96610-d2d2-4e3c-8af4-46d9464d4368",
  r=>r.stations.pop(),
  r=>r.stations[0].scope=r.stations[1].scope,
  r=>r.stations[1].launcherUID=r.stations[0].launcherUID,
  r=>r.stations[0].launcherUID=r.voiceUID,
  r=>r.stations[0].expires=r.at
 ]){
   const changed=structuredClone(stations);
   mutate(changed);
   assert.throws(()=>requireStations(host,changed,then));
 }
});
test("U1 checks controller chain, deployment template, sidecars and predecessor on upgrade and rollback",()=>{
 const {requireU1}=require("./FreeSwitchTopology.cjs");
 const old="docker.io/projectpoutine-v2/voice@sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74";
 for(const mode of ["upgrade","rollback"]){
  const image=mode==="upgrade"?old.slice(0,-64)+"a".repeat(64):old;
  const uid=()=>require("node:crypto").randomUUID();
  const u={mode,image,config:"voice-test",pod:uid(),rs:uid(),stationBase:"b".repeat(64)};
  const spec={volumes:[{name:"config",configMap:{name:u.config}}],
    containers:["voice-switch","voice-observer",...Array.from({length:25},(_,i)=>"actor-"+i)].map((name,i)=>({name,image:i<2?image:old})),
    initContainers:Array.from({length:6},(_,i)=>({name:"init-"+i,image:old}))};
  const d={metadata:{uid:"4a0a8333-d8c8-4ca5-8475-36fb6679e559",name:"voice-switch"},spec:{template:{spec}}};
  u.templateHash=require("node:crypto").createHash("sha256").update(JSON.stringify(d.spec.template)).digest("hex");
  const child=(name,uid,parent)=>({metadata:{name,uid,ownerReferences:[{controller:true,uid:parent.metadata.uid,name:parent.metadata.name}]}});
  const rs=child("rs",u.rs,d),pod={...child("pod",u.pod,rs),spec:structuredClone(spec)};
  const h={stationBase:u.stationBase,priorStationBase:host.stationBase,switchUID:u.pod};
  const check=()=>requireU1(h,host,u,d,rs,pod);
  check();
  for(const [obj,key] of [[h,"priorStationBase"],[u,"templateHash"],[u,"config"],[rs.metadata,"uid"],[pod.spec.containers[4],"image"],[pod.spec.containers[1],"image"],[pod.spec.initContainers[1],"image"]]){
    const saved=obj[key];obj[key]="drift";assert.throws(check);obj[key]=saved;
  }
 }
});
test("C1 preserves actual rows and reconstructs only platform predecessors",()=>{
 const {priorPlatformRow,currentSystem:s,c1Rows}=require("./FreeSwitchTopology.cjs");
 const system=[s.name,s.uid,"platform",s.image,s.image,0];
 const [old]=c1Rows([system]);
 assert.throws(()=>c1Rows([]));
 assert.throws(()=>c1Rows([system,system]));
 for(const i of [0,1,2,3,4,5]){const copy=[...system];copy[i]=i===5?1:"drift";assert.throws(()=>c1Rows([copy]))}
 assert.equal(priorPlatformRow(old)[1],"2d109d83-4aa6-4500-a74c-dac78d3147ee");
 assert.equal(system[1],s.uid);
 assert.throws(()=>priorPlatformRow([old[0],"drift",...system.slice(2)]));
 const tenant=["platform-tenant-abc-test","fixture",...system.slice(2,5),1];
 assert.equal(priorPlatformRow(tenant)[1],"92b08335-665c-4f9b-82c6-ebd9580a0cbe");
 assert.equal(priorPlatformRow(tenant)[5],1);
 const unrelated=["other",...tenant.slice(1)];
 assert.equal(priorPlatformRow(unrelated),unrelated);
});
