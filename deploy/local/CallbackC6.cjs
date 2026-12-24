"use strict";
// Isolated C1 voice qualification. Never patches the installed release.
const assert=require("node:assert/strict");
const fs=require("node:fs"),path=require("node:path");
const S=require("./Release-State.cjs"),V=require("./Release-VoiceU1.cjs"),C=require("./Release-CallbackC1.cjs");
const fixture=require("./CallbackC1Native.cjs").current();
const mode=process.argv[2];
assert.ok(["native","restart"].includes(mode)&&process.argv.length===3);
function baseline(){
 S.guard();
 const {next,t,v}=C.templates(),accepted=C.current();
 for(const [d,template] of [[t,next.tt],[v,next.vt]]){
   assert.deepEqual(d.spec.template,template);
   assert.equal(d.status.readyReplicas,1);
   assert.equal(d.status.observedGeneration,d.metadata.generation);
 }
 assert.equal(accepted.voice.image,C.img.image);
 const p=V.ready();
 assert.equal(p.metadata.uid,accepted.voice.pod);
 assert.equal(V.fence(p),accepted.voice.journal);
 return next.vt;
}
const template=baseline();
const result=V.canary(template,mode==="restart",mode==="native"?fixture:null,C.img);
assert.deepEqual(baseline(),template);
const evidence={at:new Date().toISOString(),mode,image:result.image,isolated:true,uid:result.pod,drill:result.drill,checks:JSON.parse(result.result).checks,fixture:result.fixture};
const directory=path.join(S.cache,"callback-c1");
fs.writeFileSync(path.join(directory,"c6-"+mode+"-"+result.pod+".json"),JSON.stringify(evidence,null,2)+"\n",{flag:"wx"});
console.log(JSON.stringify(evidence));
