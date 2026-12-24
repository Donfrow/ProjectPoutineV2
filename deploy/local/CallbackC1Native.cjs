"use strict";
// Independent protected station exercise. The commissioning secrets and
// delivery journal must never be mounted into this disposable workload.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {randomUUID}=require("node:crypto"),{spawnSync}=require("node:child_process");
const {cache,k,hash,scope}=require("./Release-State.cjs");
function fixture(c2=false){
const image=c2?"docker.io/projectpoutine-v2/voice@sha256:dbe3d8312690e73c5a8acc8d9fc777fb4ef34e54ff8de226604cb3dbac5ba236":"docker.io/projectpoutine-v2/voice@sha256:a7ea3443714c83da059edafb2fb0d4a3896d186889639b76fd926f4f01de48e4";
const cases=["TestNativeCallbackStationBridgeQualification","TestNativeCallbackStationEndQualification","TestNativeCallbackStationNoAnswerQualification","TestCallbackReceiptSpool"];
if(c2)cases.push("TestNativeCallbackStationRingingCancelQualification");
const startup=String.raw`set -eu
test "$HOME" = /voice-runtime
umask 077
${c2?'test ! -e /voice-runtime/transfer-qa-credential && ln -s /private-u1/auth /voice-runtime/transfer-qa-credential || exit 1':''}
test ! -e /callback-station-native
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test ! -e /voice-runtime/station-qa-key
test ! -e /voice-runtime/station-qa-runtime
od -An -v -tx1 -N32 /dev/urandom | tr -d ' \n' > /voice-runtime/station-qa-key
cat /proc/sys/kernel/random/uuid > /voice-runtime/station-qa-runtime
test "$(wc -c < /voice-runtime/station-qa-key)" = 64
chmod 0400 /voice-runtime/station-qa-key /voice-runtime/station-qa-runtime
export POUTINE_STATION_FIXTURE=1
export POUTINE_STATION_KEY_FILE=/voice-runtime/station-qa-key
export POUTINE_STATION_RUNTIME_FILE=/voice-runtime/station-qa-runtime
`;
function prepare(sw){
 assert.equal(sw.name,"voice-switch");assert.equal(sw.image,image);
 assert.ok(sw.args.length===1 && sw.args[0].includes("/private-u1/auth")&&!sw.args[0].includes("station_sources"));
 assert.deepEqual(sw.args[0].match(/unset ESL_PASSWORD/g),["unset ESL_PASSWORD"]);
 sw.env=sw.env.filter(v=>["HOME","TMPDIR"].includes(v.name));
 sw.args[0]=sw.args[0].replace("unset ESL_PASSWORD",()=>startup+"unset ESL_PASSWORD");
}
function verify(p){
 const name=p.metadata.name;
 assert.match(name,/^voice-u1-[a-f0-9]{12}$/);
 assert.equal(p.metadata.labels["voice-u1"],name);
 assert.equal(p.metadata.namespace,"projectpoutine-v2");
 assert.equal(k(["config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"]),"https://127.0.0.1:26472");
 function check(){
  const pod=JSON.parse(k(["get","pod",name,"-o","json"]));
  assert.equal(pod.metadata.uid,p.metadata.uid);
  const s=pod.spec;
  assert.ok(!pod.metadata.deletionTimestamp&&!s.hostNetwork&&!s.hostIPC&&!s.hostPID&&s.automountServiceAccountToken===false);
  assert.equal(s.restartPolicy,"Never");assert.equal(s.containers.length,2);
  assert.ok(s.volumes.every(v=>v.emptyDir||v.configMap?.name==="voice-u1-a7ea3443714c"));
  assert.ok(s.volumes.some(v=>v.name==="ephemeral"&&v.emptyDir?.medium==="Memory"));
  assert.ok(s.containers.every(c=>c.image===image));
  assert.ok(s.containers.find(c=>c.name==="voice-switch").args[0].includes(startup));
  assert.ok(pod.status.containerStatuses.every(c=>c.ready&&c.imageID===image&&c.restartCount===0));
  const policy=JSON.parse(k(["get","networkpolicy",name,"-o","json"]));
  assert.deepEqual(policy.spec,{podSelector:{matchLabels:{"projectpoutine.version":"v2","voice-u1":name}},policyTypes:["Ingress","Egress"]});
 }
 check();
 const dest=path.join(cache,"voice-u1","native-"+randomUUID());
 const env={...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOFLAGS:"",GOENV:"off",GOWORK:"off",GOTOOLCHAIN:"local",GOPROXY:"off",GOSUMDB:"off",GOCACHE:path.join(cache,"go-cache"),GOMODCACHE:path.join(cache,"go-module-cache")};
 let data;
 try{
  const built=spawnSync("go",["test","-c","-mod=readonly","-trimpath","-buildvcs=false","-ldflags","-s -w -buildid=","-tags=callbackstationqa","-o",dest,"./cmd/voicewatch"],{env,windowsHide:true,timeout:90000});
  assert.equal(built.status,0,built.stderr?.toString().slice(-500));
  data=fs.readFileSync(dest);
 }finally{if(fs.existsSync(dest))fs.unlinkSync(dest)}
 check();
 const sha=hash(data);
 const script=String.raw`set -eu
umask 077
test "$(id -u)" = 65532
test ! -e /var/run/secrets/kubernetes.io/serviceaccount/token
test ! -e /callback-station-native
test -s /voice-runtime/station-qa-runtime
test "$(wc -c < /voice-runtime/station-qa-key)" = 64
awk '$4 == "0A" && $2 !~ /^0100007F:/ { bad=1 } END { exit bad }' /proc/net/tcp
awk 'NR > 1 && $2 !~ /^0100007F:/ { bad=1 } END { exit bad }' /proc/net/udp
for port in 13D0 13D2; do
 grep -qw "0100007F:$port" /proc/net/udp || { echo "missing protected UDP profile $port"; exit 1; }
 if grep -qw "0100007F:$port" /proc/net/tcp; then exit 1; fi
done
count(){ /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch | awk '$2=="total." {print $1}'; }
test "$(count)" = 0
d=$(mktemp -d /voice-runtime/c1.XXXXXXXX)
trap 'rm -f "$d/test"; rmdir "$d"' EXIT
cat > "$d/test"
printf '%s  %s\n' ${sha} "$d/test" | sha256sum -c --status -
chmod 0700 "$d/test"
export TMPDIR=/voice-runtime V2_VOICE_CALLBACK_QA=1 V2_VOICE_CALLBACK_STATION_QA=1 V2_VOICE_CALLBACK_STATION_RECIPIENT_QA=1
export V2_VOICE_CALLBACK_STATION_BRIDGE_QA=1 V2_VOICE_CALLBACK_STATION_NATIVE_END_QA=1 V2_VOICE_CALLBACK_STATION_NO_ANSWER_QA=1
export V2_VOICE_CALLBACK_STATION_RINGING_CANCEL_QA=1
export V2_VOICE_CALLBACK_QA_PASSWORD="$(cat /private-u1/auth)"
result=0
for trial in ${cases.join(" ")}; do
 sleep 1.2
 "$d/test" -test.v -test.timeout=60s -test.run "^$trial$" || result=1
 for attempt in 1 2 3 4 5; do
   if [ "$(count)" = 0 ]; then break; fi
   sleep 1
 done
 test "$(count)" = 0 || { echo 'drain failed';exit 1; }
 test "$result" = 0 || exit 1
done
echo 'C1_ZERO_CHANNELS'`;
 const run=spawnSync("kubectl",[...scope,"exec","-i",name,"-c","voice-switch","--","sh","-ec",script],{input:data,encoding:"utf8",windowsHide:true,maxBuffer:4<<20,timeout:135000});
 const log=run.stdout||"";
 if(run.status!==0 || /--- SKIP:/.test(log)){
  const diagnostic=log.split(/\r?\n/).filter(l=>/^(--- (FAIL|SKIP)|missing protected|drain failed)|\.go:\d+:/.test(l)).map(v=>v.replace(/[a-f0-9]{24,}/ig,"[redacted]").slice(0,200)).slice(-8);
  throw Error("C1 synthetic native gate failed "+JSON.stringify(diagnostic));
 }
 for(const test of cases)assert.ok(log.includes("--- PASS: "+test+" ("));
 assert.ok(log.includes("C1_ZERO_CHANNELS"));
 check();
 return {image,pod:p.metadata.uid,probe:sha,tests:cases,channels:0,
   passedSubtests:log.split(/\r?\n/).filter(l=>/^\s+--- PASS:/.test(l)).length};
}
return {prepare,verify};
}
module.exports={...fixture(),current:()=>fixture(true)};
