"use strict";
// C7. One successor for the five commissioned, dormant launchers. This
// generation never issues new identities or alters a historical receipt.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {createHash}=require("node:crypto");
const digest=x=>createHash("sha256").update(JSON.stringify(x)).digest("hex");
const baseline="6aef5c2eac0114dc8539d0e9f3f842794345c57fb49aa873bf01c45b1f7e326f";
const service="91a0cee01b9a213d6eeaa37c7bd8b1ba3926c4856bd34170c3f8e839557b24f5";
const uuid=/^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$/;
const cache=path.resolve(__dirname,"../../bin/projectpoutine-v2");
const pending=path.join(cache,"fs-c7-intent.json"),accepted=path.join(cache,"fs-c7-stations.json");
const marker=i=>pending+"."+i,completed=i=>marker(i)+".uid";
function read(file){
 assert.ok(fs.lstatSync(file).isFile(),"unexpected receipt type");
 return JSON.parse(fs.readFileSync(file,"utf8").replace(/^\uFEFF/,""));
}
function commissioned(){
 const source=read(path.join(cache,"fs-v1-stations.json"));
 const c1=read(path.join(cache,"callback-c1/accepted.json"));
 assert.equal(digest(source),baseline,"unexpected station commissioning receipt");
 assert.equal(digest(c1),service,"unexpected C1 installation generation");
 return {source,c1};
}
function validIntent(intent,source){
 assert.equal(intent.baseline,baseline);
 assert.equal(intent.service,service);
 assert.match(intent.recoveryID,uuid);
 assert.match(intent.host,/^[a-f0-9]{64}$/);
 assert.equal(intent.parents.length,source.stations.length);
 for(const [i,r] of source.stations.entries()){
  const p=intent.parents[i];
  assert.equal(p.uid,r.launcherUID);
  assert.match(p.resourceVersion,/^[1-9][0-9]*$/);
 }
}
function successor(source,c1,intent,ids,at){
 validIntent(intent,source);
 assert.equal(new Date(at).toISOString(),at);
 assert.equal(ids.length,source.stations.length);
 const seen=new Set([c1.voice.pod,c1.pod,...source.stations.map(r=>r.launcherUID)]);
 const stations=source.stations.map((r,i)=>{
  const uid=ids[i];
  assert.match(uid,uuid);
  assert.ok(!seen.has(uid),"reused station UID");
  seen.add(uid);
  return {...r,predecessorUID:r.launcherUID,launcherUID:uid};
 });
 return {mode:"Recover",at,voiceUID:c1.voice.pod,prior:baseline,service,intent:digest(intent),stations};
}
function current(){
 if(!fs.existsSync(accepted)){
  assert.ok(!fs.existsSync(pending),"Unverified station replacement. Finish guarded recovery.");
  const source=read(path.join(cache,"fs-v1-stations.json"));
  assert.equal(digest(source),baseline,"unexpected station commissioning receipt");
  return source;
 }
 const {source,c1}=commissioned();
 const record=read(accepted);
 const intent=read(pending);
 const ids=source.stations.map((_,i)=>{
  assert.deepEqual(read(marker(i)),{intent:digest(intent),index:i});
  return read(completed(i));
 });
 const expected=successor(source,c1,intent,ids,record.at);
 assert.deepEqual(record,expected,"successor receipt drift");
 return record;
}
module.exports={cache,pending,accepted,marker,completed,read,baseline,service,digest,commissioned,validIntent,successor,current};
