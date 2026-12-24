"use strict";
// Read-only commissioning diagnostics. Passing this check grants no authority.
const assert=require("node:assert/strict");
function evaluate({systemPinned,profile,trust,voice},now=Date.now()){
 const reasons=[],warnings=[];
 if(!systemPinned)reasons.push("system-release-drift");
 if(!profile)reasons.push("station-profile-incomplete");
 if(!voice)reasons.push("voice-release-drift");
 if(!trust.ok||trust.plans!==0||trust.liveArms!==0)reasons.push("trust-or-idle-check-failed");
 if(trust.inactiveStationCertificates?.expired!==0)reasons.push("expired-station-identity");
 const dates=[...Object.values(trust.serving||{}),...(trust.stations||[]).map(s=>s.expires)].map(Date.parse);
 if(dates.length!==8||!dates.every(Number.isFinite))reasons.push("certificate-inventory-incomplete");
 else if(Math.min(...dates)<=now)reasons.push("certificate-expired");
 else if(Math.min(...dates)-now<=7*86400000)warnings.push("certificate-expires-within-seven-days");
 return {reasons,warnings};
}
function main(){
 const S=require("./Release-State.cjs"),C=require("./Release-CallbackC1.cjs");
 const {currentSystem,requireSystem}=require("./FreeSwitchTopology.cjs");
 S.guard();
 const {next,t,v}=C.templates(),accepted=C.current();
 const platform=t.spec.template.spec.containers.find(c=>c.name==="platform");
 const settings={V2_CALLBACK_ENROLLMENT_PROFILE:"installed-local",V2_CALLBACK_ENROLLMENT_PROMOTION_PATHS:"true",
 V2_CALLBACK_BROWSER_BINDING_PROFILE:"installed-local",V2_CALLBACK_BROWSER_ACTIVATION_PROFILE:"installed-local",
 V2_CALLBACK_STATION_ACTIVATION_PROFILE:"installed-local",V2_CALLBACK_ENROLLMENT_TENANT:/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/};
 const missing=Object.entries(settings).filter(([name,want])=>{
  const env=platform.env.filter(e=>e.name===name);
  return env.length!==1||(typeof want==="string"?env[0].value!==want:!want.test(env[0].value));
 }).map(([name])=>name);
 const get=(...args)=>JSON.parse(S.k(["get",...args,"-o","json"]));
 const d=get("deployment","platform-system");
 const pods=get("pods","-l","app.kubernetes.io/name=platform-system").items;
 let systemPinned=true;
 try{requireSystem(d,pods,get("rs",currentSystem.rs))}catch(e){if(!(e instanceof assert.AssertionError))throw e;systemPinned=false}
 const trust=C.run("Check-VoiceU1Trust");
 const profile=!platform.envFrom&&missing.length===0;
 const voice=[[v,next.vt,accepted.voice.pod],[t,next.tt,accepted.pod]].every(([deployment,template,uid])=>{
  const live=get("pods","-l","app.kubernetes.io/name="+deployment.metadata.name).items;
  return live.length===1&&live[0].metadata.uid===uid&&live[0].status.containerStatuses.every(c=>c.ready)
  &&deployment.status.observedGeneration===deployment.metadata.generation&&deployment.status.readyReplicas===1
  &&S.hash(JSON.stringify(deployment.spec.template))===S.hash(JSON.stringify(template));
 });
 const result=evaluate({systemPinned,profile,trust,voice});
 console.log(JSON.stringify({at:new Date().toISOString(),...result,missing,systemGeneration:d.metadata.generation,
 systemExpected:currentSystem.image,systemObserved:d.spec.template.spec.containers.find(c=>c.name==="platform").image,
 tenantAndVoiceMatch:voice,trust}));
 process.exitCode=result.reasons.length?2:result.warnings.length?1:0;
}
module.exports={evaluate};
if(require.main===module)try{main()}catch{console.error("Callback commissioning checks unavailable");process.exitCode=3}
