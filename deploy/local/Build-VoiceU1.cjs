"use strict";
// Build an offline OCI overlay against the exact commissioned V2 image.
// No registry, workload, credentials, routes or shared image tags are changed.
const fs=require("node:fs"),path=require("node:path"),assert=require("node:assert/strict");
const {execFileSync}=require("node:child_process");
const {createHash}=require("node:crypto"),{gzipSync}=require("node:zlib");
process.chdir(path.resolve(__dirname,"../.."));
const callback=process.argv[2]==="--callback-c1";
const cache=path.resolve("bin/projectpoutine-v2"),dir=path.join(cache,callback?"callback-c1":"voice-u1");
const base="sha256:3c2bade5cdc7de446867d7822e0a9d36528fc284ad46045075acd25c96e73d74";
const repo="docker.io/projectpoutine-v2/voice",node="k3d-projectpoutine-v2-dev-server-0";
const run=(cmd,args,input,env=process.env)=>execFileSync(cmd,args,{input,env,windowsHide:true,maxBuffer:64<<20,timeout:180000});
const docker=(args,input)=>run("docker",["--context","desktop-linux",...args],input);
const ctr=(args,input)=>docker(["exec",...(input?["-i"]:[]),node,"/bin/ctr","--namespace","k8s.io",...args],input);
const hash=b=>createHash("sha256").update(b).digest("hex");
const json=x=>Buffer.from(JSON.stringify(x));
function content(digest){
 assert.match(digest,/^sha256:[a-f0-9]{64}$/);
 const b=ctr(["content","get",digest]);
 assert.equal("sha256:"+hash(b),digest);
 return b;
}
function has(digest){
 const ref=repo+"@"+digest;
 return ctr(["images","ls"]).toString().split(/\r?\n/).some(row=>{
  const parts=row.split(/\s+/);
  return parts[0]===ref && parts[2]===digest;
 });
}
// Deterministic POSIX tar with root ownership and no host metadata.
function pack(entries){
 const chunks=[];
 for(const [name,data,mode=0o444] of entries){
  assert.ok(name.length<100&&!name.includes("..")&&!name.startsWith("/"));
  const h=Buffer.alloc(512);
  const num=(n,pos,width)=>h.write(n.toString(8).padStart(width-1,"0")+"\0",pos,width,"ascii");
  h.write(name);num(mode,100,8);num(0,108,8);num(0,116,8);
  num(data.length,124,12);num(0,136,12);
  h.fill(32,148,156);h.write("0",156);h.write("ustar\0",257);h.write("00",263);
  num(h.reduce((sum,n)=>sum+n,0),148,7);
  chunks.push(h,data,Buffer.alloc((512-data.length%512)%512));
 }
 return Buffer.concat([...chunks,Buffer.alloc(1024)]);
}
function build(){
 assert.equal(docker(["context","inspect","desktop-linux","--format","{{.Endpoints.docker.Host}}"]).toString().trim(),"npipe:////./pipe/dockerDesktopLinuxEngine");
 assert.ok(has(base),"commissioned voice base missing");
 const manifest=JSON.parse(content(base));
 assert.equal(manifest.mediaType,"application/vnd.oci.image.manifest.v1+json");
 const config=JSON.parse(content(manifest.config.digest));
 assert.equal(config.os,"linux");assert.equal(config.architecture,"amd64");
 assert.equal(manifest.layers.length,config.rootfs.diff_ids.length);
 fs.mkdirSync(dir,{recursive:true});
 const env={...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOCACHE:path.join(cache,"go-cache"),GOMODCACHE:path.join(cache,"go-module-cache"),GOFLAGS:"",GOENV:"off",GOWORK:"off",GOTOOLCHAIN:"local",GOPROXY:"off",GOSUMDB:"off"};
 const binary=path.join(dir,"voicewatch");
 run("go",["build","-mod=readonly","-trimpath","-buildvcs=false","-ldflags","-s -w -buildid=","-o",binary,"./cmd/voicewatch"],undefined,env);
 const watch=fs.readFileSync(binary),prompt=fs.readFileSync("deploy/voice/resolved.PCMU");
 assert.equal(hash(prompt),"3812caadf098ad00c3ae47a3895471234c5d562790a676761dd65cadcc444540");
 assert.equal(watch.readUInt32BE(),0x7f454c46);
 const layer=pack([["opt/freeswitch/bin/voicewatch",watch,0o555],["opt/freeswitch/resolved.PCMU",prompt]]);
 const entries=[];
 function add(data,mediaType){
  const hex=hash(data);
  entries.push(["blobs/sha256/"+hex,data]);
  return {mediaType,digest:"sha256:"+hex,size:data.length};
 }
 manifest.layers.push(add(gzipSync(layer),"application/vnd.oci.image.layer.v1.tar+gzip"));
 config.rootfs.diff_ids.push("sha256:"+hash(layer));
 config.history.push({created_by:"ProjectPoutine V2 U1 voicewatch and local survey prompt"});
 manifest.config=add(json(config),manifest.config.mediaType);
 const descriptor=add(json(manifest),manifest.mediaType);
 const image=repo+"@"+descriptor.digest;
 descriptor.platform={architecture:"amd64",os:"linux"};
 descriptor.annotations={"io.containerd.image.name":image};
 const index={schemaVersion:2,mediaType:"application/vnd.oci.image.index.v1+json",manifests:[descriptor]};
 const result={image,voicewatch:hash(watch),prompt:hash(prompt)};
 const file=path.join(dir,"image.json");
 if(fs.existsSync(file))assert.deepEqual(JSON.parse(fs.readFileSync(file)),result);
 // Prior blobs are retained in the same containerd content store.
 if(!has(descriptor.digest)){
  const tar=pack([["oci-layout",json({imageLayoutVersion:"1.0.0"})],["index.json",json(index)],...entries]);
  ctr(["images","import","--platform","linux/amd64","-"],tar);
 }
 assert.ok(has(descriptor.digest),"missing U1 digest");
 assert.deepEqual(JSON.parse(content(descriptor.digest)),manifest);
 assert.deepEqual(JSON.parse(content(manifest.config.digest)),config);
 assert.deepEqual(content(manifest.layers.at(-1).digest),entries[0][1]);
 if(!fs.existsSync(file))fs.writeFileSync(file,JSON.stringify(result,null,2)+"\n",{flag:"wx",flush:true});
 console.log(JSON.stringify(result));
}
build();
