"use strict";
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const {randomUUID,createHash}=require("node:crypto");
const [pod,uid,image]=process.argv.slice(2);
assert.equal(process.argv.length,5);
assert.match(pod,/^voice-(?:u1-[a-f0-9]{12}|switch-[a-z0-9]+-[a-z0-9]+)$/);
assert.match(uid,/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/);
assert.match(image,/^(?:docker\.io\/)?projectpoutine-v2\/[a-z0-9-]+@sha256:[0-9a-f]{64}$/);
const root=path.resolve(__dirname,"../.."),cache=path.join(root,"bin/projectpoutine-v2");
const run=(name,args,opts={})=>execFileSync(name,args,{cwd:root,windowsHide:true,timeout:95000,maxBuffer:8<<20,...opts});
const k=(args,input)=>run("kubectl",["--kubeconfig",path.join(cache,"kubeconfig.yaml"),"--context","k3d-projectpoutine-v2-dev","-n","projectpoutine-v2",...args],{input,encoding:"utf8"}).trim();
const sha=b=>createHash("sha256").update(b).digest("hex");
const inspect=()=>{
 const p=JSON.parse(k(["get","pod",pod,"-o","json"]));
 assert.equal(p.metadata.uid,uid);assert.ok(!p.metadata.deletionTimestamp);
 assert.equal(p.status.phase,"Running");assert.ok(!p.spec.hostNetwork);
 return ["voice-switch","voice-observer"].map(name=>{
   const s=p.status.containerStatuses.find(x=>x.name===name);
   assert.equal(p.spec.containers.find(x=>x.name===name).image.replace(/^docker\.io\//,""),image.replace(/^docker\.io\//,""));
   assert.ok(s.ready && s.state.running && s.containerID && s.imageID.endsWith(image.split("@")[1]));
   return s.containerID;
 });
};
const snapshot=()=>{
 const s=JSON.parse(k(["exec",pod,"-c","voice-observer","--","/opt/freeswitch/bin/voicewatch","snapshot"]));
 assert.equal(s.version,1);assert.equal(s.connection,"listening");assert.ok(!s.saturated);
 assert.ok(Array.isArray(s.observations)||s.observations==null);
 return sha(JSON.stringify(s.observations??[]));
};
const binary=path.join(cache,"u1-probe-"+randomUUID());
let data;
try {
 run("go",["build","-trimpath","-mod=readonly","-buildvcs=false","-ldflags","-s -w","-o",binary,"deploy/local/Test-VoiceU1.go"],
 {env:{...process.env,GOCACHE:path.join(cache,"go-cache"),GOMODCACHE:path.join(cache,"go-module-cache"),GOOS:"linux",GOARCH:"amd64",GOFLAGS:"",GOWORK:"off",GOPROXY:"off",GOTOOLCHAIN:"local",CGO_ENABLED:"0"}});
 data=fs.readFileSync(binary);
}finally{if(fs.existsSync(binary))fs.unlinkSync(binary)}
const script=`set -eu
test "$(id -u)" = 65532
count() { /opt/freeswitch/bin/fs_cli -n -x 'show channels count' voice-switch | awk '$2 == "total." {print $1}'; }
test "$(count)" = 0
umask 077
d=$(mktemp -d /voice-runtime/u1.XXXXXXXX)
trap 'rm -f "$d/fixture"; rmdir "$d"' EXIT
cat >"$d/fixture"
printf '%s  %s\\n' ${sha(data)} "$d/fixture" | sha256sum -c --status -
chmod 0700 "$d/fixture"
result=0
U1_LOOPBACK=1 timeout 36 "$d/fixture" || result=$?
for n in 1 2 3 4 5; do
 if [ "$(count)" = 0 ]; then echo "zero channels"; exit "$result"; fi
 sleep 1
done
echo "drain failed" >&2
exit 1`;
assert.equal(k(["config","view","--minify","-o","jsonpath={.clusters[0].cluster.server}"]),"https://127.0.0.1:26472");
const ids=inspect(),journal=snapshot();
if(pod.startsWith("voice-switch-")){
 const {guard,sql}=require("./Release-State.cjs");
 guard();
 assert.equal(sql("SELECT count(*) FROM v2_voice.bindings WHERE enabled OR NOT drained"),"0");
 const status=JSON.parse(k(["exec",pod,"-c","voice-observer","--","/opt/freeswitch/bin/voicewatch","delivery-status"]));
 for(const key of ["enabled","mediaEnabled","observing"])assert.equal(status[key],false);
 assert.equal(status.pending,0);
}
assert.deepEqual(inspect(),ids);
let output;
try {
 output=k(["exec","-i",pod,"-c","voice-switch","--","sh","-ec",script],data);
 assert.match(output,/recovery echo verified/);assert.match(output,/zero channels/);
}catch(e){if(e.stdout)console.error(e.stdout);throw e}
finally{assert.deepEqual(inspect(),ids);assert.equal(snapshot(),journal)}
console.log(JSON.stringify({pod,uid,image,probe:sha(data),journal,checks:output.split(/\r?\n/)}));
