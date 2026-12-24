"use strict";
// Admission only. There is deliberately no write mode. Never print controller
// bodies, IP addresses, environment values or credential material.
const assert=require("node:assert/strict"),fs=require("node:fs");
const {randomUUID}=require("node:crypto");
const S=require("./Release-State.cjs"),pkg=require("./CallbackPackage.cjs");
const order=["history-projector","history-relay","voice-switch","platform-tenant"];
const hash=o=>S.hash(JSON.stringify(o));
function fence(current,expected) {
 for(const key of ["namespace","name","uid","resourceVersion"]){
  assert.ok(expected.metadata[key]);
  assert.equal(current.metadata[key],expected.metadata[key]);
 }
 assert.ok(!current.metadata.deletionTimestamp);
 assert.equal(hash(current.spec),hash(expected.spec));
}
function complete(d) {
 const {metadata:m,spec:s,status:x}=d;
 assert.equal(x.observedGeneration,m.generation);
 assert.equal(s.strategy.type,"Recreate");
 assert.equal(s.replicas,1);
 for(const key of ["replicas","readyReplicas","availableReplicas","updatedReplicas"]) assert.equal(x[key],1);
 assert.ok(!x.unavailableReplicas);
}
// Only return a compensation sequence when every observed controller matches
// its exact stage. Concurrent edits require reconciliation instead of overwrite.
function rollback(pairs,applied,read) {
 assert.ok(applied.length<=pairs.length);
 const restore=[];
 for(const [index,{before,after}] of pairs.entries()){
  const actual=read(before.metadata.name);
  if(index>=applied.length){fence(actual,before);continue}
  const written=applied[index];
  assert.equal(written.metadata.uid,before.metadata.uid);
  assert.notEqual(written.metadata.resourceVersion,before.metadata.resourceVersion);
  assert.equal(hash(written.spec),hash(after.spec));
  fence(actual,written);
  restore.unshift({...actual,spec:structuredClone(before.spec)});
 }
 return restore;
}
function exercise(pairs){
 for(let stop=0;stop<=pairs.length;stop++){
  const applied=pairs.slice(0,stop).map(({after})=>{
   const d=structuredClone(after);d.metadata.resourceVersion="simulated-"+randomUUID();return d;
  });
  const state=new Map(pairs.map(({before},i)=>[before.metadata.name,applied[i]??before]));
  for(const d of rollback(pairs,applied,n=>state.get(n)))state.set(d.metadata.name,d);
  for(const {before} of pairs)assert.deepEqual(state.get(before.metadata.name).spec,before.spec);
 }
}
function verifyAdmission(expected,admitted,path="") {
 if(expected===false&&admitted===undefined&&/^\/spec\/(initContainers|containers)\/\d+\/volumeMounts\/\d+\/readOnly$/.test(path))return;
 if(Array.isArray(expected)){
  if(expected.length===0&&admitted===undefined&&path.endsWith("/env"))return;
  assert.ok(Array.isArray(admitted)&&expected.length===admitted.length,"array mutation "+path);
  expected.forEach((v,i)=>verifyAdmission(v,admitted[i],path+"/"+i));
 } else if(expected&&typeof expected==="object"){
  assert.ok(admitted&&typeof admitted==="object"&&!Array.isArray(admitted),"object mutation "+path);
  for(const [k,v] of Object.entries(expected))verifyAdmission(v,admitted[k],path+"/"+k);
  for(const key of Object.keys(admitted)){
   if(Object.hasOwn(expected,key))continue;
   const field=path+"/"+key;
   const value=admitted[key];
   if(/^\/spec\/(initContainers|containers)\/\d+$/.test(path)){
    if(key==="terminationMessagePath"&&value==="/dev/termination-log")continue;
    if(key==="terminationMessagePolicy"&&value==="File")continue;
    if(key==="resources"&&JSON.stringify(value)==="{}")continue;
   }
   throw Error("unexpected admission field "+field);
  }
 } else assert.ok(expected===admitted,"field mutation "+path);
}
function verifyAddition(o,result){
 assert.equal(result.metadata.name,o.metadata.name);
 assert.equal(result.metadata.namespace,o.metadata.namespace);
 assert.equal(result.kind,o.kind);
 assert.deepEqual(result.metadata.labels,o.metadata.labels);
 const spec=structuredClone(result.spec);
 if(o.kind==="Deployment"){
  assert.equal(spec.replicas,0);
  assert.deepEqual(spec.strategy,{type:"Recreate"});
  assert.deepEqual(spec.selector,o.spec.selector);
  const expected=structuredClone(o.spec.template);
  const pod=expected.spec;
  pod.dnsPolicy??="ClusterFirst";
  pod.schedulerName??="default-scheduler";
  pod.restartPolicy??="Always";
  pod.containers[0].readinessProbe.successThreshold??=1;
  verifyAdmission(expected,spec.template);
 }else if(o.kind==="Service"){
  assert.equal(spec.type,"ClusterIP");
  assert.ok(!spec.externalIPs&&!spec.externalName&&!spec.loadBalancerIP);
  assert.deepEqual(spec.ports,o.spec.ports);
  assert.deepEqual(spec.selector,o.spec.selector);
  assert.equal(spec.sessionAffinity,"None");
 }else{
  assert.equal(o.kind,"NetworkPolicy");
  for(const k of ["ingress","egress"]){
   if(spec[k]===undefined&&Array.isArray(o.spec[k])&&!o.spec[k].length&&o.spec.policyTypes.includes(k==="ingress"?"Ingress":"Egress"))spec[k]=[];
  }
  verifyAdmission(o.spec,spec);
 }
}
function cleanup(created,read){
 return [...created].reverse().map(o=>{
  const actual=read(o.kind,o.metadata.name);
  assert.equal(actual.kind,o.kind);
  fence(actual,o);
  const {name,uid,resourceVersion}=actual.metadata;
  return {kind:o.kind,name,preconditions:{uid,resourceVersion}};
 });
}
function admission(action,obj) {
 assert.ok(["replace","create"].includes(action));
 return JSON.parse(S.k([action,"--dry-run=server","--validate=strict","-f","-","-o","json"],JSON.stringify(obj)));
}
function baseline(d){
 const copy=structuredClone(d);
 delete copy.status;delete copy.metadata.managedFields;
 if(copy.metadata.annotations)delete copy.metadata.annotations["kubectl.kubernetes.io/last-applied-configuration"];
 return copy;
}
function rehearse(input,sample=false){
 S.guard();
 const schema=input.connectedV2?require("./CallbackC28Retry.cjs").main("status"):require("./CallbackC27.cjs").main("status");
 require("./Install-CallbackService.cjs").verifyEnrollmentHost();
 const read=name=>JSON.parse(S.k(["get","deployment",name,"-o","json"]));
 const before=order.map(read);
 before.forEach(complete);
 const {items,refs}=pkg.assemble(input,sample);
 const additions=items.filter(o=>!order.includes(o.metadata.name));
 assert.equal(additions.length,6);
 const created=additions.map(o=>{
  const result=admission("create",o);
  verifyAddition(o,result);
  result.metadata.uid=randomUUID();
  result.metadata.resourceVersion="simulated-"+randomUUID();
  return result;
 });
 for(let stop=1;stop<=created.length;stop++){
  const rows=created.slice(0,stop);
  assert.equal(cleanup(rows,(kind,name)=>rows.find(o=>o.kind===kind&&o.metadata.name===name)).length,stop);
 }
 const pairs=before.map(d=>{
  const candidate=items.find(o=>o.metadata.name===d.metadata.name);
  fence({...candidate,spec:{...candidate.spec,template:d.spec.template}},d);
  const after=admission("replace",candidate);
  assert.equal(after.metadata.uid,d.metadata.uid);
  assert.notEqual(hash(after.spec.template),hash(d.spec.template));
  verifyAdmission(candidate.spec.template,after.spec.template);
  const restored=admission("replace",baseline(d));
  assert.deepEqual(restored.spec,d.spec);
  return {before:d,after};
 });
 exercise(pairs);
 before.forEach(d=>fence(read(d.metadata.name),d));
 return {at:new Date(),schema: schema.sha256,mode:"server dry run",applied:false,images:refs,additions:additions.length,
  controllers:pairs.map(({before,after})=>({name:before.metadata.name,uid:before.metadata.uid,
  predecessor:hash(before.spec.template),admitted:hash(after.spec.template)})),restoration:"predecessor admitted",simulatedFailurePoints:pairs.length+1+created.length};
}
module.exports={verifyAddition,cleanup,verifyAdmission,fence,complete,rollback,exercise,rehearse};
if(require.main===module)try{
 assert.equal(process.argv.length,3);
 const sample=process.argv[2]==="--isolated-input";
 const input=sample?{connectedV2:true,profile:{tenant:"52635290-5fac-403d-a9ec-3d0fba9ad897",runtime:"a16590e0-d0a2-412b-bdd0-5fddfa3dda13",
 adapterBoot:randomUUID(),station:randomUUID(),target:"sip:1234@192.168.99.2:5060"},binding:randomUUID(),rtpMin:30000,rtpMax:30007}:
 JSON.parse(fs.readFileSync(process.argv[2],"utf8"));
 console.log(JSON.stringify({...rehearse(input,sample),sample}));
}catch(e){console.error("Callback rehearsal refused",e.stack?.match(/\w+\.cjs:\d+/g),e.message?.startsWith("kubectl")?e.message.slice(0,180):/^(unexpected admission field|array mutation|object mutation|field mutation)/.test(e.message)?e.message:"validation failed");process.exitCode=1}

