"use strict";
const fs=require("node:fs"),vm=require("node:vm"),assert=require("node:assert/strict"),{test}=require("node:test");
const source=fs.readFileSync(require("node:path").join(__dirname,"web","app.js"),"utf8");
function setup(){
 let now=Date.parse("2026-12-23T10:00:00Z"),mono=100;
 const date=delta=>new Date(now+delta).toISOString();
 const scope={Date:class extends Date{static now(){return now}},performance:{now:()=>mono},clearTimeout(){},setTimeout(){}};
 scope.appText=source=>source;
 const segment=source.slice(source.indexOf("function callbackBrowserClock("),source.indexOf("function renderAgentCallback("));
 vm.runInNewContext(segment,scope);
 const a={attemptId:"a",interactionId:"i",requestId:"q",revision:3,deadline:date(30000),hardCutoff:mono+30000,answer:true,active:true,peer:{connectionState:"connected",iceConnectionState:"completed"}};
 const r={...a,state:"pending",privateStation:true,extendedPrivate:true,connected:true,readyUntil:date(5000),connectedUntil:date(930000),connectedLeaseId:"83e7027d-8901-4747-9959-eab0053a7330"};
 return {scope,a,r,date,advance:(elapsed,wall=elapsed)=>{mono+=elapsed;now+=wall}};
}
test("connected browser media retains the original identity beyond setup and expires on monotonic time",()=>{
 const {scope,a,r,advance}=setup();
 scope.applyCallbackBrowserMediaLease(a,r);
 advance(51000);
 assert.equal(scope.callbackBrowserReceipt(r,a),true);
 scope.applyCallbackBrowserMediaLease(a,r);
 for(const delta of [{privateStation:false},{extendedPrivate:false},{connected:false},{requestId:"x"},{connectedUntil:a.deadline},{connectedLeaseId:"x"}])
  assert.ok(!scope.callbackBrowserReceipt({...r,...delta},a));
 advance(879000,0);
 assert.ok(!scope.callbackBrowserReceipt(r,a));
 assert.equal(scope.callbackBrowserMediaRemaining(a),0);
});
test("a private lease cannot promote late, change, or exceed its approved horizon",()=>{
 for(const change of [{privateStation:false},{extendedPrivate:false},{connectedUntil:setup().date(930001)}]){
  const {scope,a,r}=setup();
  assert.throws(()=>scope.applyCallbackBrowserMediaLease(a,{...r,...change}));
 }
 const {scope,a,r,advance}=setup();
 advance(5001);
 assert.throws(()=>scope.applyCallbackBrowserMediaLease(a,r));
});

test("agent refresh after setup keeps only the exact connected owner and never sends lease data",async()=>{
 for(const change of [{},{session:{}},{attemptId:"other"},{requestId:"other"},{interactionId:"other"},{revision:4},{connectedLeaseId:"other"}]){
  const {scope,a,r,advance}=setup();
  const session={role:"agent"};
  a.session=session;
  scope.applyCallbackBrowserMediaLease(a,r);
  advance(51000);
  Object.assign(a,change);
  let closed=false;
  a.peer.close=()=>{closed=true};
  const {attemptId,interactionId,requestId,revision,deadline}=r;
  const reservation={attemptId,interactionId,deadline,state:"connected",browser:{active:true,requestId,revision}};
  Object.assign(scope,{session,callbackBrowserAttempt:a,callbackReservation:null,callbackBrowserExpiry:null,
   callbackReserveAttempt:null,callbackCancelAttempt:null,voiceTransferAttempt:null,voiceTransfer:null,
   agentSnapshotPath:()=>"/snapshot",request:async(path,payload)=>{
    if(path==="/snapshot")return {callbackReserved:true};
    if(path.endsWith("/reservation"))return {reservation};
    assert.deepEqual({...payload},{attemptId,interactionId,revision,requestId});
    return r;
   }});
  vm.runInNewContext(source.slice(source.indexOf("function callbackResult("),source.indexOf("function callbackBrowserClock("))+
    source.slice(source.indexOf("async function loadAgentSnapshot("),source.indexOf("async function refreshAgent(")),scope);
  scope.syncAgentCallback(await scope.loadAgentSnapshot());
  assert.equal(closed,Object.keys(change).length>0);
 }
});
