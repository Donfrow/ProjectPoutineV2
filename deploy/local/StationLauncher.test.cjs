"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const {randomUUID}=require("node:crypto"),fs=require("node:fs"),path=require("node:path");
const L=require("./StationLauncher.cjs"),G=require("./StationGeneration.cjs");
const {drained,retirement,scan,publish,tables}=require("./Recover-StationLaunchers.cjs");
const source=require("../../build_docs_v2/evidence/freeswitch-v1/qualification.json").stations;
const {stations}=source;
test("all dependent writers including new logins are fenced for a replacement",()=>{
 const queried=Array.from(drained(source).matchAll(/FROM (v2_\w+\.\w+)/g),m=>m[1]);
 assert.ok(queried.includes("v2_identity.sessions"));
 assert.deepEqual([...tables].sort(),[...new Set(queried)].sort());
});
const intent={baseline:G.baseline,service:G.service,recoveryID:randomUUID(),host:L.inventory([]),
 parents:stations.map(({launcherUID},i)=>({uid:launcherUID,resourceVersion:String(i+1)}))};
function pod(index,next=false){
 const r=stations[index],body=L.admitted(r,next?intent.recoveryID:null);
 Object.assign(body.metadata,{uid:next?randomUUID():r.launcherUID,resourceVersion:String(index+1)});
 const failed={terminated:{reason:"Unknown",exitCode:255,finishedAt:"2026-12-24T16:19:13Z",containerID:"containerd://"+"a".repeat(64)}};
 body.status={phase:next?"Running":"Failed",
  initContainerStatuses:[{name:"prepare",imageID:L.publisher,restartCount:0,state:{terminated:{exitCode:0}}}],
  containerStatuses:body.spec.containers.map(c=>({name:c.name,imageID:c.image,restartCount:0,ready:next,state:next?{running:{}}:failed}))};
 return body;
}
test("the prior template and terminal signature must match in full",()=>{
 const pods=stations.map((_,i)=>pod(i));
 assert.deepEqual(scan(source,null,[],pods).entries.map(e=>e.state),Array(5).fill("terminal"));
 for(const mutate of [
  p=>p.metadata.uid=randomUUID(),p=>p.metadata.ownerReferences=[{}],p=>p.metadata.deletionTimestamp="today",
  p=>p.spec.containers[0].command=["/entry"],p=>p.spec.automountServiceAccountToken=true,
  p=>p.spec.containers[1].securityContext.allowPrivilegeEscalation=true,
  p=>p.spec.containers[0].volumeMounts[1].readOnly=false,p=>p.spec.volumes[2].secret.secretName="another",
  p=>p.spec.initContainers[0].image=L.actor,p=>p.spec.nodeName="another",p=>p.spec.hostNetwork=true,
  p=>p.status.phase="Running",p=>p.status.containerStatuses[1].restartCount=1,
  p=>p.status.containerStatuses[0].state.terminated.finishedAt="2026-12-25T00:00:00Z",
  p=>p.status.containerStatuses[1].state.terminated.exitCode=0
 ]){
  const p=pod(0);mutate(p);
  assert.throws(()=>scan(source,null,[],[p,...pods.slice(1)]));
 }
 assert.throws(()=>scan(source,null,[],pods.slice(1)));
});
test("resume only the issued slot, with one gap at most and no workload drift",()=>{
 for(let i=0;i<5;i++){
  const prior=stations.map((_,j)=>pod(j,j<i)),issued=prior.map((_,j)=>j<=i);
  const gap=prior.filter((_,j)=>j!==i);
  assert.equal(scan(source,intent,issued,prior).entries[i].state,"terminal");
  assert.equal(scan(source,intent,issued,gap).entries[i].state,"absent");
  assert.throws(()=>scan(source,intent,issued.slice(0,i),gap));
  assert.throws(()=>scan(source,intent,issued,gap.slice(1)));
  const changed=structuredClone(prior);
  changed[i].metadata.resourceVersion="303";
  assert.throws(()=>scan(source,intent,issued,changed));
  assert.throws(()=>scan(source,{...intent,host:"0".repeat(64)},issued,prior));
  prior[i]=pod(i,true);
  assert.equal(scan(source,intent,issued,prior).entries[i].state,"ready");
  assert.throws(()=>scan(source,{...intent,recoveryID:randomUUID()},issued,prior));
  assert.throws(()=>scan(source,intent,issued.slice(0,i),prior));
 }
 const outOfOrder=stations.map((_,i)=>pod(i,i===1));
 assert.throws(()=>scan(source,intent,[true,true],outOfOrder));
});
test("an idle database without all six retired predecessors cannot authorize recovery",()=>{
 assert.equal(G.digest(source),G.baseline);
 assert.match(drained(source),/retired_at IS NOT NULL AND drained_at IS NOT NULL\)=6 AND NOT EXISTS/);
 assert.equal(retirement("t|t"),true);
 assert.equal(retirement("f|t",true),false);
 for(const state of ["f|t","f|f","t|f","t","t|t|t",""])assert.throws(()=>retirement(state));
 const changed=structuredClone(source);
 changed.stations[0].tenant=randomUUID();
 assert.throws(()=>drained(changed));
});
test("an additional policy, service or broad selection cannot expose any sleeping actor",()=>{
 const platform={matchLabels:{"app.kubernetes.io/name":"platform-tenant","projectpoutine.version":"v2"}};
 const sw={matchLabels:{"app.kubernetes.io/name":"voice-switch","projectpoutine.version":"v2"}};
 const ports=[{protocol:"TCP",port:9443}];
 const policy=(name,podSelector,rules={},policyTypes=["Ingress","Egress"])=>({metadata:{name},spec:{podSelector,policyTypes,...rules}});
 const policies=[policy("default-deny",{}),policy("voice-switch",sw),policy("voice-switch-ingress-client",sw,
   {egress:[{ports,to:[{podSelector:platform}]}]},["Egress"])];
 for(const r of stations){
  const selector={matchLabels:L.template(r).metadata.labels};
  policies.push(policy(r.name,selector,{egress:[{ports,to:[{podSelector:platform}]}]}));
  policies.push(policy(r.name+"-ingress",platform,{ingress:[{ports,from:[{podSelector:selector}]}]},["Ingress"]));
 }
 L.isolation(source,policies,[]);
 for(const selector of [{},{matchExpressions:[{key:"projectpoutine.station-enrollment",operator:"Exists"}]},
  {matchLabels:{"projectpoutine.callback-replacement":stations[2].scope}}]){
  assert.throws(()=>L.isolation(source,[...policies,policy("extra",selector)],[]));
 }
 assert.throws(()=>L.isolation(source,policies,[{spec:{selector:{"projectpoutine.station-enrollment":"launcher"}}}]));
 assert.throws(()=>L.isolation(source,policies.slice(0,-1),[]));
});
test("one immutable successor receipt keeps original issuer, secret, leaf and actor bindings",()=>{
 const c1={voice:{pod:randomUUID()},pod:randomUUID()},ids=stations.map(()=>randomUUID());
 const before=structuredClone(source),now=new Date().toISOString();
 const result=G.successor(source,c1,intent,ids,now);
 assert.equal(result.voiceUID,c1.voice.pod);
 for(const [i,r] of result.stations.entries()){
  assert.deepEqual(r,{...stations[i],predecessorUID:stations[i].launcherUID,launcherUID:ids[i]});
 }
 assert.deepEqual(source,before);
 for(const invalid of [ids.slice(1),[ids[2],...ids.slice(1)],[stations[4].launcherUID,...ids.slice(1)],[c1.voice.pod,...ids.slice(1)]]){
  assert.throws(()=>G.successor(source,c1,intent,invalid,now));
 }
 for(const changed of [{service:"changed"},{baseline:"changed"},{parents:intent.parents.slice(1)}]){
  assert.throws(()=>G.successor(source,c1,{...intent,...changed},ids,now));
 }
});
test("a racing publisher cannot truncate a journal or receipt",t=>{
 const cache=path.resolve(__dirname,"../../.cache");
 fs.mkdirSync(cache,{recursive:true});
 const dir=fs.mkdtempSync(path.join(cache,"c7-test-")),file=path.join(dir,"journal");
 t.after(()=>{if(fs.existsSync(file))fs.unlinkSync(file);fs.rmdirSync(dir)});
 publish(file,intent);
 assert.throws(()=>publish(file,{corrupted:true}));
 assert.deepEqual(G.read(file),intent);
 assert.deepEqual(fs.readdirSync(dir),["journal"]);
});
