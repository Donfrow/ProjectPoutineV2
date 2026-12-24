"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const {fence,rollback,exercise,complete}=require("./CallbackRehearsal.cjs");
const fixtures=()=>["history-projector","history-relay","voice-switch","platform-tenant"].map(name=>{
 const before={metadata:{name,uid:name+"-1",generation:1,namespace:"isolated",resourceVersion:"20"},
   status:{observedGeneration:1,replicas:1,readyReplicas:1,availableReplicas:1,updatedReplicas:1},
   spec:{replicas:1,strategy:{type:"Recreate"},template:{spec:{containers:[{image:"old"}]}}}};
 const after=structuredClone(before);
 after.spec.template.spec.containers[0].image="candidate";
 after.metadata.resourceVersion="21";
 return {before,after};
});
test("each partial update and full rollout produce an exact reverse restoration sequence",()=>{
 const pairs=fixtures();
 exercise(pairs);
 const changes=pairs.slice(0,3).map(p=>p.after);
 const read=name=>changes.find(d=>d.metadata.name===name)??pairs.at(-1).before;
 assert.deepEqual(rollback(pairs,changes,read).map(d=>d.metadata.name),["voice-switch","history-relay","history-projector"]);
});
test("unhealthy or changed controllers prevent automatic compensation",()=>{
 const pairs=fixtures(),{before,after}=pairs[0];
 complete(before);
 for(const fn of [d=>d.metadata.uid="foreign",d=>d.metadata.resourceVersion="22",
  d=>d.metadata.deletionTimestamp="now",d=>d.spec.template.spec.containers[0].image="different"]){
  const copy=structuredClone(after);fn(copy);
  assert.throws(()=>fence(copy,after));
  assert.throws(()=>rollback(pairs,[after],()=>copy));
 }
 for(const field of ["observedGeneration","readyReplicas","availableReplicas","updatedReplicas"]){
  const d=structuredClone(before); d.status[field]=0;
  assert.throws(()=>complete(d));
 }
 assert.throws(()=>rollback(pairs,[before],()=>before));
});
test("server admission permits only explicit defaults and refuses injected fields",()=>{
 const {verifyAdmission}=require("./CallbackRehearsal.cjs");
 const template={spec:{containers:[{name:"worker",image:"pinned",env:[]}]}};
 const admitted={spec:{containers:[{name:"worker",image:"pinned",terminationMessagePath:"/dev/termination-log",terminationMessagePolicy:"File",resources:{}}]}};
 verifyAdmission(template,admitted);
 for(const change of [s=>s.initContainers=[{}],s=>s.containers[0].command=["unexpected"],s=>s.containers[0].volumeMounts=[{}],
  s=>s.containers[0].env=[{name:"drift"}],s=>s.containers[0].resources={requests:{cpu:"1"}},s=>s.containers.push({})]){
  const copy=structuredClone(admitted);change(copy.spec);
  assert.throws(()=>verifyAdmission(template,copy));
 }
});
test("rollback of newly created resources checks identity and reverses creation order",()=>{
 const {cleanup,verifyAddition}=require("./CallbackRehearsal.cjs");
 const rows=fixtures().map(({before})=>({...before,kind:"NetworkPolicy",spec:{egress:[]}}));
 const read=(kind,name)=>rows.find(o=>o.kind===kind&&o.metadata.name===name);
 const result=cleanup(rows,read);
 assert.equal(result.length,4);
 assert.equal(result[0].name,"platform-tenant");
 assert.deepEqual(result[0].preconditions,{uid:"platform-tenant-1",resourceVersion:"20"});
 const injected=structuredClone(rows[0]);
 injected.spec.egress.push({});
 assert.throws(()=>verifyAddition(rows[0],injected));
 assert.throws(()=>cleanup(rows,()=>injected));
 const replacement=structuredClone(rows[0]);replacement.metadata.uid="replacement";
 assert.throws(()=>cleanup([rows[0]],()=>replacement));
});
