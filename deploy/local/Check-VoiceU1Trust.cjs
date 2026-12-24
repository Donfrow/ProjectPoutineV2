"use strict";
// Public certificates only. No changes to secrets, pods, workloads or plans.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {X509Certificate}=require("node:crypto");
const {k,sql,cache,hash}=require("./Release-State.cjs");
const {names}=require("./FreeSwitchTopology.cjs");
const get=(...args)=>JSON.parse(k(["get",...args,"-o","json"]));
const receipt=JSON.parse(fs.readFileSync(path.join(cache,"fs-v1-stations.json"),"utf8").replace(/^\uFEFF/,""));
let phase="scope";
const now=Date.now(),expiry=c=>new Date(c.validTo).toISOString();
function publicCert(value){
 const b=Buffer.from(value,"base64");
 return {pem:b,c:new X509Certificate(b)};
}
function trust(name){
 const fields=k(["get","secret",name,"-o","jsonpath={.metadata.uid}|{.immutable}|{.metadata.labels.projectpoutine\\.callback-replacement}|{.metadata.labels.projectpoutine\\.callback-tenant}|{.data.tls\\.crt}|{.data.ca\\.crt}"]).split("|");
 assert.equal(fields.length,6);
 const [uid,immutable,scope,tenant,leaf,ca]=fields;
 return {uid,immutable,scope,tenant,...publicCert(leaf),ca:publicCert(ca).c};
}
function check(c,ca,dns,purpose){
 assert.equal(c.subjectAltName,"DNS:"+dns);
 assert.deepEqual(c.keyUsage,["1.3.6.1.5.5.7.3."+purpose]);
 assert.ok(!c.ca&&ca.ca&&c.checkIssued(ca)&&c.verify(ca.publicKey));
 for(const cert of [c,ca])assert.ok(Date.parse(cert.validFrom)<=now && now<Date.parse(cert.validTo));
}
function mounted(pod,actor,location,cert,empty){
 const script='set -eu; '+(empty?'test ! -e /station-enrollment-plan/plan.json; test ! -L /station-enrollment-plan/plan.json; ':'')+'sha256sum '+location+'/tls.crt';
 const digest=k(["exec",pod,"-c",actor,"--","/bin/sh","-ec",script]).split(/\s+/)[0];
 assert.equal(digest,hash(cert.pem));
}
function main(){
 assert.equal(k(["config","current-context"]),"k3d-projectpoutine-v2-dev");
 assert.equal(k(["config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"]),"https://127.0.0.1:26472");
 assert.equal(get("namespace","projectpoutine-v2").metadata.labels["projectpoutine.version"],"v2");
 assert.deepEqual(receipt.stations.map(r=>r.name),names);
 phase="dormant";
 const idle=()=>assert.equal(sql("SELECT (SELECT system_identifier FROM pg_control_system()),(SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained),(SELECT count(*) FROM v2_voice.callback_local_station_native_arms WHERE witness_report_until>clock_timestamp()),(SELECT count(*) FROM v2_voice.callback_local_deferral_due)"),"7714077369538420775|0|0|0");
 idle();
 phase="switch";
 const list=get("pod","-l","app.kubernetes.io/name=voice-switch").items;
 assert.equal(list.length,1);
 const p=list[0];
 assert.equal(p.spec.nodeName,"k3d-projectpoutine-v2-dev-server-0");
 assert.ok(!p.metadata.deletionTimestamp&&p.status.containerStatuses.length===27&&p.status.containerStatuses.every(c=>c.ready));
 assert.ok(p.status.initContainerStatuses.length===6&&p.status.initContainerStatuses.every(c=>c.state.terminated?.exitCode===0));
 const serving={};
 const server=trust("voice-ingress-server");
 check(server.c,server.ca,"voice-ingress.projectpoutine-v2.svc.cluster.local",1);
 serving.server=expiry(server.c);
 for(const [alias,actor,dns,dir] of [["client","voice-observer","voice-switch","/voice-ingress-tls"],["browser","voice-browser","voice-browser","/voice-browser-tls"]]){
  phase="serving-"+alias;
  const t=trust("voice-ingress-"+alias);
  assert.equal(t.ca.fingerprint256,server.ca.fingerprint256);
  check(t.c,t.ca,dns+".projectpoutine-v2.internal",2);
  mounted(p.metadata.name,actor,dir,t,false);
  serving[alias]=expiry(t.c);
 }
 phase="launcher-policy";
 const policies=get("networkpolicy").items;
 const platform={matchLabels:{"app.kubernetes.io/name":"platform-tenant","projectpoutine.version":"v2"}};
 const ports=[{protocol:"TCP",port:9443}],leaves=new Set(),stations=[];
 for(const r of receipt.stations){
  phase="launcher-"+r.scope;
  const pod=get("pod",r.name),pins=get("configmap",r.name),t=trust(r.name);
  const labels={"app.kubernetes.io/name":r.name,"projectpoutine.callback-replacement":r.scope,"projectpoutine.callback-tenant":r.tenant,"projectpoutine.station-enrollment":"launcher","projectpoutine.version":"v2"};
  assert.equal(pod.metadata.uid,r.launcherUID);
  assert.equal(pod.spec.nodeName,p.spec.nodeName);
  assert.equal(pod.spec.automountServiceAccountToken,false);
  assert.ok(!pod.metadata.deletionTimestamp&&!pod.spec.hostNetwork&&!pod.spec.hostPID&&!pod.spec.hostIPC);
  assert.equal(pod.spec.volumes.find(v=>v.name==="launcher-identity").secret.secretName,r.name);
  for(const [label,value] of Object.entries(labels)){
   assert.equal(pod.metadata.labels[label],value);
   assert.equal(pins.metadata.labels[label],value);
  }
  assert.equal(pod.spec.containers.length,2);
  for(const c of pod.spec.containers){
   assert.deepEqual(c.command,["/bin/sleep","infinity"]);
   assert.ok(!c.args?.length&&!c.env?.length);
   const s=pod.status.containerStatuses.find(s=>s.name===c.name);
   assert.ok(s.ready&&s.imageID===c.image&&s.restartCount===0);
   if(c.name==="station-enrollment")assert.ok(c.volumeMounts.length===2&&c.volumeMounts.every(v=>v.readOnly));
   else assert.ok(c.name==="station-plan-publisher"&&c.volumeMounts.length===1&&c.volumeMounts[0].name==="plan");
  }
  assert.equal(t.uid,r.credentialSecretUID);
  assert.equal(t.scope,r.scope);assert.equal(t.tenant,r.tenant);
  assert.equal(t.immutable,"true");assert.equal(pins.immutable,true);
  assert.equal(pins.metadata.uid,r.trustConfigMapUID);
  assert.equal(t.ca.fingerprint256,server.ca.fingerprint256);
  check(t.c,new X509Certificate(pins.data["client-ca.crt"]),"callback-station-enrollment.projectpoutine-v2.internal",2);
  assert.equal(Date.parse(t.c.validTo),Date.parse(r.expires));
  for(const [name,cert] of [["client",t.c],["server",server.c]]){
   assert.equal(hash(cert.raw),r[name+"Leaf"]);
   assert.equal(hash(cert.raw),pins.data[name+"-leaf.sha256"]);
  }
  leaves.add(hash(t.c.raw));
  const selector={matchLabels:labels};
  assert.deepEqual(policies.find(v=>v.metadata.name===r.name).spec,{podSelector:selector,egress:[{ports,to:[{podSelector:platform}]}],policyTypes:["Ingress","Egress"]});
  assert.deepEqual(policies.find(v=>v.metadata.name===r.name+"-ingress").spec,{podSelector:platform,ingress:[{ports,from:[{podSelector:selector}]}],policyTypes:["Ingress"]});
  mounted(r.name,"station-enrollment","/station-enrollment-tls",t,true);
  stations.push({scope:r.scope,expires:expiry(t.c)});
 }
 assert.equal(leaves.size,5);
 phase="retired-clients";
 const dormant=new Set(p.spec.volumes.map(v=>v.secret?.secretName).filter(n=>n&&/^callback-station-/.test(n)));
 let publicLeaves=0,expired=0;
 for(const name of dormant){
  const b64=k(["get","secret",name,"-o","jsonpath={.data.tls\\.crt}"]);
  if(!b64)continue;
  const {c}=publicCert(b64);
  publicLeaves++;
  if(Date.parse(c.validTo)<=now)expired++;
 }
 phase="recheck";
 assert.equal(get("pod",p.metadata.name).metadata.uid,p.metadata.uid);
 idle();
 console.log(JSON.stringify({ok:true,at:new Date().toISOString(),serving,stations,plans:0,liveArms:0,inactiveStationCertificates:{publicLeaves,expired}}));
}
try{main()}catch(err){console.error(JSON.stringify({ok:false,phase,location:err.stack?.split("\n").find(x=>x.includes("Check-VoiceU1Trust.cjs:"))?.match(/cjs:(\d+)/)?.[1]}));process.exitCode=1}
