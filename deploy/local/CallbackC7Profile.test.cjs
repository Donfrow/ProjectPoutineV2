"use strict";
const {test}=require("node:test"),assert=require("node:assert/strict");
const {neutral}=require("./CallbackC7Profile.cjs");
const base=()=>({metadata:{annotations:{
 "projectpoutine.station-completed-no-answer-standby":"333dec1611",
 "projectpoutine.station-replacement":"333dec1611"
}},spec:{containers:[{name:"platform",env:[
 {name:"CALLBACK_LIFECYCLE_DB",valueFrom:{secretKeyRef:{name:"db",key:"lifecycle"}}},
 {name:"V2_CALLBACK_ALERTS",value:"true"}],volumeMounts:[]}],volumes:[]}});
test("C7 preserves the required C1 alert worker setting and rejects overrides",()=>{
 const t=base(),copy=structuredClone(t);
 neutral(t);assert.deepEqual(t,copy);
 for(const value of ["false","1","TRUE",undefined]){
  const changed=base();changed.spec.containers[0].env[1].value=value;assert.throws(()=>neutral(changed));
 }
 for(const name of ["V2_CALLBACK_ALERTS","V2_CALLBACK_ENROLLMENT_PROFILE","VOICE_CALLBACK_BROWSER_PENDING_ENABLED"]){
  const changed=base();changed.spec.containers[0].env.push({name,value:"true"});assert.throws(()=>neutral(changed));
 }
});
test("C7 refuses an active or unknown predecessor, trust mount conflicts and envFrom",()=>{
 for(const mutate of [
  t=>delete t.metadata.annotations["projectpoutine.station-completed-no-answer-standby"],
  t=>t.metadata.annotations["projectpoutine.station-replacement"]="333dec1608",
  t=>t.spec.containers[0].envFrom=[{secretRef:{name:"unreviewed"}}],
  t=>t.spec.containers[0].volumeMounts.push({mountPath:"/callback-station-profile-tls/browser.crt"}),
  t=>t.spec.volumes.push({name:"callback-station-old"})
 ]){const t=base();mutate(t);assert.throws(()=>neutral(t))}
});
