"use strict";
const {cache,k,hash,scope}=require("./Release-State.cjs"),assert=require("node:assert/strict"),path=require("node:path"),fs=require("node:fs");
const {execFileSync}=require("node:child_process");
const {randomUUID}=require("node:crypto");
function build(tags){
 const file=path.join(cache,"callback-c1",randomUUID()+".test");
 const env={...process.env,GOOS:"linux",GOARCH:"amd64",CGO_ENABLED:"0",GOCACHE:path.join(cache,"go-cache"),GOMODCACHE:path.join(cache,"go-module-cache"),GOFLAGS:"",GOWORK:"off",GOENV:"off",GOTOOLCHAIN:"local",GOPROXY:"off"};
 execFileSync("go",["test","-c","-trimpath","-mod=readonly","-buildvcs=false","-tags="+tags,"-o",file,"./cmd/voicewatch"],{windowsHide:true,env,timeout:120000});
 try{return fs.readFileSync(file)}finally{fs.unlinkSync(file)}
}
function invoke(p,data,command){
 const n=p.metadata.name;
 assert.equal(k(["get","pod",n,"-o","jsonpath={.metadata.uid}"]),p.metadata.uid);
 const program='set -eu\numask 077\nd=$(mktemp -d /voice-runtime/c1.XXXXXXXX)\ntrap \'rm -f "$d/check"; rmdir "$d"\' EXIT\ncat >"$d/check"\nprintf "%s  %s\\n" '+hash(data)+' "$d/check" | sha256sum -c --status -\nchmod 0700 "$d/check"\n'+command;
 const output=execFileSync("kubectl",[...scope,"exec","-i",n,"-c","voice-switch","--","sh","-ec",program],{input:data,encoding:"utf8",windowsHide:true,timeout:65000,maxBuffer:4<<20});
 assert.equal(k(["get","pod",n,"-o","jsonpath={.metadata.uid}"]),p.metadata.uid);
 assert.match(output,/^PASS\r?$/m);assert.doesNotMatch(output,/--- SKIP/);return output;
}
function verify(p){
 assert.match(p.metadata.name,/^voice-u1-[a-f0-9]{12}$/);
 const data=build("securepauseqa,timedivrqa");
 const result=invoke(p,data,'V2_VOICE_SECURE_PAUSE_QA=1 V2_VOICE_SECURE_PAUSE_QA_PASSWORD="$(cat /private-u1/auth)" "$d/check" -test.run "^TestServingPositionAnnouncement$" -test.timeout 28s -test.v');
 console.log(result);assert.match(result,/SERVING_POSITION_VERIFIED/);return {binary:hash(data),result};
}
module.exports={build,invoke,prepare(){},verify};
