"use strict";
// Assemble immutable Linux artifacts in the local Docker image store. No
// registry access, credential mounts, cluster imports or deployment writes.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const S=require("./Release-State.cjs");
const root=path.join(S.cache,"callback-service");
const env={...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOWORK:"off",GOFLAGS:"",GOENV:"off",GOTOOLCHAIN:"local",GOPROXY:"off",GOSUMDB:"off",GOCACHE:path.join(S.cache,"go-cache"),GOMODCACHE:path.join(S.cache,"go-module-cache")};
function run(cmd,args){
 const options={...env};
 if(cmd==="go"&&args[0]==="-C"){
  // The nested WebRTC module uses the host's offline Pion cache.
  delete options.GOMODCACHE;
  if(process.env.GOMODCACHE)options.GOMODCACHE=process.env.GOMODCACHE;
 }
 return execFileSync(cmd,args,{env:options,encoding:"utf8",timeout:180000,windowsHide:true,stdio:["ignore","pipe","pipe"]}).trim();
}
const docker=(...args)=>run("docker",["--context","desktop-linux",...args]);
function build(name,packages,recipe){
 const dir=fs.mkdtempSync(path.join(root,name+"-"));
 const hashes={};
 for(const pkg of packages){
  const dst=path.join(dir,pkg);
  run("go",[...(pkg==="browsermedia"?["-C","deploy/voice/browsermedia"]:[]),"build","-mod=readonly","-trimpath","-buildvcs=false","-o",dst,pkg==="browsermedia"?".":"./cmd/"+pkg]);
  hashes[pkg]=S.hash(fs.readFileSync(dst));
 }
 const file=path.join(dir,"Dockerfile");
 fs.writeFileSync(file,recipe);
 const tag="docker.io/projectpoutine-v2/"+name+":private-"+S.hash(JSON.stringify([recipe,hashes])).slice(0,20);
 docker("buildx","build","--builder","desktop-linux","--platform","linux/amd64","--pull=false","--network","none","--provenance=false","--sbom=false","--load","--tag",tag,dir);
 const id=docker("image","inspect","--format","{{.Id}}",tag);
 assert.match(id,/^sha256:[a-f0-9]{64}$/);
 return {tag,id,hashes};
}
assert.equal(process.argv.length,2);
assert.equal(docker("context","inspect","desktop-linux","--format","{{.Endpoints.docker.Host}}"),"npipe:////./pipe/dockerDesktopLinuxEngine");
fs.mkdirSync(root,{recursive:true});
const worker=build("callback-service",["callbackservice"],fs.readFileSync("deploy/local/callback-service.Dockerfile","utf8"));
const receiver=build("callback-native",["voicewatch"],'FROM scratch\nCOPY --chmod=0555 voicewatch /voicewatch\nUSER 65549:65532\nENTRYPOINT ["/voicewatch","callback-native"]\n');
const tenant=build("platform",["platform","statebackup"],'FROM scratch\nLABEL projectpoutine.version="v2"\nCOPY --chmod=0555 platform statebackup /\nUSER 65532:65532\nENTRYPOINT ["/platform"]\n');
const media=build("callback-media",["browsermedia"],'FROM scratch\nCOPY --chmod=0555 browsermedia /browsermedia\nUSER 65534:65532\nENTRYPOINT ["/browsermedia","private-station"]\n');
const events=build("events",["events"],'FROM scratch\nLABEL projectpoutine.version="v2"\nCOPY --chmod=0555 events /events\nUSER 65532:65532\nENTRYPOINT ["/events"]\n');
const result={at:new Date(),platform:"linux/amd64",worker,receiver,media,tenant,events,installed:false};
fs.writeFileSync(path.join(root,"build.json"),JSON.stringify(result,null,2)+"\n");
console.log(JSON.stringify(result));
