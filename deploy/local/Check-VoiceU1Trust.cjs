"use strict";
// Public certificates only. No changes to secrets, pods, workloads or plans.
const assert=require("node:assert/strict");
const {X509Certificate}=require("node:crypto");
const {k,sql,hash}=require("./Release-State.cjs");
const {names}=require("./FreeSwitchTopology.cjs");
const launchers=require("./StationLauncher.cjs"),generation=require("./StationGeneration.cjs");
const get=(...args)=>JSON.parse(k(["get",...args,"-o","json"]));
let phase="scope";
const expiry=c=>new Date(c.validTo).toISOString();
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
 for(const cert of [c,ca])assert.ok(Date.parse(cert.validFrom)<=Date.now() && Date.now()<Date.parse(cert.validTo));
}
function mounted(pod,actor,location,cert,empty){
 const script='set -eu; '+(empty?'test ! -e /station-enrollment-plan/plan.json; test ! -L /station-enrollment-plan/plan.json; ':'')+'sha256sum '+location+'/tls.crt';
 const digest=k(["exec",pod,"-c",actor,"--","/bin/sh","-ec",script]).split(/\s+/)[0];
 assert.equal(digest,hash(cert.pem));
}
// Check the effective mounts, identities and empty directories. No key or
// plan contents leave the containers.
function emptyLauncher(name){
 const script=`set -eu
test ! -e /voice-runtime
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
cd /station-enrollment-plan
for item in * .[!.]* ..?*; do test ! -e "$item" && test ! -L "$item" || exit 1; done
`;
 const actor=script+`test "$(id -u):$(id -g)" = 65547:65532
for dir in /station-enrollment-plan /station-enrollment-tls; do
 test "$(stat -c '%u:%g:%a' "$dir")" = 65532:65532:2750
 awk -v p="$dir" '$5==p && $6~/^ro,/ {found=1} END{exit !found}' /proc/self/mountinfo
done
for leaf in ca.crt tls.crt tls.key; do
 file="/station-enrollment-tls/$leaf"
 test -f "$file"
 test ! -L "$file"
 test "$(stat -c '%u:%g:%a:%h' "$file")" = 65532:65532:440:1
done`;
 const publisher=script+'test "$(id -u):$(id -g)" = 65532:65532 && test ! -e /station-enrollment-tls';
 for(const [container,command] of [["station-enrollment",actor],["station-plan-publisher",publisher]]){
  k(["exec",name,"-c",container,"--","/bin/sh","-ec",command]);
 }
}
function inspect(receipt,certificatesOnly=false){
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
 let recoveryID;
 if(receipt.mode==="Recover"){
  assert.equal(receipt.voiceUID,p.metadata.uid);
  const intent=generation.read(generation.pending);
  assert.equal(generation.digest(intent),receipt.intent);
  recoveryID=intent.recoveryID;
 }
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
 launchers.isolation(receipt,policies,get("services").items,[p]);
 const leaves=new Set(),stations=[];
 for(const r of receipt.stations){
  phase="launcher-"+r.scope;
  const pins=get("configmap",r.name),t=trust(r.name);
  const labels=launchers.template(r).metadata.labels;
  for(const [label,value] of Object.entries(labels))assert.equal(pins.metadata.labels[label],value);
  // A failed pod has no readable mounts. The recovery preflight checks
  // its terminal status, template and retired memory volumes separately.
  if(!certificatesOnly){
   const pod=get("pod",r.name);
   assert.equal(pod.metadata.uid,r.launcherUID);
   launchers.exact(pod,r,recoveryID);
   assert.equal(pod.status.phase,"Running");
   assert.equal(pod.status.containerStatuses.length,2);
   for(const c of pod.spec.containers){
    const s=pod.status.containerStatuses.find(s=>s.name===c.name);
    assert.ok(s.ready&&s.state.running&&s.imageID===c.image&&s.restartCount===0);
   }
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
  if(!certificatesOnly){
   mounted(r.name,"station-enrollment","/station-enrollment-tls",t,true);
   emptyLauncher(r.name);
  }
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
  if(Date.parse(c.validTo)<=Date.now())expired++;
 }
 phase="recheck";
 assert.equal(get("pod",p.metadata.name).metadata.uid,p.metadata.uid);
 idle();
 return {ok:true,at:new Date().toISOString(),serving,stations,plans:certificatesOnly?null:0,liveArms:0,inactiveStationCertificates:{publicLeaves,expired}};
}
if(require.main!==module)module.exports={inspect,emptyLauncher};
else try{console.log(JSON.stringify(inspect(generation.current())))}
catch(err){console.error(JSON.stringify({ok:false,phase,location:err.stack?.split("\n").find(x=>x.includes("Check-VoiceU1Trust.cjs:"))?.match(/cjs:(\d+)/)?.[1]}));process.exitCode=1}
