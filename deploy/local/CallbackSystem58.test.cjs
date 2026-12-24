"use strict";
// Explicit, read-only access to the local V2 cluster. Mutate memory copies only.
const assert=require("node:assert/strict"),{test}=require("node:test");
const {requireSystem,currentSystem,comparisonHost}=require("./FreeSwitchTopology.cjs");
test("System ownership, rollout, template and pod drift fail closed",{skip:process.env.V2_CHECK_SYSTEM58!=="1"},()=>{
 const {k,guard}=require("./Release-State.cjs");
 guard();
 const get=(...args)=>JSON.parse(k(["get",...args,"-o","json"]));
 const d=get("deploy","platform-system"),rs=get("rs",currentSystem.rs);
 const pods=get("pods","-l","app.kubernetes.io/name=platform-system").items;
 const check=()=>requireSystem(d,pods,rs);
 check();
 const p=pods[0];
 for(const [o,key] of [[d.metadata,"generation"],[d.metadata,"uid"],[d.status,"observedGeneration"],
 [rs.metadata,"uid"],[rs.metadata.ownerReferences[0],"uid"],[rs.status,"replicas"],
 [p.metadata,"name"],[p.metadata,"uid"],[p.metadata.ownerReferences[0],"uid"],
 [p.status.containerStatuses[0],"imageID"],[p.status.containerStatuses[0],"restartCount"],
 [d.spec.template.spec.containers[0],"image"],[rs.spec.template.spec.containers[0],"image"]]){
  const value=o[key]; o[key]="drift";assert.throws(check);o[key]=value;
 }
 assert.throws(()=>requireSystem(d,[p,p],rs));check();
});
test("only the recorded inventory pair can reconcile C1",()=>{
 const voice={stationBase:"beb3868f792bfaf3e7843832e814ed07a073d5a66eeae58d0ecb51c7d2cfaf13"};
 const host={stationBase:"c40d11d31276862d43420000dd4e1f526677b30442deb6155240512bc6986e1c",
 generation61Base:"206365832dd827fc90aa553521f90b92faf272ba2cf6037e99a60d4fbd0f7743",
 generation59Base:"b2623edcb7493fd16b7067cd48e1f1453753bc5f28360eb7b8876bc22f127481",
 generation58Base:"88a33e4baa2accb91074a3c7822b3106eca7f92f3207767800ebc65086dd1ce3",c1StationBase:voice.stationBase};
 assert.equal(comparisonHost(host,voice).stationBase,voice.stationBase);
 assert.notEqual(host.stationBase,voice.stationBase);
 for(const key of Object.keys(host))assert.throws(()=>comparisonHost({...host,[key]:"drift"},voice));
 // A freshly recorded tenant has a new observed stationBase and must
 // continue through requireU1 without historical substitution.
 const next={...host,stationBase:"a".repeat(64)};
 assert.equal(comparisonHost(next,{stationBase:next.stationBase}),next);
});
test("C8a verifies the exact setup workload and private service",{skip:process.env.V2_CHECK_SYSTEM58!=="1"},()=>{
 const {k}=require("./Release-State.cjs");
 const {requireSetup}=require("./FreeSwitchTopology.cjs");
 const cache={};
 const get=(...args)=>cache[args[0]]??=JSON.parse(k(["get",...args,"-o","json"]));
 const check=()=>requireSetup(get);
 check();
 const {deploy:d,rs,pods,service, endpointslices}=cache,p=pods.items[0],ep=endpointslices.items[0].endpoints[0];
 for(const [obj,key] of [[d.metadata,"namespace"],[d.metadata,"generation"],[rs.metadata.ownerReferences[0],"uid"],
  [p.metadata,"uid"],[p.status.containerStatuses[0],"restartCount"],[p.status.containerStatuses[0],"imageID"],
  [service.spec,"type"],[service.spec,"selector"],[d.spec,"template"],[ep.targetRef,"uid"],[ep,"addresses"]]){
  const before=obj[key];obj[key]="drift";assert.throws(check);obj[key]=before;
 }
 check();
});
test("setup generation 2 preserves live inventory and projects only the previous C1 receipt",()=>{
 const host={stationBase:"5ae02fbcfc443727a4fd5da5e34b4b8ab9a3a3eb40db22ef2b9a1a20e3931693",
 setupUID:"0f891929-22d9-47b7-bc6c-157a49b78b8c",
 setupGeneration1Base:"4c12cd32cd9004a12d124f575243f413c9f0c36568f0c4c7849c2b75788ade8e"};
 const voice={stationBase:host.setupGeneration1Base};
 assert.equal(comparisonHost(host,voice).stationBase,voice.stationBase);
 assert.notEqual(host.stationBase,voice.stationBase);
 for(const key of Object.keys(host))assert.throws(()=>comparisonHost({...host,[key]:"drift"},voice));
 assert.equal(comparisonHost(host,{stationBase:host.stationBase}),host);
});
