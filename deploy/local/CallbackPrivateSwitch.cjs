"use strict";
// C1 already mounts the U1 survey and private SIP dialplan. Retain the
// immutable XML, validate its exact startup wiring and add a live gate.
const assert=require("node:assert/strict");
const {createHash}=require("node:crypto");
const sha=value=>createHash("sha256").update(value).digest("hex");
const baseline="voice-u1-a7ea3443714c";
const pin="b4aed68d61142535e69b7f053e85a385829b36110fe80826fab36cb0784c54eb";
const commandPin="d8950668233c91ff781c88f16ac67b1d3f2334e85227675a0ff062aeea5cc710";
function checkXML(cm){
 assert.equal(cm.kind,"ConfigMap");assert.equal(cm.apiVersion,"v1");assert.equal(cm.immutable,true);
 assert.equal(cm.metadata.namespace,"projectpoutine-v2");assert.equal(cm.metadata.name,baseline);
 assert.equal(cm.metadata.uid,"ac29ef12-8a6c-468b-a453-d66feb0b9bea");
 assert.ok(!cm.metadata.deletionTimestamp&&!cm.binaryData);
 assert.deepEqual(Object.keys(cm.data),["freeswitch.xml"]);
 const xml=cm.data["freeswitch.xml"];
 assert.equal(sha(xml),pin);
 const profiles=xml.match(/<profile name="[^"]+">[\s\S]*?<\/profile>/g);
 assert.equal(profiles.length,3);
 for(const [name,port,context] of [["voice-callback-station",5074,"voice-callback-station"],["voice-callback-guard",5072,"voice-callback-guard-disabled"]]){
  const profile=profiles.find(s=>s.startsWith('<profile name="'+name+'">'));
  for(const [field,value] of Object.entries({"sip-ip":"127.0.0.1","sip-port":port,"rtp-ip":"127.0.0.1",context,
    "bind-params":"transport=udp","apply-inbound-acl":"loopback.auto","disable-register":"true","disable-transfer":"true"}))
   assert.ok(profile.includes('<param name="'+field+'" value="'+value+'" />'));
 }
 for(const [name,destination,seconds] of [["voice-callback-station",7004,5],["voice-callback-qualification",7006,22]]){
  const zone=xml.match(/<context name="[^"]+">[\s\S]*?<\/context>/g).find(s=>s.startsWith('<context name="'+name+'">'));
  assert.ok(zone.includes('expression="^'+destination+'$"')&&zone.includes('park_timeout='+seconds+':ALLOTTED_TIMEOUT')&&zone.includes('application="park"'));
  if(destination===7006)assert.ok(zone.includes("^v2-callback-recipient$")&&zone.includes('application="sched_hangup"'));
 }
 assert.ok(!xml.includes('<context name="voice-callback-guard-disabled">'));
}
function readiness(runtime,core){
 assert.equal(typeof runtime,"string");
 assert.match(runtime,/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/);
 assert.notEqual(runtime,"00000000-0000-0000-0000-000000000000");
 if(core!==undefined){
  assert.match(core,/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/);
  assert.notEqual(core,"00000000-0000-0000-0000-000000000000");
 }
 return String.raw`set -eu
test "$(id -u):$(id -g)" = 65532:65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test "$(cat /voice-runtime/station-qa-runtime)" = '${runtime}'
test "$(sha256sum /voice-config/freeswitch.xml | cut -d ' ' -f 1)" = '${pin}'
awk '$5 == "/voice-config" && $6 ~ /^ro(,|$)/ { good++ } END { exit good != 1 }' /proc/self/mountinfo
for f in station-qa-key station-qa-runtime; do
 test "$(stat -c '%u:%g:%a' "/voice-runtime/$f")" = 65532:65532:400
done
cli=/opt/freeswitch/bin/fs_cli
${core===undefined?"":`test "$("$cli" -n -x 'global_getvar core_uuid' voice-switch)" = '${core}'\n`}status=$("$cli" -n -x status voice-switch)
printf '%s\n' "$status" | grep -Eq 'session\(s\) per Sec out of max 3,'
printf '%s\n' "$status" | grep -Eq '^8 session\(s\) max$'
profiles=$("$cli" -n -x 'sofia status' voice-switch)
printf '%s\n' "$profiles" | awk '
 $1=="voice-switch" && $2=="profile" && $3 ~ /@127\.0\.0\.1:5060$/ && $4=="RUNNING" { ordinary++ }
 $1=="voice-callback-guard" && $2=="profile" && $3 ~ /@127\.0\.0\.1:5072(;transport=udp)?$/ && $4=="RUNNING" { guard++ }
 $1=="voice-callback-station" && $2=="profile" && $3 ~ /@127\.0\.0\.1:5074(;transport=udp)?$/ && $4=="RUNNING" { station++ }
 $2=="profile" && $1 !~ /^[0-9]+$/ { profiles++ }
 END { exit !(ordinary==1 && guard==1 && station==1 && profiles==3) }'
awk '$2=="0100007F:13D0" { guard++ } $2=="0100007F:13D2" { station++ }
 $2 ~ /:(13D0|13D2)$/ && $2 !~ /^0100007F:/ { bad++ }
 END { exit !(guard==1 && station==1 && !bad) }' /proc/net/udp
awk '$2 ~ /:(13D0|13D2)$/ { bad++ } END { exit bad!=0 }' /proc/net/tcp /proc/net/tcp6 /proc/net/udp6`;
}
function prepare(p,cm,runtime,successor){
 checkXML(cm);
 const sw=p.containers.find(c=>c.name==="voice-switch");
 assert.equal(sw.image,"docker.io/projectpoutine-v2/voice@sha256:dbe3d8312690e73c5a8acc8d9fc777fb4ef34e54ff8de226604cb3dbac5ba236");
 assert.deepEqual(sw.command,["/bin/sh","-ec"]);
 assert.equal(sw.args.length,1);
 assert.equal(sha(sw.args[0]),commandPin);
 assert.ok(sw.args[0].includes("export POUTINE_STATION_FIXTURE=1")&&sw.args[0].includes("export POUTINE_STATION_KEY_FILE=/voice-runtime/station-qa-key"));
 assert.deepEqual(p.volumes.find(v=>v.name==="config").configMap,{name:baseline,defaultMode:420});
 assert.deepEqual(p.volumes.find(v=>v.name==="callback-station-native").secret,
  {secretName:"callback-station-native-a16590e0d0a2",optional:false,defaultMode:288});
 for(const [name,mountPath] of [["config","/voice-config"],["callback-station-native","/callback-station-native"]])
  assert.deepEqual(sw.volumeMounts.find(m=>m.name===name),{name,mountPath,readOnly:true});
 if(successor){
  assert.equal(successor.runtime,runtime);
  assert.match(successor.signer,/^callback-station-native-[0-9a-f]{12}$/);
  assert.notEqual(successor.signer,"callback-station-native-a16590e0d0a2");
  p.volumes.find(v=>v.name==="callback-station-native").secret.secretName=successor.signer;
 }
 const script=readiness(runtime,successor?.core);
 sw.readinessProbe={...sw.readinessProbe,exec:{command:["/bin/sh","-ec",script]}};
 return p;
}
module.exports={prepare,checkXML,readiness,baseline};
